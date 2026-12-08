package workflow

import (
	"math"
	"time"
)

// QueuePolicy balances a run's priority against its waiting time.
type QueuePolicy struct {
	// PriorityInterval is the queue-time advantage per priority point.
	// Zero ignores priority and orders runs by creation time.
	PriorityInterval time.Duration
}

// Position returns the ordering key to persist when a run joins the queue.
// Lower keys run first. All waiting runs gain priority at the same rate, so
// their relative order does not require recalculation as time passes.
// Stores may recalculate queued keys when an operator changes the policy.
func (p QueuePolicy) Position(createdAt time.Time, priority int) time.Time {
	if p.PriorityInterval <= 0 || priority == 0 {
		return createdAt
	}
	// Saturate the advantage instead of allowing integer overflow to reverse it.
	interval := int64(p.PriorityInterval)
	points := int64(priority)
	if points > math.MaxInt64/interval {
		return createdAt.Add(-time.Duration(math.MaxInt64))
	}
	if points < -math.MaxInt64/interval {
		return createdAt.Add(time.Duration(math.MaxInt64))
	}
	return createdAt.Add(-time.Duration(points * interval))
}
