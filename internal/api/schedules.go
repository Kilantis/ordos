package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/schedule"
	"github.com/danielgtaylor/huma/v2"
)

type Schedules interface {
	ScheduleStatus(context.Context, schedule.Trigger) (schedule.Status, error)
	SetSchedulePaused(context.Context, schedule.Trigger, bool, func() time.Time) (schedule.Status, error)
	ScheduleHistory(context.Context, schedule.Trigger, *int64, int) (schedule.HistoryPage, error)
}

type ScheduleStatus struct {
	Cron        string               `json:"cron"`
	Timezone    string               `json:"timezone"`
	Element     string               `json:"element"`
	Paused      bool                 `json:"paused"`
	NextAt      *time.Time           `json:"nextAt,omitempty" doc:"Next future occurrence as an absolute timestamp. Omitted while paused or when the cron expression has no upcoming occurrence."`
	Subscribers []ScheduleSubscriber `json:"subscribers"`
}

type ScheduleSubscriber struct {
	Workflow string `json:"workflow"`
	Step     string `json:"step,omitempty"`
}

type ScheduleOccurrence struct {
	ID          string             `json:"id"`
	ScheduledAt time.Time          `json:"scheduledAt"`
	Timezone    string             `json:"timezone"`
	Element     Element            `json:"element"`
	Deliveries  []ScheduleDelivery `json:"deliveries"`
}

type ScheduleDelivery struct {
	ScheduleSubscriber
	Status string `json:"status" enum:"pending,retrying,admitted,refused"`
	Run    string `json:"run,omitempty" doc:"Run ID for an admitted delivery."`
	Reason string `json:"reason,omitempty" doc:"Final refusal reason."`
}

type ScheduleOccurrencePage struct {
	Items []ScheduleOccurrence `json:"items"`
	Next  string               `json:"next,omitempty"`
}

type SchedulePath struct {
	Endpoint string `path:"endpoint" doc:"Published trigger definition ID."`
	Trigger  string `path:"trigger" doc:"Schedule name within the definition."`
}

func (in SchedulePath) key() schedule.Trigger {
	return schedule.Trigger{Endpoint: in.Endpoint, Name: in.Trigger}
}

type scheduleStateInput struct {
	SchedulePath
	Body struct {
		Paused bool `json:"paused" doc:"Set true to pause or false to resume. Previously recorded occurrences finish normal delivery."`
	}
}

type scheduleHistoryInput struct {
	SchedulePath
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Cursor string `query:"cursor" doc:"Continuation cursor for this schedule."`
}

type scheduleOutput struct{ Body ScheduleStatus }
type scheduleHistoryOutput struct{ Body ScheduleOccurrencePage }

func (s *Server) mountSchedules(group huma.API) {
	const path = "/triggers/schedules/{endpoint}/{trigger}"
	mount(group, access.SchedulesGet, huma.Operation{
		OperationID: "read-schedule", Summary: "Read a schedule and its next occurrence",
		Method: http.MethodGet, Path: path, Errors: refusals,
	}, s.readSchedule)
	mount(group, access.SchedulesStateUpdate, huma.Operation{
		OperationID: "set-schedule-state", Summary: "Pause or resume a schedule",
		Method: http.MethodPut, Path: path + "/state", Errors: refusals,
	}, s.setScheduleState)
	mount(group, access.SchedulesHistoryList, huma.Operation{
		OperationID: "list-schedule-occurrences", Summary: "List recorded schedule occurrences and deliveries",
		Method: http.MethodGet, Path: path + "/occurrences", Errors: refusals,
	}, s.listScheduleHistory)
}

func (s *Server) readSchedule(ctx context.Context, in *SchedulePath) (*scheduleOutput, error) {
	status, err := s.opts.Schedules.ScheduleStatus(ctx, in.key())
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the schedule", err)
	}
	return s.showSchedule(ctx, status)
}

func (s *Server) setScheduleState(ctx context.Context, in *scheduleStateInput) (*scheduleOutput, error) {
	status, err := s.opts.Schedules.SetSchedulePaused(ctx, in.key(), in.Body.Paused, s.opts.Now)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "change the schedule state", err)
	}
	return s.showSchedule(ctx, status)
}

func (s *Server) showSchedule(ctx context.Context, status schedule.Status) (*scheduleOutput, error) {
	shown := ScheduleStatus{Cron: status.Cron, Timezone: status.Timezone, Element: status.Element, Paused: status.Paused,
		Subscribers: make([]ScheduleSubscriber, 0, len(status.Subscribers))}
	for _, subscriber := range status.Subscribers {
		shown.Subscribers = append(shown.Subscribers, ScheduleSubscriber{Workflow: subscriber.Workflow, Step: subscriber.Step})
	}
	if !status.Paused {
		location, err := schedule.LoadLocation(status.Timezone)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read the schedule time zone", err)
		}
		times, err := schedule.Parse(status.Cron, location)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "calculate the next occurrence", err)
		}
		if next := times.Next(s.opts.Now().UTC()); !next.IsZero() {
			shown.NextAt = &next
		}
	}
	return &scheduleOutput{Body: shown}, nil
}

func (s *Server) listScheduleHistory(ctx context.Context, in *scheduleHistoryInput) (*scheduleHistoryOutput, error) {
	filter, _ := json.Marshal(in.key())
	queryKey := "schedule.occurrences:" + string(filter)
	position, err := decodeCursor(in.Cursor, queryKey)
	if err != nil {
		return nil, err
	}
	var before *int64
	if position != "" {
		value, err := strconv.ParseInt(position, 10, 64)
		if err != nil {
			return nil, Refuse(InvalidArgument, "invalid schedule history cursor")
		}
		before = &value
	}
	page, err := s.opts.Schedules.ScheduleHistory(ctx, in.key(), before, in.Limit)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the schedule history", err)
	}
	shown := ScheduleOccurrencePage{Items: make([]ScheduleOccurrence, 0, len(page.Items))}
	for _, occurrence := range page.Items {
		item := ScheduleOccurrence{
			ID: strconv.FormatInt(occurrence.ID, 10), ScheduledAt: occurrence.At, Timezone: occurrence.Timezone,
			Element: Element{Type: occurrence.Element.Type, ID: occurrence.Element.ID}, Deliveries: make([]ScheduleDelivery, 0, len(occurrence.Outcomes)),
		}
		for _, outcome := range occurrence.Outcomes {
			delivery := ScheduleDelivery{
				ScheduleSubscriber: ScheduleSubscriber{Workflow: outcome.Workflow, Step: outcome.Step},
				Status:             "pending", Run: outcome.RunID, Reason: outcome.Refusal,
			}
			switch {
			case outcome.RunID != "":
				delivery.Status = "admitted"
			case outcome.Refusal != "":
				delivery.Status = "refused"
			case outcome.Attempts > 0:
				delivery.Status = "retrying"
			}
			item.Deliveries = append(item.Deliveries, delivery)
		}
		shown.Items = append(shown.Items, item)
	}
	if page.Next != nil {
		shown.Next = encodeCursor(queryKey, strconv.FormatInt(*page.Next, 10))
	}
	return &scheduleHistoryOutput{Body: shown}, nil
}
