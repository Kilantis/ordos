package definitions

import (
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/objects"
)

func TestInherit_VariableChangesSourceOnlyAcrossLayers(t *testing.T) {
	base := Job{Env: map[string]string{"PUBLIC": "base"}, Secrets: map[string]string{"PRIVATE": "base-token"}}
	child := Job{Env: map[string]string{"PRIVATE": "local"}, Secrets: map[string]string{"PUBLIC": "job-token"}}
	resolved := Inherit(base, child)
	if len(resolved.Env) != 1 || resolved.Env["PRIVATE"] != "local" || len(resolved.Secrets) != 1 || resolved.Secrets["PUBLIC"] != "job-token" {
		t.Fatalf("variable source not replaced: %+v", resolved)
	}
	if base.Env["PUBLIC"] != "base" || base.Secrets["PRIVATE"] != "base-token" {
		t.Fatal("parent modified")
	}
	child.Env["PUBLIC"] = "conflict"
	resolved = Inherit(base, child)
	if resolved.Env["PUBLIC"] != "conflict" || resolved.Secrets["PUBLIC"] != "job-token" {
		t.Fatal("same-layer conflict hidden from validation")
	}
}

func TestInherit_SourceClaimsEnvironmentAndFileAcrossThreeSources(t *testing.T) {
	workflowLayer := Job{
		Env:           map[string]string{"TARGET": "workflow"},
		Secrets:       map[string]string{"TOKEN": "workflow-token"},
		Variables:     map[string]string{"REGION": "workflow-region"},
		SecretFiles:   []SecretFile{{Secret: "workflow-token", Path: "~/shared"}},
		VariableFiles: []VariableFile{{Variable: "workflow-region", Path: "~/region"}},
	}
	stepLayer := Job{Variables: map[string]string{"TARGET": "step-region"}}
	jobLayer := Job{
		Env:           map[string]string{"REGION": "job"},
		Secrets:       map[string]string{"TARGET": "job-token"},
		VariableFiles: []VariableFile{{Variable: "job-region", Path: "~/shared"}},
	}
	resolved := Inherit(Inherit(workflowLayer, stepLayer), jobLayer)
	if len(resolved.Env) != 1 || resolved.Env["REGION"] != "job" {
		t.Fatalf("env not claimed by the job layer: %+v", resolved.Env)
	}
	if len(resolved.Secrets) != 2 || resolved.Secrets["TARGET"] != "job-token" || resolved.Secrets["TOKEN"] != "workflow-token" {
		t.Fatalf("secrets not inherited or claimed: %+v", resolved.Secrets)
	}
	if len(resolved.Variables) != 0 {
		t.Fatalf("variables kept a target another source claimed: %+v", resolved.Variables)
	}
	if len(resolved.SecretFiles) != 0 {
		t.Fatalf("secret file kept a path a variable file claimed: %+v", resolved.SecretFiles)
	}
	want := map[string]string{"~/shared": "job-region", "~/region": "workflow-region"}
	if len(resolved.VariableFiles) != 2 {
		t.Fatalf("variable files not merged: %+v", resolved.VariableFiles)
	}
	for _, file := range resolved.VariableFiles {
		if want[file.Path] != file.Variable {
			t.Fatalf("file %s resolved to %s, want %s", file.Path, file.Variable, want[file.Path])
		}
	}
	if len(workflowLayer.SecretFiles) != 1 || workflowLayer.Variables["REGION"] != "workflow-region" {
		t.Fatal("parent modified")
	}
}

func TestInherit_SameLayerFileConflictStaysVisibleToValidation(t *testing.T) {
	child := Job{
		SecretFiles:   []SecretFile{{Secret: "token", Path: "~/shared"}},
		VariableFiles: []VariableFile{{Variable: "region", Path: "~/shared"}},
	}
	resolved := Inherit(Job{}, child)
	if len(resolved.SecretFiles) != 1 || len(resolved.VariableFiles) != 1 {
		t.Fatalf("same-layer conflict hidden from validation: %+v", resolved)
	}
}

func TestInherit_LiteralFilesReplaceAndAreReplaced(t *testing.T) {
	base := Job{Files: map[string]string{"~/a": "base", "~/b": "base", "~/keep": "kept"}, SecretFiles: []SecretFile{{Path: "~/c", Secret: "key"}}, VariableFiles: []VariableFile{{Path: "~/d", Variable: "config"}}}
	child := Job{Files: map[string]string{"~/c": "", "~/d": "literal"}, SecretFiles: []SecretFile{{Path: "~/a", Secret: "key"}}, VariableFiles: []VariableFile{{Path: "~/b", Variable: "config"}}}
	resolved := Inherit(base, child)
	if len(resolved.Files) != 3 || resolved.Files["~/keep"] != "kept" || resolved.Files["~/d"] != "literal" {
		t.Fatalf("literal files: %v", resolved.Files)
	}
	if empty, ok := resolved.Files["~/c"]; !ok || empty != "" {
		t.Fatal("empty literal did not replace secret")
	}
	if len(resolved.SecretFiles) != 1 || resolved.SecretFiles[0].Path != "~/a" || len(resolved.VariableFiles) != 1 || resolved.VariableFiles[0].Path != "~/b" {
		t.Fatalf("file references: %+v", resolved)
	}
	resolved.Files["~/keep"] = "changed"
	if base.Files["~/keep"] != "kept" || len(child.Files) != 2 {
		t.Fatal("inheritance changed a declaration")
	}
}

// A declared list replaces the inherited one, an empty list clears it, and an
// absent list inherits. Neither layer is modified, and the result is a copy.
func TestInherit_RunnerTagsReplaceInheritedList(t *testing.T) {
	cases := []struct {
		name  string
		base  []string
		child []string
		want  []string
	}{
		{name: "inherited", base: []string{"claude"}, child: nil, want: []string{"claude"}},
		{name: "replaced", base: []string{"claude"}, child: []string{"cache", "gpu"}, want: []string{"cache", "gpu"}},
		{name: "cleared", base: []string{"claude"}, child: []string{}, want: []string{}},
		{name: "declared without a parent", base: nil, child: []string{"claude"}, want: []string{"claude"}},
		{name: "absent everywhere", base: nil, child: nil, want: nil},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base, child := Job{RunnerTags: c.base}, Job{RunnerTags: c.child}
			resolved := Inherit(base, child)

			if !slices.Equal(resolved.RunnerTags, c.want) || (resolved.RunnerTags == nil) != (c.want == nil) {
				t.Fatalf("runner tags = %#v, want %#v", resolved.RunnerTags, c.want)
			}
			if len(resolved.RunnerTags) > 0 {
				resolved.RunnerTags[0] = "changed"
				if slices.Contains(base.RunnerTags, "changed") || slices.Contains(child.RunnerTags, "changed") {
					t.Fatal("declaration modified through the resolved list")
				}
			}
		})
	}
}

// Cache is a plain grant with no "unset" state to fall back from, unlike the
// scope lists above: a base template's grant adds to the job's own rather
// than being replaced by it.
func TestInherit_CacheGrantsAreAdditive(t *testing.T) {
	for _, tc := range []struct {
		name        string
		base, child bool
		want        bool
	}{
		{name: "neither grants", base: false, child: false, want: false},
		{name: "base grants, job silent", base: true, child: false, want: true},
		{name: "job grants, base silent", base: false, child: true, want: true},
		{name: "both grant", base: true, child: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := Job{Access: objects.Access{Read: objects.ReadAccess{Cache: tc.base}, Write: objects.WriteAccess{Cache: tc.base}}}
			child := Job{Access: objects.Access{Read: objects.ReadAccess{Cache: tc.child}, Write: objects.WriteAccess{Cache: tc.child}}}
			resolved := Inherit(base, child)
			if resolved.Access.Read.Cache != tc.want || resolved.Access.Write.Cache != tc.want {
				t.Fatalf("cache access = %+v, want read=%v write=%v", resolved.Access, tc.want, tc.want)
			}
		})
	}
}

// Each declared amount replaces the inherited one; the others are inherited.
func TestInherit_ComputeByAmount(t *testing.T) {
	base := Job{Compute: compute.Resources{
		Requests: compute.Amounts{CPU: "500m", Memory: "1Gi"},
		Limits:   compute.Amounts{Memory: "2Gi"},
	}}
	child := Job{Compute: compute.Resources{Requests: compute.Amounts{Memory: "512Mi"}, Limits: compute.Amounts{Disk: "10Gi"}}}
	want := compute.Resources{
		Requests: compute.Amounts{CPU: "500m", Memory: "512Mi"},
		Limits:   compute.Amounts{Memory: "2Gi", Disk: "10Gi"},
	}
	if got := Inherit(base, child).Compute; got != want {
		t.Errorf("compute = %+v, want %+v", got, want)
	}
}

// The closest declared working directory wins, as for the image.
func TestInherit_WorkdirClosestWins(t *testing.T) {
	if got := Inherit(Job{Workdir: "/work"}, Job{}).Workdir; got != "/work" {
		t.Errorf("inherited workdir = %q, want /work", got)
	}
	if got := Inherit(Job{Workdir: "/work"}, Job{Workdir: "/tmp"}).Workdir; got != "/tmp" {
		t.Errorf("declared workdir = %q, want the job's /tmp", got)
	}
	if got := Inherit(Job{}, Job{}).Workdir; got != "" {
		t.Errorf("absent workdir = %q, want empty to keep the image's", got)
	}
}

func TestInheritParameterAccessFollowsEffectiveSources(t *testing.T) {
	base := Job{
		Access:         objects.Access{Read: objects.ReadAccess{Parameters: []string{"on-demand"}}},
		Parameters:     map[string]string{"REGION": "region"},
		ParameterFiles: []ParameterFile{{Path: "hosts", Parameter: "hosts"}},
		VariableFiles:  []VariableFile{{Path: "url", Variable: "url"}},
	}
	step := Inherit(base, Job{VariableFiles: []VariableFile{{Path: "hosts", Variable: "hosts"}}})
	if got := step.ParameterNames(); !slices.Equal(got, []string{"on-demand", "region"}) {
		t.Fatalf("step parameters = %v", got)
	}
	job := Inherit(step, Job{
		Access:         objects.Access{Read: objects.ReadAccess{Parameters: []string{}}},
		Variables:      map[string]string{"REGION": "region"},
		ParameterFiles: []ParameterFile{{Path: "url", Parameter: "url"}},
	})
	if got := job.ParameterNames(); !slices.Equal(got, []string{"url"}) {
		t.Fatalf("job parameters = %v", got)
	}
	if got := job.VariableNames(); !slices.Equal(got, []string{"hosts", "region"}) {
		t.Fatalf("job variables = %v", got)
	}
}
