package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/conversations"
	conversationstore "code.kilantis.com/ordos/internal/conversations/store"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

// conversationsPort associates conversations with runs, jobs and elements.
type conversationsPort struct {
	*conversationstore.Store
	server *server
}

func (p *conversationsPort) Receive(ctx context.Context, executionID string, batch conversations.Batch) error {
	origin := func(ctx context.Context, tx *sql.Tx) (conversations.Conversation, error) {
		attempt, err := p.server.workflows.GetJobRunTx(ctx, tx, executionID)
		if err != nil {
			return conversations.Conversation{}, err
		}
		commands := attempt.Spec.Job.Commands
		if batch.Command >= len(commands) || commands[batch.Command].Agent == nil || commands[batch.Command].Input != protocol.PromptOverACP {
			return conversations.Conversation{}, fmt.Errorf("command %d is not an ACP agent: %w", batch.Command, conversations.ErrInvalid)
		}
		closed, err := p.server.executions.Log(executionID).IsClosedTx(ctx, tx)
		if err != nil {
			return conversations.Conversation{}, err
		}
		if closed {
			return conversations.Conversation{}, conversations.ErrClosed
		}
		job := jobIdentity(attempt)
		origin := jobConversation(job, attempt.Spec.Element)
		origin.Author = access.WorkflowPrincipal(job.Workflow, job.Name)
		if onTrial(job) {
			run, err := p.server.workflows.GetRunTx(ctx, tx, job.Run)
			if err != nil {
				return conversations.Conversation{}, err
			}
			if run.Spec.Trial != nil && run.Spec.Trial.OwnRoles {
				origin.Author = access.TrialPrincipal(job.Run, job.Name)
			}
		}
		return origin, nil
	}
	return p.Append(ctx, origin, batch, p.server.operational().MaxConversationBytes())
}

func jobConversation(job access.Job, element workflow.Element) conversations.Conversation {
	return conversations.Conversation{ElementType: element.Type, ElementID: element.ID,
		RunID: job.Run, Workflow: job.Workflow, Step: job.Step, Job: job.Name, JobRunID: job.Execution}
}

func (p *conversationsPort) Place(ctx context.Context, caller access.Caller, upload conversations.Conversation) (conversations.Conversation, error) {
	byElement := upload.ElementType != "" || upload.ElementID != ""
	if upload.RunID == "" && !byElement && caller.Proof == access.ByJobToken {
		upload.RunID = caller.Job.Run
	}
	// A trial owns its private element. Resolve both ways of naming it to
	// the run so deletion and admission use the same transaction guard.
	trialElement := upload.RunID == "" && upload.ElementType == workflow.TrialElementType && upload.ElementID != ""
	if trialElement {
		upload.RunID = upload.ElementID
		byElement = false
	}
	switch {
	case upload.RunID != "" && byElement:
		return upload, fmt.Errorf("a run already gives the element: %w", conversations.ErrInvalid)
	case upload.RunID != "":
		run, err := p.server.engine.GetRun(ctx, upload.RunID)
		if err != nil {
			return upload, err
		}
		if trialElement && run.Spec.Trial == nil {
			return upload, conversations.ErrNotFound
		}
		placed := conversations.Conversation{ElementType: run.Spec.Element.Type, ElementID: run.Spec.Element.ID, RunID: run.ID, Workflow: run.Spec.WorkflowID}
		if caller.Proof == access.ByJobToken && caller.Job.Run == run.ID {
			placed = jobConversation(caller.Job, run.Spec.Element)
		}
		placed.Title, placed.Agent = upload.Title, upload.Agent
		upload = placed
	case upload.ElementType == "" || upload.ElementID == "":
		return upload, fmt.Errorf("give a run, or both an element type and an element ID: %w", conversations.ErrInvalid)
	default:
		if _, err := p.server.elementRecords.Get(ctx, upload.ElementType, upload.ElementID); err != nil {
			return upload, err
		}
	}
	upload.Author = caller.Principal()
	return upload, nil
}

func (p *conversationsPort) Upload(ctx context.Context, caller access.Caller, placed conversations.Conversation, messages []conversations.Message) (conversations.Conversation, error) {
	_, running := p.server.standardCall(caller, nil)
	// Check the run in the upload transaction so a deleted trial cannot receive new conversations.
	exists := func(ctx context.Context, tx *sql.Tx) error {
		if placed.RunID == "" {
			return nil
		}
		_, err := p.server.workflows.GetRunTx(ctx, tx, placed.RunID)
		return err
	}
	return p.Add(ctx, allGuards(running, exists), placed, messages, p.server.operational().MaxConversationBytes())
}

// archiveConversations moves messages from closed conversations out of the database.
func (s *server) archiveConversations(ctx context.Context) {
	if err := s.conversations.Archive(ctx); err != nil && !errors.Is(err, context.Canceled) {
		s.log.Error("archiving conversations failed", "reason", err)
	}
}
