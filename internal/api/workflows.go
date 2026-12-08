package api

import "context"

type workflowInput struct {
	Workflow string `path:"workflow" doc:"Workflow ID."`
}

// pauseWorkflow prevents further progression while active jobs finish.
func (s *Server) pauseWorkflow(ctx context.Context, in *workflowInput) (*emptyResponse, error) {
	if err := s.opts.Engine.PauseWorkflow(ctx, in.Workflow); err != nil {
		return nil, translateError(ctx, s.opts.Log, "pause the workflow", err)
	}
	return &emptyResponse{}, nil
}

// resumeWorkflow resumes a paused workflow.
func (s *Server) resumeWorkflow(ctx context.Context, in *workflowInput) (*emptyResponse, error) {
	if err := s.opts.Engine.ResumeWorkflow(ctx, in.Workflow); err != nil {
		return nil, translateError(ctx, s.opts.Log, "resume the workflow", err)
	}
	return &emptyResponse{}, nil
}

// stopWorkflow cancels all unfinished runs, including queued and paused runs.
func (s *Server) stopWorkflow(ctx context.Context, in *workflowInput) (*emptyResponse, error) {
	if err := s.opts.Engine.CancelWorkflowRuns(ctx, in.Workflow); err != nil {
		return nil, translateError(ctx, s.opts.Log, "stop the workflow", err)
	}
	return &emptyResponse{}, nil
}
