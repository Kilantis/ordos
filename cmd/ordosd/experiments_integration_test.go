//go:build integration

package main

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// experimentServer publishes the workflow review, whose model and prompt depend
// on the arm of the experiment style. New elements draw the arm a.
func experimentServer(t *testing.T) *server {
	t.Helper()
	s := definitionServer(t, func(o *api.Options) { o.Authenticator = trialCallers{} })
	publishExperiment(t, s, func(d *api.Definitions) {
		d.Experiments = map[string]definitions.Experiment{"style": {"a": 1, "b": 0}}
		d.Variables = map[string]definitions.Variable{
			"model":  {Experiment: "style", Arms: map[string]string{"a": "large", "b": "small"}},
			"prompt": {Experiment: "style", Arms: map[string]string{"a": "review", "b": "review-short"}},
		}
		d.Prompts = map[string]string{"review": "Review it all.", "review-short": "Review."}
		d.Workflows["review"] = api.WorkflowSpec{
			Steps: []api.WorkflowStep{{Name: "read", Jobs: []string{"read"}}},
			Jobs: map[string]api.WorkflowJob{"read": {
				Image: "alpine", Env: map[string]api.WorkflowValue{"MODEL": {Variable: new("model")}},
				Commands: []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Prompt{{Variable: "prompt"}}}},
			}},
		}
	})
	return s
}

func publishExperiment(t *testing.T, s *server, change func(*api.Definitions)) {
	t.Helper()
	draft := editTrialDraft(t, s, change)
	call(t, s, "operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusOK)
}

func setWeights(a, b int) func(*api.Definitions) {
	return func(d *api.Definitions) { d.Experiments["style"] = definitions.Experiment{"a": a, "b": b} }
}

func reviewRun(t *testing.T, s *server, element string) api.Run {
	t.Helper()
	return decode[api.Run](t, call(t, s, "operator", http.MethodPost, "/api/v1/runs", api.StartRun{Workflow: "review", Element: ticket(element)}, http.StatusCreated))
}

// expectArm checks what a run records and what its job receives.
func expectArm(t *testing.T, s *server, run api.Run, arm, model, prompt string) {
	t.Helper()
	if !maps.Equal(run.Arms, map[string]string{"style": arm}) {
		t.Errorf("run of %s: arms = %v, want %s", run.Element.ID, run.Arms, arm)
	}
	definition, err := s.engine.GetRunWorkflow(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	job := definition.Spec.Steps[0].Jobs[0].Spec
	values, err := s.launcher.attemptValues("attempt-"+run.ID, job)
	if err != nil || values.Variables["model"] != model {
		t.Errorf("arm %s: model = %q, %v; want %q", arm, values.Variables["model"], err, model)
	}
	if text, complete := job.Commands[0].Prompt.Body(); !complete || text != prompt {
		t.Errorf("arm %s: prompt = %q, want %q", arm, text, prompt)
	}
}

func TestExperiments_AnElementKeepsItsArm(t *testing.T) {
	s := experimentServer(t)
	expectArm(t, s, reviewRun(t, s, "one"), "a", "large", "Review it all.")

	publishExperiment(t, s, setWeights(0, 1))
	expectArm(t, s, reviewRun(t, s, "one"), "a", "large", "Review it all.")
	expectArm(t, s, reviewRun(t, s, "two"), "b", "small", "Review.")
	detail := decode[api.ElementDetail](t, call(t, s, "operator", http.MethodGet, "/api/v1/elements/ticket/two", nil, http.StatusOK))
	if !maps.Equal(detail.Arms, map[string]string{"style": "b"}) {
		t.Errorf("arms of the element = %v", detail.Arms)
	}

	publishExperiment(t, s, func(d *api.Definitions) {
		d.Experiments["style"] = definitions.Experiment{"b": 1}
		for _, variable := range d.Variables {
			delete(variable.Arms, "a")
		}
	})
	expectArm(t, s, reviewRun(t, s, "one"), "b", "small", "Review.")
}

func TestExperiments_ATrialTakesAnArmTheElementDoesNotKeep(t *testing.T) {
	s := experimentServer(t)
	draft := editTrialDraft(t, s, func(*api.Definitions) {})
	start := func(element string, arms map[string]string, status int) []byte {
		return call(t, s, "operator", http.MethodPost, trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "review", Element: ticket(element), Arms: arms}, status)
	}
	expectArm(t, s, decode[api.Run](t, start("one", map[string]string{"style": "b"}, http.StatusCreated)), "b", "small", "Review.")
	expectArm(t, s, reviewRun(t, s, "one"), "a", "large", "Review it all.")
	expectArm(t, s, decode[api.Run](t, start("one", nil, http.StatusCreated)), "a", "large", "Review it all.")
	for _, arms := range []map[string]string{{"style": "c"}, {"other": "a"}} {
		if answer := string(start("one", arms, http.StatusBadRequest)); !strings.Contains(answer, "arms") {
			t.Errorf("arms %v: %s", arms, answer)
		}
	}
}

func TestExperiments_AChangeOfWeightsAffectsTheWorkflow(t *testing.T) {
	s := experimentServer(t)
	draft := editTrialDraft(t, s, setWeights(1, 1))
	check := decode[api.DraftCheck](t, call(t, s, "operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":validate", nil, http.StatusOK))
	if len(check.Affected) != 1 || check.Affected[0].Path != "workflows/review/" {
		t.Errorf("affected = %+v", check.Affected)
	}
	draft = editTrialDraft(t, s, func(d *api.Definitions) { d.Variables["prompt"].Arms["b"] = "absent" })
	if answer := string(call(t, s, "operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest)); !strings.Contains(answer, "absent") {
		t.Errorf("a prompt no one declares: %s", answer)
	}
}

func TestExperiments_StatisticsCompareArms(t *testing.T) {
	s := experimentServer(t)
	reviewRun(t, s, "one")
	reviewRun(t, s, "two")
	publishExperiment(t, s, setWeights(0, 1))
	reviewRun(t, s, "three")
	draft := editTrialDraft(t, s, func(*api.Definitions) {})
	call(t, s, "operator", http.MethodPost, trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "review", Element: ticket("four")}, http.StatusCreated)
	page := decode[reporting.StatisticsPage](t, call(t, s, "operator", http.MethodGet, "/api/v1/statistics/runs?groupBy=arm&experiment=style", nil, http.StatusOK))
	counts := make(map[string]int64)
	for _, row := range page.Items {
		counts[row.Key] += row.Count
	}
	if !maps.Equal(counts, map[string]int64{"a": 2, "b": 1}) {
		t.Errorf("runs by arm = %v", counts)
	}
	call(t, s, "operator", http.MethodGet, "/api/v1/statistics/usage?groupBy=arm&experiment=style", nil, http.StatusOK)
	call(t, s, "operator", http.MethodGet, "/api/v1/statistics/jobs?groupBy=arm&experiment=style", nil, http.StatusOK)
	call(t, s, "operator", http.MethodGet, "/api/v1/statistics/runs?groupBy=arm", nil, http.StatusBadRequest)
}

func TestExperiments_AdmissionRollbackAndConcurrentDraws(t *testing.T) {
	s := experimentServer(t)
	request := workflow.RunRequest{WorkflowID: "review", Element: workflow.Element{Type: "ticket", ID: "one"}}
	failed := errors.New("input failed")
	ctx := workflowstore.WithAdmissionInput(t.Context(), func(context.Context, *sql.Tx) error { return failed })
	if _, err := s.engine.CreateRun(ctx, request); !errors.Is(err, failed) {
		t.Fatalf("admission: %v", err)
	}
	publishExperiment(t, s, setWeights(0, 1))
	expectArm(t, s, reviewRun(t, s, "one"), "b", "small", "Review.")
	publishExperiment(t, s, setWeights(1, 1))
	request.Element.ID = "two"
	var wg sync.WaitGroup
	arms := make([]string, 12)
	for i := range arms {
		wg.Go(func() {
			run, err := s.engine.CreateRun(t.Context(), request)
			if err != nil {
				t.Error(err)
				return
			}
			arms[i] = run.Spec.Arms["style"]
		})
	}
	wg.Wait()
	record, err := s.elementRecords.Get(t.Context(), "ticket", "two")
	if err != nil {
		t.Fatal(err)
	}
	for _, arm := range arms {
		if arm == "" || arm != record.Arms["style"] {
			t.Fatalf("runs %v, element %v", arms, record.Arms)
		}
	}
}

func TestExperiments_TrialChecksInheritedChoices(t *testing.T) {
	s := experimentServer(t)
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		d.Context = definitions.Prompt{{Variable: "choice"}}
		d.Variables["choice"] = definitions.Variable{Experiment: "style", Arms: map[string]string{"a": "review", "b": "unknown"}}
	})
	answer := call(t, s, "operator", http.MethodPost, trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "review", Element: ticket("one")}, http.StatusBadRequest)
	if !strings.Contains(string(answer), "unknown") {
		t.Errorf("trial refusal: %s", answer)
	}
}

func TestExperiments_UnusedDeclarationsDoNotAssignArms(t *testing.T) {
	s := experimentServer(t)
	publishExperiment(t, s, func(d *api.Definitions) {
		spec := d.Workflows["review"]
		spec.Jobs["unused"] = spec.Jobs["read"]
		spec.Jobs["read"] = api.WorkflowJob{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}
	})
	if run := reviewRun(t, s, "one"); len(run.Arms) > 0 {
		t.Errorf("unused experiment: %v", run.Arms)
	}
}
