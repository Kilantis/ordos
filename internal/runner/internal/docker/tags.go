package docker

import (
	"fmt"
	"maps"
	"path"
	"slices"

	"github.com/moby/moby/api/types/mount"
)

// tagSettings declares the bind mounts added by a runner tag.
type tagSettings struct {
	Mounts []mountSettings `yaml:"mounts"`
}

type mountSettings struct {
	// Source is an absolute path on the Docker daemon's host, which may differ
	// from this server's filesystem. The adapter never inspects or creates it.
	Source   string `yaml:"source"`
	Target   string `yaml:"target"`
	ReadOnly bool   `yaml:"readOnly"`
}

// checkTags validates configured tags without contacting the daemon.
func checkTags(tags map[string]tagSettings) error {
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		if name == "" {
			return fmt.Errorf("field tags: tag name must not be empty")
		}
		for i, declared := range tags[name].Mounts {
			where := fmt.Sprintf("field tags.%s.mounts[%d]", name, i)
			for _, field := range []string{"source", "target"} {
				value := declared.Source
				if field == "target" {
					value = declared.Target
				}
				if value == "" {
					return fmt.Errorf("%s.%s: must not be empty", where, field)
				}
				if !path.IsAbs(value) {
					return fmt.Errorf("%s.%s: must be an absolute path, got %s", where, field, value)
				}
			}
		}
	}
	return nil
}

// mountsFor resolves the requested tags in order. Repeated tags are applied
// once so the same mounts are not requested twice. An unknown tag is a
// configuration error: the job cannot run as declared on this project.
func mountsFor(tags map[string]tagSettings, requested []string) ([]mount.Mount, error) {
	var mounts []mount.Mount
	seen := make(map[string]bool, len(requested))
	for _, name := range requested {
		if seen[name] {
			continue
		}
		seen[name] = true
		tag, known := tags[name]
		if !known {
			return nil, fmt.Errorf("field runnerTags: unknown runner tag %q", name)
		}
		for _, declared := range tag.Mounts {
			mounts = append(mounts, mount.Mount{
				Type:     mount.TypeBind,
				Source:   declared.Source,
				Target:   declared.Target,
				ReadOnly: declared.ReadOnly,
			})
		}
	}
	return mounts, nil
}
