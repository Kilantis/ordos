package docker

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/mount"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// testTags configures two tags, one of them with two mounts.
func testTags() map[string]tagSettings {
	return map[string]tagSettings{
		"claude": {Mounts: []mountSettings{{Source: "/host/auth/claude", Target: "/home/agent/.claude"}}},
		"cache": {Mounts: []mountSettings{
			{Source: "/host/cache/go", Target: "/home/agent/.cache/go", ReadOnly: true},
			{Source: "/host/cache/npm", Target: "/home/agent/.npm"},
		}},
	}
}

// Requested tags add their configured bind mounts in declaration order.
// Repeating a tag must not request the same mount twice.
func TestStart_RequestsConfiguredTagMounts(t *testing.T) {
	cases := []struct {
		name string
		tags []string
		want []mount.Mount
	}{
		{
			name: "no tags requested",
			tags: nil,
		},
		{
			name: "empty tag list",
			tags: []string{},
		},
		{
			name: "one tag",
			tags: []string{"claude"},
			want: []mount.Mount{{Type: mount.TypeBind, Source: "/host/auth/claude", Target: "/home/agent/.claude"}},
		},
		{
			name: "several tags keep their order",
			tags: []string{"cache", "claude"},
			want: []mount.Mount{
				{Type: mount.TypeBind, Source: "/host/cache/go", Target: "/home/agent/.cache/go", ReadOnly: true},
				{Type: mount.TypeBind, Source: "/host/cache/npm", Target: "/home/agent/.npm"},
				{Type: mount.TypeBind, Source: "/host/auth/claude", Target: "/home/agent/.claude"},
			},
		},
		{
			name: "repeated tag applied once",
			tags: []string{"claude", "claude"},
			want: []mount.Mount{{Type: mount.TypeBind, Source: "/host/auth/claude", Target: "/home/agent/.claude"}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			runner.tags = testTags()
			job := testJob()
			job.RunnerTags = c.tags

			if _, err := runner.Start(t.Context(), job); err != nil {
				t.Fatalf("Start: %v", err)
			}

			created := daemon.creation()
			if got := created.HostConfig.Mounts; !slices.Equal(got, c.want) {
				t.Errorf("tags %v requested mounts %v, want %v", c.tags, got, c.want)
			}
			// Tags add mounts only; the job's identity remains its own.
			if created.Config.Image != job.Image || !slices.Equal(created.Config.Entrypoint, job.Entrypoint) {
				t.Errorf("tags changed the container definition: %+v", created.Config)
			}
		})
	}
}

// An unknown tag is a declaration this project cannot satisfy: the job fails
// permanently, before the image pull, rather than waiting for the runtime.
func TestStart_UnknownTagFailsBeforeContactingDaemon(t *testing.T) {
	runner, daemon := newTestRunner(t)
	runner.tags = testTags()
	job := testJob()
	job.RunnerTags = []string{"claude", "gpu"}

	_, err := runner.Start(t.Context(), job)

	if err == nil {
		t.Fatal("unknown runner tag accepted")
	}
	if !strings.Contains(err.Error(), `unknown runner tag "gpu"`) {
		t.Errorf("error = %v, want the unknown tag named", err)
	}
	if why := contract.FailureOf(err); why != contract.ConfigurationError {
		t.Errorf("failure = %v, want %v", why, contract.ConfigurationError)
	}
	if errors.Is(err, contract.ErrRuntimeDown) {
		t.Error("unknown tag reported as a transient runtime failure")
	}
	if requests := daemon.allRequests(); len(requests) != 0 {
		t.Errorf("daemon received %v, want no request", requests)
	}
}

// Configuration errors are reported when the driver is constructed, so a
// mistyped mount does not surface as a failed job.
func TestCheckTags_RejectsIncompletePaths(t *testing.T) {
	cases := []struct {
		name string
		tags map[string]tagSettings
		want string
	}{
		{
			name: "valid",
			tags: testTags(),
		},
		{
			name: "no mounts",
			tags: map[string]tagSettings{"claude": {}},
		},
		{
			name: "missing source",
			tags: map[string]tagSettings{"claude": {Mounts: []mountSettings{{Target: "/home/agent/.claude"}}}},
			want: "field tags.claude.mounts[0].source: must not be empty",
		},
		{
			name: "missing target",
			tags: map[string]tagSettings{"claude": {Mounts: []mountSettings{{Source: "/host/auth/claude"}}}},
			want: "field tags.claude.mounts[0].target: must not be empty",
		},
		{
			name: "relative source",
			tags: map[string]tagSettings{"claude": {Mounts: []mountSettings{{Source: "auth/claude", Target: "/home/agent/.claude"}}}},
			want: "field tags.claude.mounts[0].source: must be an absolute path, got auth/claude",
		},
		{
			name: "relative target",
			tags: map[string]tagSettings{"claude": {Mounts: []mountSettings{{Source: "/host/auth/claude", Target: ".claude"}}}},
			want: "field tags.claude.mounts[0].target: must be an absolute path, got .claude",
		},
		{
			name: "empty tag name",
			tags: map[string]tagSettings{"": {}},
			want: "field tags: tag name must not be empty",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkTags(c.tags)

			switch {
			case c.want == "" && err != nil:
				t.Errorf("valid configuration refused: %v", err)
			case c.want != "" && err == nil:
				t.Errorf("invalid configuration accepted, want %q", c.want)
			case c.want != "" && err.Error() != c.want:
				t.Errorf("error = %v, want %q", err, c.want)
			}
		})
	}
}

func TestDial_RejectsUnknownMountFields(t *testing.T) {
	_, _, err := dial([]byte(`tags:
  auth:
    mounts:
      - source: /srv/auth
        target: /auth
        readonly: true
`))
	if err == nil || !strings.Contains(err.Error(), "readonly") {
		t.Fatalf("misspelled readOnly accepted: %v", err)
	}
}
