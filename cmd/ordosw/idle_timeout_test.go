package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestIdleTimeout_ProgressRenewsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		body := newIdleTimeoutBody(io.NopCloser(strings.NewReader("xxxxxxxxxx")), 50*time.Millisecond, cancel)
		defer body.Close()
		var one [1]byte
		for range 10 {
			time.Sleep(30 * time.Millisecond)
			if err := ctx.Err(); err != nil {
				t.Fatalf("transfer canceled while making progress: %v", err)
			}
			if _, err := io.ReadFull(body, one[:]); err != nil {
				t.Fatal(err)
			}
		}
		// The total transfer exceeded the idle limit. Only silence since the
		// last read should now cancel it; virtual time avoids scheduler jitter.
		time.Sleep(49 * time.Millisecond)
		if err := ctx.Err(); err != nil {
			t.Fatalf("last read did not renew the full deadline: %v", err)
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("idle transfer context = %v, want cancellation", ctx.Err())
		}
	})
}
