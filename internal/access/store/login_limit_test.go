package store

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestLoginLimitBurstAndRefill(t *testing.T) {
	var limit loginLimit
	now := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
	admit := func(at time.Time) {
		t.Helper()
		if err := limit.acquire(at); err != nil {
			t.Fatal(err)
		}
		limit.release()
	}
	refuse := func(at time.Time) {
		t.Helper()
		if err := limit.acquire(at); !errors.Is(err, access.ErrLoginBusy) {
			t.Fatalf("admission error = %v", err)
		}
	}
	for range 5 {
		admit(now)
	}
	refuse(now)
	refuse(now.Add(500 * time.Millisecond))
	admit(now.Add(time.Second))
	refuse(now.Add(time.Second))
	// Idle time restores only the burst, not an unbounded backlog.
	now = now.Add(time.Hour)
	for range 5 {
		admit(now)
	}
	refuse(now)
	refuse(now.Add(-time.Hour))
	admit(now.Add(time.Second))
}

func TestLoginLimitConcurrentVerification(t *testing.T) {
	var limit loginLimit
	now := time.Now()
	entered := make(chan error, 2)
	finish := make(chan struct{})
	done := make(chan struct{}, 2)
	for range 2 {
		go func() {
			err := limit.acquire(now)
			entered <- err
			<-finish
			if err == nil {
				limit.release()
			}
			done <- struct{}{}
		}()
	}
	defer close(finish)
	for range 2 {
		if err := <-entered; err != nil {
			t.Fatal(err)
		}
	}
	if err := limit.acquire(now); !errors.Is(err, access.ErrLoginBusy) {
		t.Fatalf("third verification = %v", err)
	}
	finish <- struct{}{}
	<-done
	if err := limit.acquire(now); err != nil {
		t.Fatal(err)
	}
	limit.release()
	finish <- struct{}{}
	<-done
	// The refused concurrent attempt did not consume a burst slot.
	for range 2 {
		if err := limit.acquire(now); err != nil {
			t.Fatal(err)
		}
		limit.release()
	}
	if err := limit.acquire(now); !errors.Is(err, access.ErrLoginBusy) {
		t.Fatalf("burst exhausted = %v", err)
	}
}
