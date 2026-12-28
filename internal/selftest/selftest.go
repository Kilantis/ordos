// Package selftest describes an installation check that exercises the whole
// execution chain: the server starts a real run of a reserved workflow, its
// container downloads the worker, the worker calls back, reads the check
// file from the project collection, uploads a run object, and a second job
// reads it back.
//
// The package owns the reserved definition and the shape of the report.
// Running the check and removing its traces belong to the server, which
// connects the workflow engine, execution state and the object catalogue.
package selftest

import (
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// Reserved names. The workflow identifier is reserved: operator definitions
// cannot declare it, and publication neither replaces nor deletes it.
const (
	WorkflowID = "ordos-selftest"
	// ElementType groups check runs under their own element namespace.
	ElementType = "selftest"
	// ProbeStep and VerifyStep prove a transfer between separate containers.
	ProbeStep  = "probe"
	VerifyStep = "verify"
)

// DefaultImage runs the check on an installation that has not configured one.
// The image needs a shell and curl or wget, like any image ordos runs.
const DefaultImage = "busybox:latest"

// Workdir uses /tmp so the check's jobs can write files when running as a
// non-root user, including a UID absent from the image's user database.
const Workdir = "/tmp"

// probeMarker identifies the check file. The probe job refuses content that
// does not carry it, so an empty or truncated download fails the check
// instead of passing silently.
const probeMarker = "ordos-selftest-probe"

// ProbeKey is the global file the probe job reads, and ProbeContent
// is what it holds. The server writes the object before every check, so an
// operator who edits or deletes it does not break the next one.
const (
	ProbeKey     = "ordos-selftest/probe.txt"
	ProbeContent = probeMarker + "\nPublished by the installation check and read by its probe job.\n"
)

// Definition returns the reserved workflow for the supplied image.
//
// The probe verifies the check file's marker and uploads it with its execution ID.
// The verify job reads it back and rejects its own execution ID, proving a
// transfer through the object catalogue between separate containers.
func Definition(image string) workflow.Spec[definitions.Job] {
	if image == "" {
		image = DefaultImage
	}
	spec := workflow.Spec[definitions.Job]{
		Description: "Checks that jobs start and exchange files",
		// A check never waits for another run of the same element, and its
		// timeout bounds an ordos project whose runtime accepts containers but never
		// starts them.
		Timeout: workflow.Duration(10 * time.Minute),
		Steps: []workflow.Step[definitions.Job]{{
			Name:        ProbeStep,
			Description: "Reads and writes files from a container",
			Jobs: []workflow.Job[definitions.Job]{{
				Name:        ProbeStep,
				Description: "Reads the check file and publishes a copy",
				Timeout:     workflow.Duration(5 * time.Minute),
				Spec: definitions.Job{
					Image:   image,
					Workdir: Workdir,
					Commands: []definitions.Command{{
						Run: new("set -e\n" +
							"ordosw files get " + ProbeKey + " probe.txt\n" +
							"grep -q " + probeMarker + " probe.txt\n" +
							"mkdir -p published\n" +
							"echo " + probeMarker + " > published/probe.txt\n" +
							"echo \"$ORDOS_EXECUTION\" >> published/probe.txt\n" +
							"ordosw scratch put published/probe.txt selftest/probe.txt\n"),
					}},
					Access: objects.Access{Write: objects.WriteAccess{Scratch: true}},
				},
			}},
		}, {
			Name:        VerifyStep,
			Description: "Reads the files from another container",
			Jobs: []workflow.Job[definitions.Job]{{
				Name:        VerifyStep,
				Description: "Checks that the copy comes from the other container",
				Timeout:     workflow.Duration(5 * time.Minute),
				Spec: definitions.Job{
					Image:   image,
					Workdir: Workdir,
					Commands: []definitions.Command{{
						Run: new("set -e\n" +
							"mkdir -p published\n" +
							"ordosw scratch get selftest/probe.txt published/probe.txt\n" +
							"grep -q " + probeMarker + " published/probe.txt\n" +
							"published=$(sed -n 2p published/probe.txt)\n" +
							"test -n \"$published\"\n" +
							"test \"$published\" != \"$ORDOS_EXECUTION\"\n"),
					}},
				},
			}},
		}},
	}
	spec.Jobs = make(map[string]workflow.Job[definitions.Job])
	for _, step := range spec.Steps {
		for _, job := range step.Jobs {
			spec.Jobs[job.Name] = job
		}
	}
	return spec

}
