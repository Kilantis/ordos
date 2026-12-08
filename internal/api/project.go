package api

import "context"

// Standby selects whether shutdown of active work is forced.
type Standby struct {
	Force bool `json:"force,omitempty" doc:"Stop active work. Omitted or false allows active jobs to finish while blocking new work."`
}

// Status reports admission state and current execution counts.
type Status struct {
	Paused      bool `json:"paused" doc:"Whether admission of new work is paused."`
	Capacity    int  `json:"capacity" doc:"Maximum concurrent jobs."`
	JobsRunning int  `json:"jobsRunning" doc:"Jobs currently occupying capacity slots."`
	RunsRunning int  `json:"runsRunning" doc:"Currently running runs."`
	RunsQueued  int  `json:"runsQueued" doc:"Runs waiting in the queue."`
}

// HealthPage is public monitoring data, limited to component names and
// availability. It must not disclose backend addresses, buckets or paths.
type HealthPage struct {
	Up         bool        `json:"up" doc:"Whether all components are available."`
	Components []Component `json:"components" doc:"One entry for each component of ordos."`
}

type standbyInput struct {
	// An omitted body selects the default non-forced standby mode.
	Body *Standby
}

type statusOutput struct {
	Body Status
}

type healthOutput struct {
	Body HealthPage
}

// standby stops admission and optionally stops active work.
func (s *Server) standby(ctx context.Context, in *standbyInput) (*statusOutput, error) {
	force := false
	if in.Body != nil {
		force = in.Body.Force
	}
	if err := s.opts.Project.Standby(ctx, force); err != nil {
		return nil, translateError(ctx, s.opts.Log, "put ordos on standby", err)
	}
	return s.readStatus(ctx)
}

// resumeProject reopens admission without resetting counters or timestamps.
func (s *Server) resumeProject(ctx context.Context, _ *struct{}) (*statusOutput, error) {
	if err := s.opts.Project.Resume(ctx); err != nil {
		return nil, translateError(ctx, s.opts.Log, "resume ordos", err)
	}
	return s.readStatus(ctx)
}

// readProjectStatus reports current capacity and admission state.
func (s *Server) readProjectStatus(ctx context.Context, _ *struct{}) (*statusOutput, error) {
	return s.readStatus(ctx)
}

// readStatus returns the state after standby or resume so clients need no
// separate request to observe the result.
func (s *Server) readStatus(ctx context.Context) (*statusOutput, error) {
	status, err := s.opts.Engine.GetStatus(ctx)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read project status", err)
	}
	return &statusOutput{Body: Status{
		Paused:      status.Paused,
		Capacity:    status.Capacity,
		JobsRunning: status.JobsRunning,
		RunsRunning: status.RunsRunning,
		RunsQueued:  status.RunsQueued,
	}}, nil
}

// readHealth always returns 200 with component availability in the body. This
// lets monitors distinguish a responsive server with a failed dependency from
// an unreachable server.
func (s *Server) readHealth(ctx context.Context, _ *struct{}) (*healthOutput, error) {
	components := s.opts.Health.Components(ctx)
	page := HealthPage{Up: true, Components: components}
	if page.Components == nil {
		page.Components = []Component{}
	}
	for _, component := range components {
		if !component.Up {
			page.Up = false
		}
	}
	return &healthOutput{Body: page}, nil
}
