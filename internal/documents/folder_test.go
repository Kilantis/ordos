package documents_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/documents"
)

// tree builds an in-memory folder from paths and texts.
func tree(entries ...string) map[string][]byte {
	files := map[string][]byte{}
	for index := 0; index < len(entries); index += 2 {
		files[entries[index]] = []byte(entries[index+1])
	}
	return files
}

func TestAssets_KeysArePathsBelowTheAssetsDirectory(t *testing.T) {
	assets := documents.Assets(tree(
		"assets/intent-delivery/v2/skills/x/SKILL.md", "skill",
		"assets/.DS_Store", "finder",
		"assets/skills/.cache/entry", "cache",
		"assets", "a file, not the directory",
		"jobs/assets/tool", "not top-level",
		"workflow.yaml", "type: workflow\n",
	))
	if want := map[string][]byte{"intent-delivery/v2/skills/x/SKILL.md": []byte("skill")}; !reflect.DeepEqual(assets, want) {
		t.Fatalf("assets = %v", assets)
	}
}

func TestUnwrap_FindsTheFolderInsideAnArchive(t *testing.T) {
	keys := func(files map[string][]byte) []string {
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}
	for _, test := range []struct {
		name  string
		files map[string][]byte
		want  []string
	}{
		{"root", tree("workflow.yaml", "", "assets/a.md", ""), []string{"assets/a.md", "workflow.yaml"}},
		{"single directory", tree("project/workflow.yaml", "", "project/assets/a.md", "", "__MACOSX/project/._workflow.yaml", "", ".DS_Store", ""), []string{"assets/a.md", "workflow.yaml"}},
		{"file beside the directory", tree("project/workflow.yaml", "", "README.md", ""), []string{"README.md", "project/workflow.yaml"}},
		{"two directories", tree("one/a.yaml", "", "two/b.yaml", ""), []string{"one/a.yaml", "two/b.yaml"}},
		{"assets only", tree("assets/a.md", "", "assets/b.md", ""), []string{"assets/a.md", "assets/b.md"}},
		{"empty", tree(), []string{}},
	} {
		if got := keys(documents.Unwrap(test.files)); !slices.Equal(got, test.want) {
			t.Errorf("%s: unwrapped %v, want %v", test.name, got, test.want)
		}
	}
}

func TestSelection(t *testing.T) {
	for _, test := range []struct {
		selection documents.Selection
		path      string
		prunes    bool
	}{
		{documents.Selection{}, "workflows/build", false},
		{documents.Selection{Prune: true}, "workflows/build", true},
		{documents.Selection{Prune: true, Prefix: "workflows/team-a/"}, "workflows/team-a/build", true},
		{documents.Selection{Prune: true, Prefix: "workflows/team-a/"}, "workflows/team-a", true},
		{documents.Selection{Prune: true, Prefix: "workflows/team-a/"}, "workflows/team-ab", false},
		{documents.Selection{Prune: true, Prefix: "resources/team/"}, "resources/team", false},
		{documents.Selection{Prune: true, Prefix: "secrets"}, "workflows/build", false},
		{documents.Selection{Prune: true, Ignore: []string{"workflows/build"}}, "workflows/build", false},
		{documents.Selection{Prune: true, Ignore: []string{"workflows/build"}}, "workflows/build/fast", true},
		{documents.Selection{Prune: true, Ignore: []string{"workflows"}}, "workflows/build", false},
	} {
		if err := test.selection.Check(); err != nil {
			t.Errorf("%+v: %v", test.selection, err)
		}
		if got := test.selection.Prunes(test.path); got != test.prunes {
			t.Errorf("%+v prunes %s: %v", test.selection, test.path, got)
		}
	}
	for _, invalid := range []documents.Selection{{Prune: true, Prefix: "workflow/"}, {Ignore: []string{"users"}}, {Prefix: "secrets/"}} {
		if err := invalid.Check(); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

func TestToJSON(t *testing.T) {
	for _, input := range []string{
		`{"type":"workflow","type":"trigger"}`,
		`{"jobs":{"build":{"image":"first"},"build":{"image":"second"}}}`,
		`{"steps":[{"name":"first","name":"second"}]}`,
		`{"jobs":{"build":{},"bu\u0069ld":{}}}`,
	} {
		if _, err := documents.ToJSON([]byte(input), documents.MaxFileBytes); err == nil || !strings.Contains(err.Error(), "duplicate key") {
			t.Errorf("accepted duplicate keys in %s: %v", input, err)
		}
	}
	// Equal names in separate objects are allowed; numbers keep their digits
	// and keys their order.
	input := `{"jobs":{"first":{"retries":12345678901234567890},"second":{"retries":1}},"a":[null,true,1e1000,1.50,"text",[],{}]}`
	if got, err := documents.ToJSON([]byte(input), documents.MaxFileBytes); err != nil || string(got) != input {
		t.Errorf("JSON changed: %s, %v", got, err)
	}
	if got, err := documents.ToJSON([]byte("{at: 2026-01-02, hex: 0x10, word: no, none: ~}"), 100); err != nil || string(got) != `{"at":"2026-01-02","hex":16,"word":"no","none":null}` {
		t.Errorf("YAML converted to %s, %v", got, err)
	}
	if _, err := documents.ToJSON([]byte("a: 1\n---\nb: 2\n"), 100); err == nil {
		t.Error("accepted two documents")
	}
	if _, err := documents.ToJSON([]byte("a: 1"), 3); err == nil {
		t.Error("accepted a document above the limit")
	}
}

func TestPatch(t *testing.T) {
	for _, test := range []struct{ current, patch, want string }{
		{`{"image":"a","env":{"A":"1","B":"2"},"steps":[1,2]}`, `{"env":{"B":"3","C":"4"},"steps":[3]}`, `{"image":"a","env":{"A":"1","B":"3","C":"4"},"steps":[3]}`},
		{`{"image":"a","env":{"A":"1"}}`, `{"image":null,"env":{"A":null}}`, `{"env":{}}`},
		{`"text"`, `{"arms":{"a":"x","b":null}}`, `{"arms":{"a":"x"}}`},
		{`{"a":1}`, `"text"`, `"text"`},
		{``, `{"z":1,"a":2}`, `{"z":1,"a":2}`},
	} {
		if got, err := documents.Patch([]byte(test.current), []byte(test.patch)); err != nil || string(got) != test.want {
			t.Errorf("patch %s with %s = %s, %v; want %s", test.current, test.patch, got, err, test.want)
		}
	}
}
