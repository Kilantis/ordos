//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/conversations/store"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

const large = 1 << 20

type fixture struct {
	*testing.T
	*store.Store
	db *db.Database
}

func setup(t *testing.T) *fixture {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, objectstore.Schema, store.Schema} {
		name, files, err := schema()
		if err == nil {
			err = database.Migrate(t.Context(), name, files)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	bytes, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bytes.Close() })
	return &fixture{T: t, db: database, Store: store.New(database, objectstore.New(database, bytes.Files(), activity.New(database)))}
}

func origin(c conversations.Conversation) func(context.Context, *sql.Tx) (conversations.Conversation, error) {
	return func(context.Context, *sql.Tx) (conversations.Conversation, error) { return c, nil }
}

func allowed(context.Context, *sql.Tx) error { return nil }

// of is the conversation of a job of the run.
func of(run, job string) conversations.Conversation {
	return conversations.Conversation{Author: "wf:build:code", ElementType: "ticket", ElementID: run, RunID: run, Workflow: "build", Step: "work", Job: "code", JobRunID: job}
}

func says(texts ...string) []conversations.Message {
	messages := make([]conversations.Message, len(texts))
	for at, text := range texts {
		messages[at] = conversations.Message{Role: conversations.Agent, Text: text}
	}
	return messages
}

func (f *fixture) append(batch conversations.Batch, maxBytes int64) error {
	return f.Append(f.Context(), origin(of("one", "job")), batch, maxBytes)
}

func (f *fixture) only(filter store.Filter) conversations.Conversation {
	f.Helper()
	filter.Limit = 10
	items, _, err := f.List(f.Context(), filter)
	if err != nil || len(items) != 1 {
		f.Fatalf("conversations=%+v error=%v", items, err)
	}
	return items[0]
}

// texts reads a whole conversation, two messages at a time.
func (f *fixture) texts(id string) []string {
	f.Helper()
	texts := []string{}
	for after := int64(0); ; {
		page, err := f.Messages(f.Context(), id, after, 2)
		if err != nil {
			f.Fatal(err)
		}
		if len(page.Messages) == 0 {
			return texts
		}
		for at, message := range page.Messages {
			if message.Number != after+int64(at)+1 {
				f.Fatalf("message %d follows %d", message.Number, after+int64(at))
			}
			texts = append(texts, message.Text)
		}
		after = page.Next
	}
}

func TestAppend_KeepsEachMessageOnceAndInOrder(t *testing.T) {
	f := setup(t)
	batches := []conversations.Batch{
		{Agent: "coder 1.0", First: 1, Messages: says("a", "b")},
		{First: 1, Messages: says("a", "b")},
		{Title: "Fix the build", First: 2, Messages: says("b", "c")},
	}
	for _, batch := range batches {
		if err := f.append(batch, large); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.append(conversations.Batch{First: 5, Messages: says("e")}, large); !errors.Is(err, conversations.ErrInvalid) {
		t.Fatalf("a gap answers %v", err)
	}
	if found := f.only(store.Filter{}); found.Closed || found.Messages != 3 || found.Agent != "coder 1.0" || found.Title != "Fix the build" || *found.Command != 0 || found.Source != conversations.ACP {
		t.Fatalf("open conversation=%+v", found)
	}
	last := conversations.Batch{First: 4, Messages: says("d"), StopReason: "end_turn"}
	for range 2 {
		if err := f.append(last, large); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.append(conversations.Batch{First: 5, Messages: says("e")}, large); !errors.Is(err, conversations.ErrClosed) {
		t.Fatalf("a message after the end answers %v", err)
	}
	found := f.only(store.Filter{})
	if !found.Closed || found.StopReason != "end_turn" || found.Bytes != 4 {
		t.Fatalf("ended conversation=%+v", found)
	}
	if texts := f.texts(found.ID); !slices.Equal(texts, []string{"a", "b", "c", "d"}) {
		t.Fatalf("messages=%q", texts)
	}
}

func TestAppend_LeavesOutWhatExceedsTheSize(t *testing.T) {
	f := setup(t)
	for _, batch := range []conversations.Batch{
		{First: 1, Messages: says("1234", "56789", "0")},
		{First: 3, Messages: says("0", "1"), StopReason: "end_turn"},
	} {
		if err := f.append(batch, 8); err != nil {
			t.Fatal(err)
		}
	}
	found := f.only(store.Filter{})
	if !found.Truncated || !found.Closed || found.Messages != 1 || found.Bytes != 4 {
		t.Fatalf("conversation=%+v", found)
	}
}

func TestAppend_ChecksTheGuardAndTheMessages(t *testing.T) {
	f := setup(t)
	refused := errors.New("refused")
	err := f.Append(t.Context(), func(context.Context, *sql.Tx) (conversations.Conversation, error) {
		return conversations.Conversation{}, refused
	}, conversations.Batch{First: 1, Messages: says("a")}, large)
	if !errors.Is(err, refused) {
		t.Fatalf("a refused batch answers %v", err)
	}
	for name, message := range map[string]conversations.Message{
		"no text":        {Role: conversations.Agent},
		"unknown role":   {Role: "system", Text: "a"},
		"tool with text": {Role: conversations.Tool, Text: "a", Tool: &conversations.ToolCall{Title: "Read"}},
		"tool untitled":  {Role: conversations.Tool, Tool: &conversations.ToolCall{}},
		"text too large": {Role: conversations.Agent, Text: strings.Repeat("a", conversations.MaxTextBytes+1)},
	} {
		if err := f.append(conversations.Batch{First: 1, Messages: []conversations.Message{message}}, large); !errors.Is(err, conversations.ErrInvalid) {
			t.Errorf("%s answers %v", name, err)
		}
	}
	if items, _, err := f.List(t.Context(), store.Filter{Limit: 10}); err != nil || len(items) != 0 {
		t.Fatalf("conversations=%+v error=%v", items, err)
	}
}

func TestArchive_KeepsConversationsReadable(t *testing.T) {
	f := setup(t)
	for command, texts := range [][]string{{"a", "b\nc", "é"}, {"open"}, {}} {
		if err := f.append(conversations.Batch{Command: command, First: 1, Messages: says(texts...)}, large); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.append(conversations.Batch{First: 4, StopReason: "end_turn"}, large); err != nil {
		t.Fatal(err)
	}
	items, _, err := f.List(t.Context(), store.Filter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	archive := func(rows int) {
		t.Helper()
		for range 2 {
			if err := f.Archive(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		var left int
		if err := f.db.Read(t.Context(), func(tx *sql.Tx) error {
			return tx.QueryRow("SELECT count(*) FROM ordos_conversation_messages").Scan(&left)
		}); err != nil || left != rows {
			t.Fatalf("messages in the database=%d error=%v", left, err)
		}
		// Newest first.
		for at, want := range [][]string{{}, {"open"}, {"a", "b\nc", "é"}} {
			if texts := f.texts(items[at].ID); !slices.Equal(texts, want) {
				t.Fatalf("messages=%q, want %q", texts, want)
			}
		}
	}
	archive(1)
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error { return f.CloseTx(t.Context(), tx, "job") }); err != nil {
		t.Fatal(err)
	}
	archive(0)
	if found, err := f.Get(t.Context(), items[1].ID); err != nil || !found.Closed || found.StopReason != "" {
		t.Fatalf("conversation closed with its job=%+v error=%v", found, err)
	}
}

func TestMessages_EndsAPageOfLargeMessages(t *testing.T) {
	f := setup(t)
	texts := slices.Repeat([]string{strings.Repeat("a", conversations.MaxTextBytes)}, 40)
	upload, err := f.Add(t.Context(), allowed, conversations.Conversation{Title: "Large", ElementType: "ticket", ElementID: "one"}, says(texts...), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.Messages(t.Context(), upload.ID, 0, 200)
	if err != nil || len(page.Messages) != 32 || page.Next != 32 {
		t.Fatalf("messages=%d next=%d error=%v", len(page.Messages), page.Next, err)
	}
	if page, err = f.Messages(t.Context(), upload.ID, page.Next, 200); err != nil || len(page.Messages) != 8 || !page.Closed {
		t.Fatalf("messages=%d closed=%t error=%v", len(page.Messages), page.Closed, err)
	}
}

func TestAdd_StoresAWholeConversation(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	messages := []conversations.Message{
		{Role: conversations.User, Text: "Fix it.", At: at},
		{Role: conversations.Tool, Tool: &conversations.ToolCall{Title: "Read main.go", Kind: "read", Status: "completed", Output: "package main"}},
	}
	upload := conversations.Conversation{Title: "By hand", Agent: "coder", Author: "alice", ElementType: "ticket", ElementID: "one"}
	if _, err := f.Add(t.Context(), allowed, conversations.Conversation{Title: "   "}, messages, large); !errors.Is(err, conversations.ErrInvalid) {
		t.Fatalf("blank title: %v", err)
	}
	stored, err := f.Add(t.Context(), allowed, upload, messages, large)
	if err != nil {
		t.Fatal(err)
	}
	found, err := f.Get(t.Context(), stored.ID)
	if err != nil || found != stored || !found.Closed || found.Source != conversations.Upload || found.Command != nil {
		t.Fatalf("stored=%+v found=%+v error=%v", stored, found, err)
	}
	page, err := f.Messages(t.Context(), stored.ID, 0, 10)
	if err != nil || len(page.Messages) != 2 || !page.Messages[0].At.Equal(at) || *page.Messages[1].Tool != *messages[1].Tool {
		t.Fatalf("page=%+v error=%v", page, err)
	}
	if _, err := f.Add(t.Context(), allowed, upload, messages, 10); !errors.Is(err, conversations.ErrTooLarge) {
		t.Fatalf("a conversation over the size answers %v", err)
	}
	if _, err := f.Add(t.Context(), allowed, upload, nil, large); !errors.Is(err, conversations.ErrInvalid) {
		t.Fatalf("an empty conversation answers %v", err)
	}
}

func TestList_FiltersAndPages(t *testing.T) {
	f := setup(t)
	for _, run := range []string{"one", "two", "three"} {
		if err := f.Append(t.Context(), origin(of(run, "job-"+run)), conversations.Batch{First: 1, Title: "Title of " + run}, large); err != nil {
			t.Fatal(err)
		}
	}
	trial := of("four", "job-four")
	trial.ElementType = "trial"
	if err := f.Append(t.Context(), origin(trial), conversations.Batch{First: 1}, large); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		filter store.Filter
		want   []string
	}{
		"all but trials": {store.Filter{}, []string{"three", "two", "one"}},
		"text":           {store.Filter{Text: "OF T"}, []string{"three", "two"}},
		"element":        {store.Filter{ElementType: "ticket", ElementID: "two"}, []string{"two"}},
		"job":            {store.Filter{JobRunID: "job-one"}, []string{"one"}},
		"run of a trial": {store.Filter{RunID: "four"}, []string{"four"}},
		"trials":         {store.Filter{ElementType: "trial"}, []string{"four"}},
		"source":         {store.Filter{Source: conversations.Upload}, nil},
		"later":          {store.Filter{CreatedAfter: time.Now().Add(time.Hour)}, nil},
		"until now":      {store.Filter{CreatedBefore: time.Now().Add(time.Hour)}, []string{"three", "two", "one"}},
	} {
		var runs []string
		test.filter.Limit = 2
		for {
			items, next, err := f.List(t.Context(), test.filter)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				runs = append(runs, item.RunID)
			}
			if next == 0 {
				break
			}
			test.filter.Before = next
		}
		if !slices.Equal(runs, test.want) {
			t.Errorf("%s lists %q, want %q", name, runs, test.want)
		}
	}
}

func TestRemoveRun_DeletesItsConversations(t *testing.T) {
	f := setup(t)
	for _, run := range []string{"one", "two"} {
		for command := range 2 {
			if err := f.Append(t.Context(), origin(of(run, "job-"+run)), conversations.Batch{Command: command, First: 1, Messages: says("a"), StopReason: "end_turn"}, large); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.Archive(t.Context()); err != nil {
		t.Fatal(err)
	}
	removed := f.ids(store.Filter{RunID: "one"})
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error { return f.RemoveRunTx(t.Context(), tx, "one") }); err != nil {
		t.Fatal(err)
	}
	for _, id := range removed {
		if _, err := f.Get(t.Context(), id); !errors.Is(err, conversations.ErrNotFound) {
			t.Fatalf("a deleted conversation answers %v", err)
		}
		if _, err := f.Messages(t.Context(), id, 0, 1); !errors.Is(err, conversations.ErrNotFound) {
			t.Fatalf("the messages of a deleted conversation answer %v", err)
		}
	}
	for _, id := range f.ids(store.Filter{}) {
		if texts := f.texts(id); !slices.Equal(texts, []string{"a"}) {
			t.Fatalf("messages of another run=%q", texts)
		}
	}
}

func (f *fixture) ids(filter store.Filter) []string {
	f.Helper()
	filter.Limit = 10
	items, _, err := f.List(f.Context(), filter)
	if err != nil || len(items) != 2 {
		f.Fatalf("conversations=%+v error=%v", items, err)
	}
	return []string{items[0].ID, items[1].ID}
}

func TestMessages_ReportsIncompleteArchive(t *testing.T) {
	f := setup(t)
	c := of("one", "job")
	c.Title = "Incomplete"
	upload, err := f.Add(t.Context(), allowed, c, says("one"), large)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE ordos_conversations SET messages=2 WHERE id=?", upload.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Messages(t.Context(), upload.ID, 0, 10); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("incomplete archive: %v", err)
	}
}

func TestArchive_KeepsTheRowsOfAnIncompleteConversation(t *testing.T) {
	f := setup(t)
	if err := f.append(conversations.Batch{First: 1, Messages: says("a", "b", "c"), StopReason: "end_turn"}, large); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM ordos_conversation_messages WHERE number=2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Archive(t.Context()); err == nil {
		t.Error("archived a conversation without one of its messages")
	}
	page, err := f.Messages(t.Context(), f.only(store.Filter{}).ID, 0, 10)
	if err != nil || len(page.Messages) != 2 {
		t.Errorf("messages left = %v, %v", page.Messages, err)
	}
}
