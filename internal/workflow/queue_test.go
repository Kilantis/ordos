package workflow_test

import (
	"math"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestQueuePolicy_ExtremePrioritiesPreserveDirection(t *testing.T) {
	created := time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)
	for _, interval := range []time.Duration{time.Minute, 1 << 62} {
		policy := workflow.QueuePolicy{PriorityInterval: interval}
		priorities := []int{math.MinInt, -3, -1, 0, 1, 3, math.MaxInt}
		previous := policy.Position(created, priorities[0])
		for _, priority := range priorities[1:] {
			position := policy.Position(created, priority)
			if position.After(previous) {
				t.Fatalf("priority %d reversed order at interval %s", priority, interval)
			}
			previous = position
		}
		if !policy.Position(created, 3).Before(created) || !policy.Position(created, -3).After(created) {
			t.Fatal("priority advantage reversed")
		}
	}
}

func TestQueuePolicy_PriorityBalancesWaitingTime(t *testing.T) {
	created := time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)
	policy := workflow.QueuePolicy{PriorityInterval: time.Minute}
	old := policy.Position(created, 0)
	urgent := policy.Position(created.Add(10*time.Minute), 5)
	if !old.Before(urgent) {
		t.Fatal("ten minutes of waiting must outweigh five priority points")
	}
	if want := created.Add(5 * time.Minute); !urgent.Equal(want) {
		t.Fatalf("priority position = %v, want %v", urgent, want)
	}
	if got := (workflow.QueuePolicy{}).Position(created, 5); !got.Equal(created) {
		t.Fatalf("zero interval changed creation order: %v", got)
	}
}
