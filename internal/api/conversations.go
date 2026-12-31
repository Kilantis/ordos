package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/conversations/store"
	"code.kilantis.com/ordos/internal/elements"
	"github.com/danielgtaylor/huma/v2"
)

// Conversations reads and adds the conversations of agents.
type Conversations interface {
	// Receive adds what a worker sends to the conversation of a job.
	Receive(ctx context.Context, executionID string, batch conversations.Batch) error
	// Place completes what a caller uploads with its element, its run and its
	// author, without storing it.
	Place(ctx context.Context, caller access.Caller, upload conversations.Conversation) (conversations.Conversation, error)
	// Upload stores a placed conversation.
	Upload(ctx context.Context, caller access.Caller, placed conversations.Conversation, messages []conversations.Message) (conversations.Conversation, error)
	Get(ctx context.Context, id string) (conversations.Conversation, error)
	List(ctx context.Context, filter store.Filter) (items []conversations.Conversation, next int64, err error)
	Messages(ctx context.Context, id string, after int64, limit int) (store.Page, error)
}

// maxUploadBytes bounds the JSON of an upload. The settings bound its texts.
const maxUploadBytes = 100 << 20

type conversationListInput struct {
	ElementType   string               `query:"elementType" maxLength:"20"`
	ElementID     string               `query:"elementId" maxLength:"200"`
	Run           string               `query:"run" maxLength:"200"`
	JobRun        string               `query:"jobRun" maxLength:"200"`
	Source        conversations.Source `query:"source" enum:"acp,upload"`
	Text          string               `query:"q" maxLength:"512" doc:"Text in the title, agent, step or job. ASCII letters match either case."`
	CreatedAfter  time.Time            `query:"createdAfter" doc:"Inclusive RFC3339 timestamp."`
	CreatedBefore time.Time            `query:"createdBefore" doc:"Exclusive RFC3339 timestamp."`
	PageSize      int                  `query:"pageSize" default:"50" minimum:"1" maximum:"200"`
	PageToken     string               `query:"pageToken" doc:"The nextPageToken of the previous page of the same list."`
}

// NewConversation is an uploaded conversation.
type NewConversation struct {
	Title       string                  `json:"title" minLength:"1" maxLength:"200"`
	Agent       string                  `json:"agent,omitempty" maxLength:"200" doc:"Name and version of the agent."`
	RunID       string                  `json:"runId,omitempty" doc:"Run it belongs to, which gives its element. A calling job that names neither a run nor an element adds to its own run."`
	ElementType string                  `json:"elementType,omitempty" doc:"With elementId, the element it is about when it belongs to no run."`
	ElementID   string                  `json:"elementId,omitempty"`
	Messages    []conversations.Message `json:"messages" minItems:"1" nullable:"false"`
}

type conversationInput struct {
	ID string `path:"conversation"`
}

type conversationMessagesInput struct {
	ID    string `path:"conversation"`
	After int64  `query:"after" minimum:"0" doc:"Number returned as next by the previous page. Omit it to start with the first message."`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}

// messagePage is a page of messages.
type messagePage struct {
	Items  []conversations.Numbered `json:"items"`
	Next   int64                    `json:"next" doc:"Number of the last message returned, to use as after for the next page."`
	Closed bool                     `json:"closed" doc:"Whether the conversation accepts no more messages. An empty page is then the end."`
}

func (s *Server) mountConversations(group huma.API) {
	if s.opts.Conversations == nil {
		return
	}
	mountReaching(group, access.ConversationsList, func(in *conversationListInput) (access.Condition, error) {
		return access.Condition{ElementType: in.ElementType}, nil
	}, huma.Operation{
		OperationID: "list-conversations", Summary: "List conversations",
		Description: "Return the conversations of agents, the latest first. Those of trials are left out unless the request names a run, a job run or an element type.",
		Method:      http.MethodGet, Path: "/conversations", Errors: refusals,
	}, s.listConversations)
	mountHolding(group, access.ConversationsCreate, huma.Operation{
		OperationID: "upload-conversation", Summary: "Upload a conversation",
		Description: "Store a whole conversation and attach it to a run or an element. It cannot be changed afterwards.",
		Method:      http.MethodPost, Path: "/conversations", DefaultStatus: http.StatusCreated, MaxBodyBytes: maxUploadBytes, Errors: append([]int{http.StatusRequestEntityTooLarge}, refusals...),
	}, s.uploadConversation)
	mountHolding(group, access.ConversationsGet, huma.Operation{
		OperationID: "read-conversation", Summary: "Read what a conversation is about",
		Method: http.MethodGet, Path: "/conversations/{conversation}", Errors: refusals,
	}, func(ctx context.Context, in *conversationInput) (*bodyOutput[conversations.Conversation], error) {
		found, err := s.conversation(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		return body(found), nil
	})
	mountHolding(group, access.ConversationsGet, huma.Operation{
		OperationID: "read-conversation-messages", Summary: "Read the messages of a conversation",
		Description: "Return messages in order, fewer than limit when they are large. To follow an open conversation, ask again with the next of the last page until closed is true and a page is empty.",
		Method:      http.MethodGet, Path: "/conversations/{conversation}/messages", Errors: refusals,
	}, func(ctx context.Context, in *conversationMessagesInput) (*bodyOutput[messagePage], error) {
		if _, err := s.conversation(ctx, in.ID); err != nil {
			return nil, err
		}
		page, err := s.opts.Conversations.Messages(ctx, in.ID, in.After, in.Limit)
		if err != nil {
			return nil, s.conversationError(ctx, err)
		}
		return body(messagePage{Items: page.Messages, Next: page.Next, Closed: page.Closed}), nil
	})
}

func (s *Server) mountWorkerConversations(group huma.API) {
	if s.opts.Conversations == nil {
		return
	}
	huma.Register(group, huma.Operation{
		OperationID: "send-conversation", Summary: "Submit messages of an agent's conversation",
		Description: "Add messages to the conversation of a command. Messages the server already has are ignored, so a retry can send them again.",
		Method:      http.MethodPost, Path: "/{jobRun}/conversations", MaxBodyBytes: conversations.MaxRequestBytes, Metadata: auditedAs(unaudited), Errors: refusals,
	}, func(ctx context.Context, in *struct {
		JobRunInput
		Body conversations.Batch
	}) (*emptyResponse, error) {
		if err := s.opts.Conversations.Receive(ctx, in.JobRunID, in.Body); err != nil {
			return nil, s.conversationError(ctx, err)
		}
		return &emptyResponse{}, nil
	})
}

func (s *Server) conversationError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, conversations.ErrNotFound), errors.Is(err, elements.ErrNotFound):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, conversations.ErrInvalid):
		return Refuse(InvalidArgument, err.Error())
	case errors.Is(err, conversations.ErrClosed):
		return Refuse(Conflict, err.Error())
	case errors.Is(err, conversations.ErrTooLarge):
		return failureOf(http.StatusRequestEntityTooLarge, err.Error())
	}
	return translateError(ctx, s.opts.Log, "use conversations", err)
}

// conversation reads a conversation the caller's roles cover.
func (s *Server) conversation(ctx context.Context, id string) (conversations.Conversation, error) {
	found, err := s.opts.Conversations.Get(ctx, id)
	if err != nil {
		return found, s.conversationError(ctx, err)
	}
	return found, allow(ctx, access.ConversationsGet, access.Condition{ElementType: found.ElementType})
}

func (s *Server) listConversations(ctx context.Context, in *conversationListInput) (*bodyOutput[pageOf[conversations.Conversation]], error) {
	// The page size may change between pages.
	query := *in
	query.PageToken, query.PageSize = "", 0
	binding := queryDigest(query)
	position, err := decodeCursor(in.PageToken, binding)
	if err != nil {
		return nil, err
	}
	filter := store.Filter{ElementType: in.ElementType, ElementID: in.ElementID, RunID: in.Run, JobRunID: in.JobRun, Source: in.Source, Text: in.Text, CreatedAfter: in.CreatedAfter, CreatedBefore: in.CreatedBefore, Limit: in.PageSize}
	if position != "" {
		if filter.Before, err = strconv.ParseInt(position, 10, 64); err != nil || filter.Before < 1 {
			return nil, Refuse(InvalidArgument, "pageToken is not a page of this list")
		}
	}
	items, next, err := s.opts.Conversations.List(ctx, filter)
	if err != nil {
		return nil, s.conversationError(ctx, err)
	}
	result := pageOf[conversations.Conversation]{Items: items}
	if next > 0 {
		result.NextPageToken = encodeCursor(binding, strconv.FormatInt(next, 10))
	}
	return body(result), nil
}

func (s *Server) uploadConversation(ctx context.Context, in *struct{ Body NewConversation }) (*bodyOutput[conversations.Conversation], error) {
	caller, _ := CallerOf(ctx)
	placed, err := s.opts.Conversations.Place(ctx, caller, conversations.Conversation{Title: in.Body.Title, Agent: in.Body.Agent, RunID: in.Body.RunID, ElementType: in.Body.ElementType, ElementID: in.Body.ElementID})
	if err != nil {
		return nil, s.conversationError(ctx, err)
	}
	if err := allow(ctx, access.ConversationsCreate, access.Condition{ElementType: placed.ElementType}); err != nil {
		return nil, err
	}
	stored, err := s.opts.Conversations.Upload(ctx, caller, placed, in.Body.Messages)
	if err != nil {
		return nil, s.conversationError(ctx, err)
	}
	audit.Changed(ctx, "/conversations/"+stored.ID)
	return body(stored), nil
}
