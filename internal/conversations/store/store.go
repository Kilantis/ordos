// Package store keeps conversations. The messages of an open conversation are
// rows; those of an ended one are one file, with the other files of the project.
package store

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/workflow"
)

//go:embed schema
var schema embed.FS

func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "conversations", files, err
}

type Store struct {
	db    *db.Database
	files *objectstore.Store
}

func New(database *db.Database, files *objectstore.Store) *Store {
	return &Store{db: database, files: files}
}

// timeFormat keeps the order of times when their texts are compared.
const timeFormat = "2006-01-02T15:04:05.000000000Z"

// archive holds one message per line, as JSON.
func archive(id string) objects.Address {
	return objects.Address{Namespace: "conversation/" + id, Key: "messages.jsonl"}
}

const columns = "id,source,title,agent,author,element_type,element_id,run,workflow,step,job,job_run,command,created_at,updated_at,messages,bytes,truncated,stop_reason,closed"

// stored is a conversation with what only the store uses.
type stored struct {
	conversations.Conversation
	received int64
	archived bool
}

func scan(row interface{ Scan(...any) error }, more ...any) (conversations.Conversation, error) {
	var c conversations.Conversation
	var command sql.NullInt64
	var created, updated string
	err := row.Scan(append([]any{&c.ID, &c.Source, &c.Title, &c.Agent, &c.Author, &c.ElementType, &c.ElementID, &c.RunID, &c.Workflow, &c.Step, &c.Job, &c.JobRunID,
		&command, &created, &updated, &c.Messages, &c.Bytes, &c.Truncated, &c.StopReason, &c.Closed}, more...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return c, conversations.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if command.Valid {
		c.Command = new(int(command.Int64))
	}
	if c.CreatedAt, err = time.Parse(timeFormat, created); err != nil {
		return c, err
	}
	c.UpdatedAt, err = time.Parse(timeFormat, updated)
	return c, err
}

func find(ctx context.Context, tx *sql.Tx, where string, args ...any) (stored, error) {
	var found stored
	var err error
	found.Conversation, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+",received,archived FROM ordos_conversations WHERE "+where, args...), &found.received, &found.archived)
	return found, err
}

func insert(ctx context.Context, tx *sql.Tx, c stored) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO ordos_conversations("+columns+",received,archived) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		c.ID, c.Source, c.Title, c.Agent, c.Author, c.ElementType, c.ElementID, c.RunID, c.Workflow, c.Step, c.Job, c.JobRunID, c.Command,
		c.CreatedAt.Format(timeFormat), c.UpdatedAt.Format(timeFormat), c.Messages, c.Bytes, c.Truncated, c.StopReason, c.Closed, c.received, c.archived)
	return err
}

func newID() string { return strings.ToLower(rand.Text()) }

// Append adds what a worker sends to the conversation of one of its commands.
// The caller resolves the command and checks that it can still send in the
// same transaction as the append.
func (s *Store) Append(ctx context.Context, originOf func(context.Context, *sql.Tx) (conversations.Conversation, error), batch conversations.Batch, maxBytes int64) error {
	if err := batch.Check(); err != nil {
		return err
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		origin, err := originOf(ctx, tx)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		current, err := find(ctx, tx, "job_run=? AND command=?", origin.JobRunID, batch.Command)
		if errors.Is(err, conversations.ErrNotFound) {
			origin.ID, origin.Source, origin.Command = newID(), conversations.ACP, &batch.Command
			origin.CreatedAt, origin.UpdatedAt = now, now
			current = stored{Conversation: origin}
			err = insert(ctx, tx, current)
		}
		if err != nil {
			return err
		}
		known := current.received - (batch.First - 1)
		if known < 0 {
			return fmt.Errorf("the message %d is missing: %w", current.received+1, conversations.ErrInvalid)
		}
		fresh := batch.Messages[min(known, int64(len(batch.Messages))):]
		if current.Closed {
			if len(fresh) > 0 {
				return conversations.ErrClosed
			}
			return nil
		}
		for _, message := range fresh {
			current.received++
			if current.Truncated || current.Bytes+message.Size() > maxBytes {
				current.Truncated = true
				continue
			}
			content, err := json.Marshal(message)
			if err != nil {
				return err
			}
			current.Messages++
			current.Bytes += message.Size()
			if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_conversation_messages(conversation,number,content) VALUES (?,?,?)", current.ID, current.Messages, string(content)); err != nil {
				return err
			}
		}
		if len(fresh) > 0 {
			current.UpdatedAt = now
		}
		if batch.Agent != "" {
			current.Agent = batch.Agent
		}
		if batch.Title != "" {
			current.Title = batch.Title
		}
		current.StopReason, current.Closed = batch.StopReason, batch.StopReason != ""
		_, err = tx.ExecContext(ctx, "UPDATE ordos_conversations SET title=?,agent=?,updated_at=?,messages=?,bytes=?,received=?,truncated=?,stop_reason=?,closed=? WHERE id=?",
			current.Title, current.Agent, current.UpdatedAt.Format(timeFormat), current.Messages, current.Bytes, current.received, current.Truncated, current.StopReason, current.Closed, current.ID)
		return err
	})
}

// CloseTx ends the conversations a job left open.
func (s *Store) CloseTx(ctx context.Context, tx *sql.Tx, jobRunID string) error {
	_, err := tx.ExecContext(ctx, "UPDATE ordos_conversations SET closed=1 WHERE job_run=? AND closed=0", jobRunID)
	return err
}

// Add stores a whole conversation a caller sends. guard runs in the same
// transaction.
func (s *Store) Add(ctx context.Context, guard func(context.Context, *sql.Tx) error, c conversations.Conversation, messages []conversations.Message, maxBytes int64) (conversations.Conversation, error) {
	if err := c.CheckUpload(messages); err != nil {
		return c, err
	}
	c.ID, c.Source, c.Closed, c.Messages = newID(), conversations.Upload, true, int64(len(messages))
	var lines bytes.Buffer
	encoder := json.NewEncoder(&lines)
	for _, message := range messages {
		if c.Bytes += message.Size(); c.Bytes > maxBytes {
			return c, conversations.ErrTooLarge
		}
		if err := encoder.Encode(message); err != nil {
			return c, err
		}
	}
	publish, release, err := s.files.StageFile(ctx, archive(c.ID), &lines, int64(lines.Len()))
	if err != nil {
		return c, err
	}
	defer release()
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		if err := guard(ctx, tx); err != nil {
			return err
		}
		c.CreatedAt = time.Now().UTC()
		c.UpdatedAt = c.CreatedAt
		if err := insert(ctx, tx, stored{Conversation: c, received: c.Messages, archived: true}); err != nil {
			return err
		}
		return publish(ctx, tx)
	})
	return c, err
}

// Archive moves the messages of the conversations that have ended to files. One
// that fails does not keep the others and stays readable.
func (s *Store) Archive(ctx context.Context) error {
	const page = 100
	var failures []error
	for after := int64(0); ; {
		var ids []string
		err := s.db.Read(ctx, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, "SELECT sequence,id FROM ordos_conversations WHERE closed=1 AND archived=0 AND sequence>? ORDER BY sequence LIMIT ?", after, page)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&after, &id); err != nil {
					return err
				}
				ids = append(ids, id)
			}
			return rows.Err()
		})
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		for _, id := range ids {
			if err := s.archive(ctx, id); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failures = append(failures, fmt.Errorf("conversation %s: %w", id, err))
			}
		}
		if len(ids) < page {
			return errors.Join(failures...)
		}
	}
}

func (s *Store) archive(ctx context.Context, id string) error {
	var lines bytes.Buffer
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		found, err := find(ctx, tx, "id=?", id)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT content FROM ordos_conversation_messages WHERE conversation=? ORDER BY number", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		count := int64(0)
		for ; rows.Next(); count++ {
			var content string
			if err := rows.Scan(&content); err != nil {
				return err
			}
			lines.WriteString(content + "\n")
		}
		if err := rows.Err(); err != nil {
			return err
		}
		// The rows are deleted once the file is written.
		if count != found.Messages {
			return fmt.Errorf("%d messages, want %d", count, found.Messages)
		}
		return nil
	}); errors.Is(err, conversations.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	publish, release, err := s.files.StageFile(ctx, archive(id), &lines, int64(lines.Len()))
	if err != nil {
		return err
	}
	defer release()
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE ordos_conversations SET archived=1 WHERE id=? AND archived=0", id)
		if err != nil {
			return err
		}
		// The lifecycle may have deleted it.
		if changed, err := result.RowsAffected(); err != nil || changed == 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_conversation_messages WHERE conversation=?", id); err != nil {
			return err
		}
		return publish(ctx, tx)
	})
}

func (s *Store) Get(ctx context.Context, id string) (conversations.Conversation, error) {
	var found stored
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		found, err = find(ctx, tx, "id=?", id)
		return err
	})
	return found.Conversation, err
}

// Page holds messages and the number of the last one, which selects the next
// page.
type Page struct {
	Messages []conversations.Numbered
	Next     int64
	// Closed says that no message will follow the last page.
	Closed bool
}

// maxPageBytes ends a page before its limit. The message that crosses it is
// part of the page.
const maxPageBytes = 4 << 20

// Messages returns up to limit messages after a number, fewer when they are
// large.
func (s *Store) Messages(ctx context.Context, id string, after int64, limit int) (Page, error) {
	page, size := Page{Messages: []conversations.Numbered{}, Next: after}, 0
	full := func() bool { return len(page.Messages) >= limit || size >= maxPageBytes }
	add := func(content []byte) error {
		message := conversations.Numbered{Number: page.Next + 1}
		if err := json.Unmarshal(content, &message.Message); err != nil {
			return fmt.Errorf("reading message %d of conversation %s: %w", message.Number, id, err)
		}
		page.Messages, page.Next = append(page.Messages, message), message.Number
		size += len(content)
		return nil
	}
	var found stored
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if found, err = find(ctx, tx, "id=?", id); err != nil || found.archived {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT content FROM ordos_conversation_messages WHERE conversation=? AND number>? ORDER BY number LIMIT ?", id, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for !full() && rows.Next() {
			var content []byte
			if err := rows.Scan(&content); err != nil {
				return err
			}
			if err := add(content); err != nil {
				return err
			}
		}
		return rows.Err()
	}); err != nil {
		return page, err
	}
	page.Closed = found.Closed
	if !found.archived || after >= found.Messages {
		return page, nil
	}
	content, _, err := s.files.Open(ctx, archive(id), "", objects.Range{Length: -1})
	if errors.Is(err, objects.ErrNotFound) {
		// The archive was deleted after we read the conversation.
		return page, conversations.ErrNotFound
	}
	if err != nil {
		return page, err
	}
	defer content.Close()
	lines := bufio.NewReader(content)
	for number := int64(1); number <= found.Messages && !full(); number++ {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return page, io.ErrUnexpectedEOF
		}
		if err != nil {
			return page, err
		}
		if number > after {
			if err := add(line); err != nil {
				return page, err
			}
		}
	}
	return page, nil
}

// Filter selects conversations, newest first. Trial conversations are
// omitted unless the filter specifies an element type, run or job run.
type Filter struct {
	ElementType, ElementID string
	RunID, JobRunID        string
	Source                 conversations.Source
	// Text matches part of the title, the agent, the step or the job.
	Text string
	// CreatedAfter is inclusive and CreatedBefore exclusive.
	CreatedAfter, CreatedBefore time.Time
	// Before selects what comes after the last conversation of a page.
	Before int64
	Limit  int
}

// List returns a page and the Before value for the next page, or zero on the last page.
func (s *Store) List(ctx context.Context, filter Filter) ([]conversations.Conversation, int64, error) {
	where, args := []string{"1"}, []any{}
	and := func(condition string, values ...any) {
		where, args = append(where, condition), append(args, values...)
	}
	for _, field := range []struct{ column, value string }{
		{"element_type", filter.ElementType}, {"element_id", filter.ElementID}, {"run", filter.RunID}, {"job_run", filter.JobRunID}, {"source", string(filter.Source)},
	} {
		if field.value != "" {
			and(field.column+"=?", field.value)
		}
	}
	if filter.ElementType == "" && filter.RunID == "" && filter.JobRunID == "" {
		and("element_type<>?", workflow.TrialElementType)
	}
	if filter.Text != "" {
		and("instr(lower(title||char(10)||agent||char(10)||step||char(10)||job),lower(?))>0", filter.Text)
	}
	if !filter.CreatedAfter.IsZero() {
		and("created_at>=?", filter.CreatedAfter.UTC().Format(timeFormat))
	}
	if !filter.CreatedBefore.IsZero() {
		and("created_at<?", filter.CreatedBefore.UTC().Format(timeFormat))
	}
	if filter.Before > 0 {
		and("sequence<?", filter.Before)
	}
	items, next := []conversations.Conversation{}, int64(0)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+columns+",sequence FROM ordos_conversations WHERE "+strings.Join(where, " AND ")+" ORDER BY sequence DESC LIMIT ?", append(args, filter.Limit+1)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var last int64
		for rows.Next() {
			if len(items) == filter.Limit {
				next = last
				break
			}
			item, err := scan(rows, &last)
			if err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, next, err
}

// RemoveTx deletes a conversation with its messages.
func (s *Store) RemoveTx(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_conversations WHERE id=?", id); err != nil {
		return err
	}
	return s.files.Remove(ctx, tx, archive(id).Namespace)
}

// RemoveRunTx deletes the conversations of a run.
func (s *Store) RemoveRunTx(ctx context.Context, tx *sql.Tx, runID string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM ordos_conversations WHERE run=?", runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.RemoveTx(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}
