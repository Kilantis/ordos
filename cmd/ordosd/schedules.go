package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/schedule"
	"code.kilantis.com/ordos/internal/workflow"
)

const scheduleBeat = 5 * time.Second

// scheduleClock tracks which minutes this server has observed. The startup
// boundary skips missed occurrences even when restart is within their minute.
type scheduleClock struct {
	startedAt time.Time
	evaluated time.Time
}

func (s *server) runSchedules(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	clock := scheduleClock{startedAt: time.Now()}
	go func() {
		defer close(done)
		ticker := time.NewTicker(scheduleBeat)
		defer ticker.Stop()
		for {
			if err := s.scheduleTick(ctx, &clock, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Error("processing workflow schedules failed", "reason", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

func (s *server) scheduleTick(ctx context.Context, clock *scheduleClock, now time.Time) error {
	// Consider only the current minute. A stalled scheduler skips any
	// unrecorded occurrence whose one-minute eligibility window has elapsed.
	minute := now.UTC().Truncate(time.Minute)
	var recordErr error
	if minute.After(clock.startedAt) && minute.After(clock.evaluated) {
		recordErr = s.recordScheduledMinute(ctx, minute)
		if recordErr == nil {
			clock.evaluated = minute
		}
	}
	// Previously recorded deliveries resume independently of the clock boundary.
	return errors.Join(recordErr, s.deliverSchedules(ctx, now))
}

func (s *server) recordScheduledMinute(ctx context.Context, minute time.Time) error {
	endpoints, subscribers, err := s.definitionsStore.ScheduleDefinitionsAt(ctx, minute)
	if err != nil {
		return err
	}
	var occurrences []schedule.Occurrence
	for _, endpoint := range endpoints {
		for _, name := range slices.Sorted(maps.Keys(endpoint.Definition.Triggers)) {
			trigger := endpoint.Definition.Triggers[name]
			location, err := schedule.LoadLocation(trigger.Timezone)
			if err != nil {
				return fmt.Errorf("loading time zone for schedule %s/%s: %w", endpoint.ID, name, err)
			}
			times, err := schedule.Parse(trigger.Cron, location)
			if err != nil {
				return fmt.Errorf("reading cron for schedule %s/%s: %w", endpoint.ID, name, err)
			}
			if !times.Next(minute.Add(-time.Nanosecond)).Equal(minute) {
				continue
			}
			typ, id, _ := strings.Cut(trigger.Element, "/")
			key := schedule.Trigger{Endpoint: endpoint.ID, Name: name}
			occurrences = append(occurrences, schedule.Occurrence{
				Trigger: key, At: minute, Timezone: trigger.Timezone,
				Element: workflow.Element{Type: typ, ID: id}, Subscribers: subscribers[key],
			})
		}
	}
	return s.definitionsStore.RecordScheduleOccurrences(ctx, occurrences)
}

func (s *server) deliverSchedules(ctx context.Context, now time.Time) error {
	deliveries, err := s.definitionsStore.DueScheduleDeliveries(ctx, now, 100)
	if err != nil {
		return err
	}
	var faults []error
	for _, delivery := range deliveries {
		run, admissionErr := s.admitScheduledRun(ctx, delivery)
		switch {
		case admissionErr == nil:
			err = s.definitionsStore.FinishScheduleDelivery(ctx, delivery, run.ID, "")
		case transientRunFailure(admissionErr):
			s.log.Warn("retrying a scheduled run", "occurrence", delivery.OccurrenceID, "workflow", delivery.Workflow, "reason", admissionErr)
			err = s.definitionsStore.RetryScheduleDelivery(ctx, delivery, now.Add(retryDelay(delivery.Attempts)))
		default:
			s.log.Warn("scheduled run refused", "occurrence", delivery.OccurrenceID, "workflow", delivery.Workflow, "reason", admissionErr)
			err = s.definitionsStore.FinishScheduleDelivery(ctx, delivery, "", admissionErr.Error())
		}
		if err != nil {
			faults = append(faults, fmt.Errorf("recording delivery of occurrence %d to %s: %w", delivery.OccurrenceID, delivery.Workflow, err))
		}
	}
	return errors.Join(faults...)
}

func (s *server) admitScheduledRun(ctx context.Context, delivery schedule.Delivery) (workflow.Run, error) {
	content, err := json.Marshal(struct {
		ScheduledAt time.Time `json:"scheduledAt"`
		Timezone    string    `json:"timezone"`
	}{ScheduledAt: delivery.At, Timezone: delivery.Timezone})
	if err != nil {
		return workflow.Run{}, err
	}
	key := fmt.Sprintf("schedule:%q:%q:%d:%q", delivery.Endpoint, delivery.Name, delivery.At.Unix(), delivery.Workflow)
	fingerprint := fmt.Sprintf("%s:%q:%q:%q", key, delivery.Element.String(), delivery.Step, delivery.Timezone)
	// The unnamed event stays separate from event aggregation, including
	// when another occurrence already has a queued run on the same element.
	run, err := s.engine.CreateRun(ctx, workflow.RunRequest{
		WorkflowID: delivery.Workflow, StartStep: delivery.Step, Element: delivery.Element,
		Admission: &workflow.Admission{Key: key, Fingerprint: fingerprint},
		Events: []workflow.Event{{
			At: delivery.At, Content: string(content),
			Source: workflow.EventSource{
				Kind: "schedule", ID: strconv.FormatInt(delivery.OccurrenceID, 10), Endpoint: delivery.Endpoint, Trigger: delivery.Name,
			},
		}},
	})
	if err == nil {
		s.wake()
	}
	return run, err
}
