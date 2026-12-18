package memorysuite

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Agents plays several agents that read, merge and write the same project
// note at once with memory.sh, on a new project from OPEN for each case.
// OPEN must serve concurrent requests with the server's atomic revision
// checks.
func Agents(t *testing.T, open Open) {
	t.Run("OneWriterWinsEachRound", func(t *testing.T) {
		t.Parallel()
		oneWriterWinsEachRound(t, open(t))
	})
	t.Run("FreeRunLosesNoUpdate", func(t *testing.T) {
		t.Parallel()
		freeRunLosesNoUpdate(t, open(t))
	})
}

const (
	agentCount     = 4
	notesPerAgent  = 3
	sharedKey      = "habits"
	retriesPerNote = 4 * agentCount * notesPerAgent
)

// agent is a job that adds its notes to the shared memory, one line each.
type agent struct {
	*job
	name    string
	written int
	merged  string // the content to write: what it read and its next note
}

func newAgents(t *testing.T, project Project) []*agent {
	t.Helper()
	agents := make([]*agent, agentCount)
	for i := range agents {
		agents[i] = &agent{job: newJob(t, project), name: fmt.Sprintf("agent-%d", i+1)}
	}
	return agents
}

func (a *agent) note(n int) string { return fmt.Sprintf("- %s note %d\n", a.name, n) }

// read reads the shared memory and merges the agent's next note into it.
func (a *agent) read() error {
	r, err := a.exec("read", "--project", sharedKey)
	if err == nil && r.code != 0 {
		err = fmt.Errorf("status %d: %s", r.code, r.stderr)
	}
	if err != nil {
		return fmt.Errorf("%s read: %w", a.name, err)
	}
	// read prints the content followed by a newline.
	a.merged = strings.TrimSuffix(r.stdout, "\n") + a.note(a.written+1)
	return nil
}

// write writes the merged content. It reports whether the write was
// accepted; a refusal must be a revision refusal, which asks for a new read.
func (a *agent) write(path string) (bool, error) {
	r, err := a.exec("write", "--project", sharedKey, "Habits", path)
	switch {
	case err != nil:
		return false, fmt.Errorf("%s write: %w", a.name, err)
	case r.code == 0:
		a.written++
		return true, nil
	case r.code == 3 && (strings.Contains(r.stderr, "changed since you read it") || strings.Contains(r.stderr, "was created since you read it")):
		return false, nil
	}
	return false, fmt.Errorf("%s write: status %d: %s", a.name, r.code, r.stderr)
}

// expectEveryNote checks that the shared memory holds every agent's notes
// exactly once and that each accepted write made one revision.
func expectEveryNote(t *testing.T, project Project, agents []*agent) {
	t.Helper()
	var want []string
	for _, a := range agents {
		for n := 1; n <= notesPerAgent; n++ {
			want = append(want, strings.TrimSuffix(a.note(n), "\n"))
		}
	}
	m, ok := project.Stored(t, sharedKey)
	if !ok || m.Deleted {
		t.Fatalf("memory %s = %+v (exists %v)", sharedKey, m, ok)
	}
	got := strings.Split(strings.TrimSuffix(m.Content, "\n"), "\n")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("memory %s holds\n%s\nwant every note once:\n%s", sharedKey, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if writes := int64(len(want)); m.Revision != writes {
		t.Fatalf("memory %s at revision %d after %d accepted writes", sharedKey, m.Revision, writes)
	}
}

// Every agent reads the same revision, then all write at once. ordos accepts
// exactly one write per round and refuses the others, whose agents read again
// and merge in the next round. The first round creates the memory, so its
// losers meet a key created since they read it.
func oneWriterWinsEachRound(t *testing.T, project Project) {
	agents := newAgents(t, project)
	for round := 1; ; round++ {
		var active []*agent
		for _, a := range agents {
			if a.written < notesPerAgent {
				active = append(active, a)
			}
		}
		if len(active) == 0 {
			break
		}
		if round > agentCount*notesPerAgent {
			t.Fatalf("round %d: more rounds than notes", round)
		}
		if errs := together(active, func(a *agent) error { return a.read() }); len(errs) > 0 {
			t.Fatal(joinErrors(errs))
		}
		paths := map[*agent]string{}
		for _, a := range active {
			paths[a] = a.file(a.merged)
		}
		var mu sync.Mutex
		var winners []string
		errs := together(active, func(a *agent) error {
			accepted, err := a.write(paths[a])
			if accepted {
				mu.Lock()
				winners = append(winners, a.name)
				mu.Unlock()
			}
			return err
		})
		if len(errs) > 0 {
			t.Fatal(joinErrors(errs))
		}
		if len(winners) != 1 {
			t.Fatalf("round %d: %d agents read the same revision and %v wrote it, want exactly one", round, len(active), winners)
		}
	}
	expectEveryNote(t, project, agents)
}

// Agents run without coordination: each reads, merges its next note and
// writes, and reads again whenever its write is refused. No accepted note is
// lost, whatever the interleaving.
func freeRunLosesNoUpdate(t *testing.T, project Project) {
	agents := newAgents(t, project)
	errs := together(agents, func(a *agent) error {
		for tries := 0; a.written < notesPerAgent; tries++ {
			if tries == retriesPerNote {
				return fmt.Errorf("%s: %d refused writes for %d notes", a.name, tries, notesPerAgent)
			}
			if err := a.read(); err != nil {
				return err
			}
			path, err := writeFile(a.work, a.merged)
			if err != nil {
				return err
			}
			if _, err := a.write(path); err != nil {
				return err
			}
		}
		return nil
	})
	if len(errs) > 0 {
		t.Fatal(joinErrors(errs))
	}
	expectEveryNote(t, project, agents)
}

// together runs DO for every agent concurrently and returns their failures.
func together(agents []*agent, do func(*agent) error) []error {
	var wg sync.WaitGroup
	failures := make([]error, len(agents))
	for i, a := range agents {
		wg.Go(func() { failures[i] = do(a) })
	}
	wg.Wait()
	return slices.DeleteFunc(failures, func(err error) bool { return err == nil })
}

func joinErrors(errs []error) string {
	lines := make([]string, len(errs))
	for i, err := range errs {
		lines[i] = err.Error()
	}
	return strings.Join(lines, "\n")
}
