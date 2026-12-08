package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/selftest"
)

// Selftest runs installation checks and reads their report. Starting a check
// returns while it runs: a check starts containers and can take minutes, so
// clients read the report again to follow it.
type Selftest interface {
	// Start begins a check. ErrCheckRunning means one is already in progress.
	Start(ctx context.Context) (selftest.Report, error)
	// Latest returns the most recent report. ErrNoReport means none has run.
	Latest(ctx context.Context) (selftest.Report, error)
}

// ErrCheckRunning and ErrNoReport are the conditions the routes translate into
// stable error codes. Implementations return errors matching these.
var (
	ErrCheckRunning = errors.New("an installation check is already running")
	ErrNoReport     = errors.New("no installation check has run")
)

// SelftestStage describes one check and its result.
type SelftestStage struct {
	Name   string `json:"name" doc:"Stage identifier, stable across versions."`
	State  string `json:"state" enum:"pending,succeeded,failed,skipped" doc:"Stage status."`
	Detail string `json:"detail,omitempty" doc:"Failure diagnostic with confidential values masked."`
}

// SelftestReport is retained after the check's temporary run is removed.
type SelftestReport struct {
	ID        string          `json:"id" doc:"Check identifier."`
	State     string          `json:"state" enum:"running,passed,failed,interrupted" doc:"Check status."`
	Image     string          `json:"image" doc:"Container image the check ran, after applying the configured default."`
	RunID     string          `json:"runId,omitempty" doc:"Temporary run identifier. The run is removed after the check."`
	StartedAt time.Time       `json:"startedAt"`
	EndedAt   *time.Time      `json:"endedAt,omitempty" doc:"Absent while the check runs."`
	Stages    []SelftestStage `json:"stages" doc:"Stages in the order the check reaches them."`
	Removed   bool            `json:"removed" doc:"Whether every trace of the check's run was deleted."`
	// RemovalDetail describes incomplete cleanup.
	RemovalDetail string `json:"removalDetail,omitempty"`
}

type selftestOutput struct{ Body SelftestReport }

func (s *Server) mountSelftest(group huma.API) {
	mount(group, access.ProjectSelftest, huma.Operation{
		OperationID: "start-selftest",
		Summary:     "Check the installation",
		Description: "Check container execution, worker access, artifact transfers and logs. " +
			"Runs asynchronously, including on standby, using reserved capacity. Read the report to follow progress.",
		Method: http.MethodPost, Path: "/project:selftest", DefaultStatus: http.StatusAccepted, Errors: refusals,
	}, s.startSelftest)
	mount(group, access.ProjectSelftestGet, huma.Operation{
		OperationID: "read-selftest",
		Summary:     "Read the latest installation check",
		Description: "Return the most recent check report. Only the latest is kept: starting a check replaces the previous report.",
		Method:      http.MethodGet, Path: "/project/selftest", Errors: refusals,
	}, s.readSelftest)
}

func (s *Server) startSelftest(ctx context.Context, _ *struct{}) (*selftestOutput, error) {
	report, err := s.opts.Selftest.Start(ctx)
	if errors.Is(err, ErrCheckRunning) {
		return nil, Refuse(Conflict, "an installation check is already running; read it before starting another")
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "start the installation check", err)
	}
	return &selftestOutput{Body: showSelftest(report)}, nil
}

func (s *Server) readSelftest(ctx context.Context, _ *struct{}) (*selftestOutput, error) {
	report, err := s.opts.Selftest.Latest(ctx)
	if errors.Is(err, ErrNoReport) {
		return nil, Refuse(NotFound, "no installation check has run on this project")
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the installation check", err)
	}
	return &selftestOutput{Body: showSelftest(report)}, nil
}

// showSelftest converts a report into its public representation.
func showSelftest(report selftest.Report) SelftestReport {
	shown := SelftestReport{
		ID:            report.ID,
		State:         string(report.State),
		Image:         report.Image,
		RunID:         report.RunID,
		StartedAt:     report.StartedAt,
		Stages:        make([]SelftestStage, 0, len(report.Stages)),
		Removed:       report.Removed,
		RemovalDetail: report.RemovalDetail,
	}
	if !report.EndedAt.IsZero() {
		ended := report.EndedAt
		shown.EndedAt = &ended
	}
	for _, stage := range report.Stages {
		shown.Stages = append(shown.Stages, SelftestStage{Name: stage.Name, State: string(stage.State), Detail: stage.Detail})
	}
	return shown
}
