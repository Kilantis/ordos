package docker

import (
	"context"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// jobImage is the image the jobs in these tests run in.
const jobImage = "alpine:3.22"

// An execution identifier beginning with a digit. Naming also supports arbitrary
// job names; the other cases exercise sanitization and truncation.
const executionID = "7q3n8fk2wr5tzb9jv6hxc4m0ds"

// Reserved labels override user labels to preserve job identity and prevent
// another project from discovering and stopping these containers as orphans.
func TestLabelsFor_ReservedLabelsOverrideConfig(t *testing.T) {
	cases := []struct {
		name     string
		declared map[string]string
		want     map[string]string
	}{
		{
			name:     "no configured labels",
			declared: nil,
			want:     map[string]string{jobLabel: "build", projectLabel: testProjectID},
		},
		{
			name:     "additional label",
			declared: map[string]string{"team": "platform"},
			want:     map[string]string{"team": "platform", jobLabel: "build", projectLabel: testProjectID},
		},
		{
			name:     "execution label override",
			declared: map[string]string{jobLabel: "something else"},
			want:     map[string]string{jobLabel: "build", projectLabel: testProjectID},
		},
		{
			name:     "project label override",
			declared: map[string]string{projectLabel: "somebody else"},
			want:     map[string]string{jobLabel: "build", projectLabel: testProjectID},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := labelsFor(c.declared, jobLabel, "build", projectLabel, testProjectID); !maps.Equal(got, c.want) {
				t.Errorf("configured labels %v produced %v, want %v", c.declared, got, c.want)
			}
		})
	}
}

// Convert CPU millicores to Docker NanoCPUs and apply the memory request as a
// reservation. Nonpositive amounts are omitted, matching the Kubernetes driver.
func TestResources_UnitsAndNonpositiveAmounts(t *testing.T) {
	cases := []struct {
		name                       string
		req                        contract.Job
		nanos, memory, reservation int64
	}{
		{
			name:        "1500 millicores, 512 MiB limit and 256 MiB request",
			req:         contract.Job{Limits: compute.Values{CPU: 1500, Memory: 536870912}, Requests: compute.Values{Memory: 268435456}},
			nanos:       1500000000,
			memory:      536870912,
			reservation: 268435456,
		},
		{
			name:  "one millicore",
			req:   contract.Job{Limits: compute.Values{CPU: 1}},
			nanos: 1000000,
		},
		{
			name: "unlimited resources",
			req:  contract.Job{},
		},
		{
			name:   "negative CPU limit omitted",
			req:    contract.Job{Limits: compute.Values{CPU: -1500, Memory: 536870912}},
			memory: 536870912,
		},
		{
			name:  "negative memory amounts omitted",
			req:   contract.Job{Limits: compute.Values{CPU: 1500, Memory: -536870912}, Requests: compute.Values{Memory: -1}},
			nanos: 1500000000,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := resources(c.req)
			if got.NanoCPUs != c.nanos || got.Memory != c.memory || got.MemoryReservation != c.reservation {
				t.Errorf("resources(%+v) = NanoCPUs %d, Memory %d, MemoryReservation %d; want %d, %d, %d",
					c.req, got.NanoCPUs, got.Memory, got.MemoryReservation, c.nanos, c.memory, c.reservation)
			}
		})
	}
}

func TestStart_RejectsCPUConversionOverflowBeforeContactingDaemon(t *testing.T) {
	job := testJob()
	job.Limits.CPU = math.MaxInt64/1_000_000 + 1
	if _, err := (&Docker{}).Start(t.Context(), job); err == nil || !strings.Contains(err.Error(), "CPU limit") {
		t.Fatalf("overflowing CPU accepted: %v", err)
	}
	job.Limits.CPU--
	if got := resources(job).NanoCPUs; got != job.Limits.CPU*1_000_000 || got <= 0 {
		t.Fatalf("largest valid CPU conversion = %d", got)
	}
}

// Docker has no portable CPU request or disk size, so those amounts are named
// for ordos log instead of being applied.
func TestUnsupportedResources_NamesCPURequestAndDisk(t *testing.T) {
	job := contract.Job{
		Requests: compute.Values{CPU: 500, Memory: 1 << 30, Disk: 1 << 30},
		Limits:   compute.Values{CPU: 1000, Memory: 2 << 30, Disk: 2 << 30},
	}
	if got, want := unsupportedResources(job), []string{"requests.cpu", "requests.disk", "limits.disk"}; !slices.Equal(got, want) {
		t.Errorf("unsupportedResources = %v, want %v", got, want)
	}
	if got := unsupportedResources(contract.Job{Limits: compute.Values{CPU: 1000, Memory: 1 << 30}}); got != nil {
		t.Errorf("unsupportedResources = %v, want none for CPU and memory limits", got)
	}
}

// Reject negative durations before converting to seconds: Docker interprets a
// negative timeout as unlimited, while conversion could hide subsecond negatives.
func TestStop_NegativeGrace(t *testing.T) {
	for _, grace := range []time.Duration{-time.Second, -30 * time.Second, -time.Millisecond, -900 * time.Millisecond} {
		want := fmt.Sprintf("stopping container 0f1e2d on : grace period must be nonnegative, got %s", grace)

		err := (&Docker{}).Stop(t.Context(), contract.Handle("0f1e2d"), grace)

		if err == nil {
			t.Errorf("Stop with grace %s returned no error, want %q", grace, want)
		} else if err.Error() != want {
			t.Errorf("Stop with grace %s: %v, want %q", grace, err, want)
		}
	}
}

// Missing required fields fail before contacting Docker and identify the field
// in a CreateError. The entrypoint replaces the image default to fetch the worker.
func TestStart_MissingRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		job  contract.Job
		want string
	}{
		{
			name: "missing name",
			job:  contract.Job{Image: jobImage, Entrypoint: []string{"sh", "-c", "..."}},
			want: "starting job: field executionID must not be empty",
		},
		{
			name: "missing image",
			job:  contract.Job{ExecutionID: "build", Entrypoint: []string{"sh", "-c", "..."}},
			want: "starting job build: field image must not be empty",
		},
		{
			name: "missing entrypoint",
			job:  contract.Job{ExecutionID: "build", Image: jobImage},
			want: "starting job build: field entrypoint must not be empty",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := (&Docker{}).Start(t.Context(), c.job)

			if err == nil {
				t.Fatalf("invalid job returned handle %v without error, want %q", got, c.want)
			}
			if err.Error() != c.want {
				t.Errorf("error = %v, want %q", err, c.want)
			}
			if why := contract.FailureOf(err); why != contract.CreateError {
				t.Errorf("failure stage = %s, want %s", why, contract.CreateError)
			}
		})
	}
}

// Names combine ordos prefix, a sanitized and truncated job name, and an
// eight-digit hash suffix derived from the complete job name.
func TestContainerName_Format(t *testing.T) {
	const head = "ordos-" + testProjectID + "-"
	cases := []struct {
		name string
		job  string
		want string
	}{
		{name: "generated execution ID", job: executionID, want: head + executionID + "-"},
		{name: "plain name", job: "build", want: head + "build-"},
		{name: "dots and underscores", job: "test.unit_2", want: head + "test.unit_2-"},
		{name: "slash and spaces", job: "publish/site to staging", want: head + "publish-site-to-staging-"},
		{name: "non-ASCII characters", job: "déploie", want: head + "d-ploie-"},
		{name: "long name truncated", job: strings.Repeat("a", 60), want: head + strings.Repeat("a", maxNameBytes) + "-"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := containerName(testProjectID, c.job)

			hash, found := strings.CutPrefix(got, c.want)
			if !found {
				t.Fatalf("containerName(%q) = %q, want prefix %q", c.job, got, c.want)
			}
			if len(hash) != 8 {
				t.Fatalf("containerName(%q) = %q, want prefix %q plus eight-character hash", c.job, got, c.want)
			}
			for _, r := range hash {
				if (r < 'a' || r > 'f') && (r < '0' || r > '9') {
					t.Errorf("containerName(%q) = %q, suffix after %q is not hexadecimal", c.job, got, c.want)
					break
				}
			}
		})
	}
}

// Deterministic names let repeated starts find the same container. The hash
// distinguishes these inputs whose readable prefixes collide after sanitizing
// or truncation; it does not guarantee that all possible names are collision-free.
func TestContainerName_DeterministicAndDistinguishesSimilarInputs(t *testing.T) {
	similarNames := []string{
		"deploy/site",
		"deploy site",
		"deploy:site",
		strings.Repeat("a", 51) + "-one",
		strings.Repeat("a", 51) + "-two",
	}

	jobsByContainerName := map[string]string{}
	for _, jobName := range similarNames {
		got := containerName(testProjectID, jobName)

		if again := containerName(testProjectID, jobName); again != got {
			t.Errorf("containerName(%q) changed between calls: %q then %q", jobName, got, again)
		}
		if previous, exists := jobsByContainerName[got]; exists {
			t.Errorf("distinct inputs %q and %q produced same name %q", previous, jobName, got)
		}
		jobsByContainerName[got] = jobName
	}

	// A fixed expected value catches process-seeded hashes that two calls in
	// the same process would miss, preserving identity across server restarts.
	const expectedName = "ordos-brest-7q3n8fk2wr5tzb9jv6hxc4m0ds-35a284a4"
	if got := containerName(testProjectID, executionID); got != expectedName {
		t.Errorf("containerName(%q) = %q, want stable value %q",
			executionID, got, expectedName)
	}
}

// Stable ordering makes container configurations reproducible and comparable.
func TestEnvironmentOf_SortedByName(t *testing.T) {
	cases := []struct {
		name      string
		variables map[string]string
		want      []string
	}{
		{
			name: "unsorted variables",
			variables: map[string]string{
				"PATH":        "/usr/bin",
				"ORDOS_TOKEN": "a-token",
				"TZ":          "UTC",
				"ORDOS_RUN":   "17",
				"HOME":        "/root",
				"ORDOS_JOB":   "build",
			},
			want: []string{
				"HOME=/root",
				"ORDOS_JOB=build",
				"ORDOS_RUN=17",
				"ORDOS_TOKEN=a-token",
				"PATH=/usr/bin",
				"TZ=UTC",
			},
		},
		{
			name:      "equals sign in value",
			variables: map[string]string{"ORDOS_INPUT": "version=1.2.0"},
			want:      []string{"ORDOS_INPUT=version=1.2.0"},
		},
		{
			name:      "empty environment",
			variables: nil,
			want:      []string{},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := environmentOf(c.variables); !slices.Equal(got, c.want) {
				t.Errorf("environmentOf(%v) = %q, want %q", c.variables, got, c.want)
			}
		})
	}
}

// Pin the message limit independently of the production constant.
const expectedErrorLimit = 250

// A response large enough to exercise message truncation.
const oversizedErrorBytes = 4096

// Health, listing and stop errors are unclassified but still size-limited before
// they reach reconciliation logs and run records.
func TestDocker_NonJobErrorsBoundedAndUnclassified(t *testing.T) {
	failureResponse := answers(http.StatusInternalServerError, errorBody(strings.Repeat("x", oversizedErrorBytes)))
	healthRunner := newHandlerRunner(t, failureResponse)
	runner, daemon := newTestRunner(t)
	daemon.list = failureResponse
	daemon.stop = failureResponse

	for _, c := range []struct {
		name string
		call func(context.Context) error
	}{
		{"health", healthRunner.CheckHealth},
		{"listing",
			func(ctx context.Context) error { _, err := runner.ListContainers(ctx); return err }},
		{"stop",
			func(ctx context.Context) error { return runner.Stop(ctx, testContainerID, time.Second) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := c.call(t.Context())

			if err == nil {
				t.Fatal("daemon failure returned no error")
			}
			if got := contract.FailureOf(err); got != contract.CreateError {
				t.Errorf("%s failure stage = %s, want unclassified default %s",
					c.name, got, contract.CreateError)
			}
			if got := len(err.Error()); got > expectedErrorLimit {
				t.Errorf("%s error size = %d bytes, want at most %d",
					c.name, got, expectedErrorLimit)
			}
		})
	}
}
