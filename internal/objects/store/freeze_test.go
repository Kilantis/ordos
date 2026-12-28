//go:build integration

package store_test

import (
	"errors"
	"io"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

type pausedUpload struct {
	io.Reader
	ready  chan struct{}
	resume chan struct{}
	paused bool
}

func (r *pausedUpload) Read(data []byte) (int, error) {
	if !r.paused {
		r.paused = true
		close(r.ready)
		<-r.resume
	}
	return r.Reader.Read(data)
}

func TestFreezeRejectsPublicationOfAnInflightUpload(t *testing.T) {
	s, database := setup(t)
	body := &pausedUpload{Reader: strings.NewReader("late"), ready: make(chan struct{}), resume: make(chan struct{})}
	result := make(chan error, 1)
	go func() {
		_, err := s.Put(t.Context(), objects.Address{Namespace: "output/attempt", Key: "proof"}, objects.Object{Kind: objects.File, Mode: 0o644}, body, 4, store.PutOptions{Condition: objects.Condition{Create: true}})
		result <- err
	}()
	<-body.ready
	err := freeze(t, database, s, "output/attempt")
	close(body.resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("late publication=%v", err)
	}
	if err := freeze(t, database, s, "output/attempt"); err != nil {
		t.Fatalf("repeated freeze=%v", err)
	}
	if err := snapshot(t, database, s, "output/attempt", "input/settled"); err != nil {
		t.Fatal(err)
	}
	page, err := s.List(t.Context(), "input/settled", objects.ListOptions{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("late upload leaked into snapshot: %+v %v", page, err)
	}
}
