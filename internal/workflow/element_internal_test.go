package workflow

import (
	"strings"
	"testing"
)

// External identifiers may start with digits, as in issue/482. Hyphens only
// separate letters and digits.
func TestElementPart_Syntax(t *testing.T) {
	valid := []string{"issue", "482", "release-9", "9", "a", "issue-482", "a-b-c"}
	for _, part := range valid {
		if !isElementPart(part, maxElementIDBytes) {
			t.Errorf("valid element part %q rejected", part)
		}
	}
	invalid := []string{"", "Issue", "issue/482", "issue 482", "issue_482", "issué",
		"-", "-issue", "issue-", "issue--482", "--"}
	for _, part := range invalid {
		if isElementPart(part, maxElementIDBytes) {
			t.Errorf("invalid element part %q accepted", part)
		}
	}
}

func TestElementPart_TypeLengthBoundary(t *testing.T) {
	kind := make([]byte, maxElementTypeBytes)
	for index := range kind {
		kind[index] = 'a'
	}
	if !isElementPart(string(kind), maxElementTypeBytes) {
		t.Errorf("element type at length limit %d rejected", maxElementTypeBytes)
	}
	if isElementPart(string(kind)+"a", maxElementTypeBytes) {
		t.Errorf("element type beyond length limit accepted: %d bytes", maxElementTypeBytes+1)
	}
}

// handover declares a build workflow whose ship action starts a deploy run.
func handover(t *testing.T) *project {
	t.Helper()
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "other"))
	output := job("one")
	output.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{output},
		Transitions: []Transition{{On: "ship", Workflow: "deploy"}},
	}}})
	return f
}

// storeElement replaces a stored run's element, as for a run stored before
// the current element rule applied.
func (f *project) storeElement(runID string, element Element) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	for index := range f.store.runs {
		if f.store.runs[index].ID == runID {
			f.store.runs[index].Spec.Element = element
		}
	}
}

func (f *project) deployRuns(t *testing.T) []Run {
	t.Helper()
	page, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the runs of deploy: %v", err)
	}
	return page.Items
}

func TestTransition_SuccessorKeepsStoredElementOutsideSlugRule(t *testing.T) {
	f := handover(t)
	run := f.start(t, "build", "one")
	stored := Element{Type: "issue-", ID: "one--legacy"}
	f.storeElement(run.ID, stored)
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "ship"})

	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("source state = %s, want succeeded", state)
	}
	if destinations := f.deployRuns(t); len(destinations) != 1 || destinations[0].Spec.Element != stored {
		t.Errorf("destinations = %+v, want one run for %v", destinations, stored)
	}
}

func TestTransition_OutputElementMustBeSlug(t *testing.T) {
	f := handover(t)
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "ship", Element: &Element{Type: "issue", ID: "release-"}})

	source := f.run(t, run.ID)
	if source.Status.State != RunFailed || !strings.Contains(source.Status.Result.Detail, "element.id") {
		t.Errorf("source state = %s, detail %q, want failed on element.id", source.Status.State, source.Status.Result.Detail)
	}
	if destinations := f.deployRuns(t); len(destinations) != 0 {
		t.Errorf("destinations = %+v, want none", destinations)
	}
}
