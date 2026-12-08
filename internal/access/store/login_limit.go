package store

import (
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// Login admission bounds password verification across all accounts in this store.
// One second of credit admits one attempt, with a burst of five and two in flight.
type loginLimit struct {
	mu          sync.Mutex
	initialized bool
	updated     time.Time
	credit      time.Duration
	inFlight    int
}

func (l *loginLimit) acquire(now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	const burst = 5 * time.Second
	if !l.initialized {
		l.initialized = true
		l.updated = now
		l.credit = burst
	} else if elapsed := now.Sub(l.updated); elapsed > 0 {
		l.credit += min(elapsed, burst)
		l.credit = min(l.credit, burst)
		l.updated = now
	}
	if l.inFlight >= 2 || l.credit < time.Second {
		return access.ErrLoginBusy
	}
	l.credit -= time.Second
	l.inFlight++
	return nil
}

func (l *loginLimit) release() {
	l.mu.Lock()
	l.inFlight--
	l.mu.Unlock()
}
