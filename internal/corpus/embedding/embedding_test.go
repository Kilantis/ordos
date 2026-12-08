//go:build integration && native

package embedding

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestBundledModelNative(t *testing.T) {
	work := t.TempDir()
	cache := t.TempDir()
	t.Chdir(work)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("ORT_DISABLE_TELEMETRY", "0")
	// Exercise our opt-out even when the test runs in CI.
	for _, name := range []string{"CI", "TF_BUILD", "GITHUB_ACTIONS", "GITLAB_CI", "CIRCLECI",
		"TRAVIS", "JENKINS_URL", "CODEBUILD_BUILD_ID", "BUILDKITE", "TEAMCITY_VERSION",
		"APPVEYOR", "BITBUCKET_BUILD_NUMBER", "SYSTEM_TEAMFOUNDATIONCOLLECTIONURI", "ORT_RUNNING_UNIT_TESTS"} {
		t.Setenv(name, "0")
	}
	started := time.Now()
	paths, manifest, err := Prepare(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	model, err := Open(paths, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	t.Logf("loaded %s, runtime %s in %s", manifest.Model, manifest.Runtime, time.Since(started))
	logMemory(t)
	if !manifest.Supports("fr-CA") || !manifest.Supports("zh-Hant") || !manifest.Supports("nb-NO") || manifest.Supports("und") {
		t.Fatal("incorrect model language coverage")
	}
	ctx := context.Background()
	english, err := model.Embed(ctx, "How do I configure the firewall?", true)
	if err != nil {
		t.Fatal(err)
	}
	french, err := model.Embed(ctx, "Le pare-feu contrôle les connexions réseau entrantes et sortantes.", false)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := model.Embed(ctx, "A recipe for chocolate cake with fresh strawberries.", false)
	if err != nil {
		t.Fatal(err)
	}
	dot := func(a, b []float32) float64 {
		var sum float64
		for i := range a {
			sum += float64(a[i]) * float64(b[i])
		}
		return sum
	}
	if len(english) != Dimensions || math.Abs(dot(english, english)-1) > 0.0001 {
		t.Fatal("embedding is not unit length")
	}
	if dot(english, french) <= dot(english, unrelated) {
		t.Fatalf("retrieval smoke: related %.4f unrelated %.4f", dot(english, french), dot(english, unrelated))
	}
	encoded, err := model.Encode(ctx, "école 中文 firewall")
	if err != nil {
		t.Fatal(err)
	}
	if encoded.Tokens == 0 || len(encoded.Offsets) == 0 || len(encoded.IDs)+len(encoded.Mask)+len(encoded.Types) != 0 {
		t.Fatal("offset encoding must omit inference arrays")
	}
	for _, span := range encoded.Offsets {
		if span[0] < 0 || span[1] < span[0] || span[1] > len("école 中文 firewall") {
			t.Fatalf("invalid byte offset: %v", span)
		}
	}
	body := "# Réseau\n" + strings.Repeat("école 中文 firewall e\u0301. ", 160) + "\n```\n# code\n```\n## Suite\nfin"
	chunks, err := corpus.ChunkText(ctx, model, corpus.ModelLimits{Tokens: MaxTokens, InputBytes: MaxInputBytes, Overlap: 32, PassagePrefix: "passage: "}, "Configuration", "text/markdown", body)
	if err != nil {
		t.Fatal(err)
	}
	var covered int64
	for _, chunk := range chunks {
		if chunk.Start > covered || chunk.End <= chunk.Start || chunk.End > int64(len(body)) || !utf8.ValidString(body[chunk.Start:chunk.End]) || chunk.Section == "code" {
			t.Fatalf("invalid source chunk: %+v", chunk)
		}
		input := "passage: " + corpus.EmbeddingText("Configuration", body[chunk.Start:chunk.End])
		tokens, err := model.Tokenize(ctx, input)
		if err != nil || tokens.Count > MaxTokens || len(input) > MaxInputBytes {
			t.Fatalf("chunk exceeds actual model budget: %+v %v", chunk, err)
		}
		covered = max(covered, chunk.End)
	}
	if len(chunks) < 3 || covered != int64(len(body)) {
		t.Fatal("chunking lost entry content")
	}
	long := strings.Repeat("network ", MaxTokens)
	if _, err := model.Embed(ctx, long, true); err == nil {
		t.Fatal("silently truncated input")
	}
	over, err := model.Encode(ctx, long)
	if err != nil || over.Tokens <= MaxTokens || len(over.IDs) != 0 || len(over.Offsets) != 0 {
		t.Fatalf("oversized encoding was materialized: tokens=%d ids=%d error=%v", over.Tokens, len(over.IDs), err)
	}
	if _, err := model.Embed(ctx, strings.Repeat("x", MaxInputBytes), true); err == nil {
		t.Fatal("ignored byte budget including prefix")
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := model.Embed(cancelCtx, "cancelled", true); err == nil {
		t.Fatal("ignored cancellation")
	}
	started = time.Now()
	var group sync.WaitGroup
	for n := 0; n < 8; n++ {
		group.Go(func() {
			got, err := model.Embed(ctx, "How do I configure the firewall?", true)
			if err != nil {
				t.Error(err)
				return
			}
			if dot(english, got) < 0.99999 {
				t.Error("concurrent inference changed result")
			}
		})
	}
	group.Wait()
	t.Logf("8 queries, concurrency 2, inference threads 1: %s", time.Since(started))
	logMemory(t)
	if err := model.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := model.Embed(ctx, "closed", true); err == nil {
		t.Fatal("inference after close")
	}
	for _, dir := range []string{work, cache} {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 0 {
			t.Fatalf("native runtime created unexpected files in %s: %v %v", dir, files, err)
		}
	}
}

func TestBundledCacheRepair(t *testing.T) {
	data := t.TempDir()
	paths, manifest, err := Prepare(data)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(paths.Model)
	if err != nil {
		t.Fatal(err)
	}
	reused, _, err := Prepare(data)
	if err != nil || reused != paths {
		t.Fatalf("reuse: %+v %v", reused, err)
	}
	after, err := os.Stat(paths.Model)
	if err != nil || !os.SameFile(info, after) {
		t.Fatal("valid cache was rewritten")
	}
	if err := os.WriteFile(paths.Tokenizer, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Prepare(data); err != nil {
		t.Fatal(err)
	}
	if err := verifyCache(filepath.Dir(paths.Model), manifest); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "do-not-touch")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(paths.Tokenizer); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, paths.Tokenizer); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Prepare(data); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(outside)
	if err != nil || string(got) != "keep" {
		t.Fatal("followed cache symlink")
	}
}

func logMemory(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") || strings.HasPrefix(line, "RssAnon:") || strings.HasPrefix(line, "RssFile:") || strings.HasPrefix(line, "Threads:") {
			t.Log(line)
		}
	}
}
