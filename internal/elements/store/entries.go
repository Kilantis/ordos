package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/elements"
)

const entryColumns = "key, title, section, state, who, link, detail, updated_at, updated_by"

// Entries returns an element's entries in creation order.
func (s *Store) Entries(ctx context.Context, typ, id string) ([]elements.Entry, error) {
	var entries []elements.Entry
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		if _, err := s.get(ctx, tx, typ, id); err != nil {
			return err
		}
		var err error
		entries, err = s.entries(ctx, tx, typ, id)
		return err
	})
	return entries, err
}

func (s *Store) entries(ctx context.Context, tx *sql.Tx, typ, id string) ([]elements.Entry, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+entryColumns+" FROM "+s.tables.entries+" WHERE type = ? AND id = ? ORDER BY rowid", typ, id)
	if err != nil {
		return nil, fmt.Errorf("reading the entries of element %s/%s: %w", typ, id, err)
	}
	defer rows.Close()
	entries := []elements.Entry{}
	for rows.Next() {
		var entry elements.Entry
		var state, who, at, author string
		if err := rows.Scan(&entry.Key, &entry.Title, &entry.Section, &state, &who, &entry.Link, &entry.Detail, &at, &author); err != nil {
			return nil, err
		}
		entry.State, entry.Who = elements.EntryState(state), elements.Actor(who)
		if entry.UpdatedAt, err = parseTime(at); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(author), &entry.UpdatedBy); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// PutEntry creates an entry, which requires a title, or changes the fields
// write names. A write that changes nothing records nothing.
func (s *Store) PutEntry(ctx context.Context, typ, id, key string, write elements.EntryWrite, author elements.Author, at time.Time) (elements.Entry, error) {
	if err := elements.CheckKey("key", key); err != nil {
		return elements.Entry{}, err
	}
	return s.change(ctx, typ, id, key, author, at, putDecision(key, write))
}

// putDecision applies the supplied fields to a new or existing entry.
func putDecision(key string, write elements.EntryWrite) entryDecision {
	return func(current *elements.Entry) (*elements.Entry, elements.EntryAction, map[string][2]*string, string, error) {
		if err := write.Check(current == nil); err != nil {
			return nil, "", nil, "", err
		}
		action := elements.EntryUpdated
		base := elements.Entry{Key: key}
		if current == nil {
			action = elements.EntryCreated
		} else {
			base = *current
		}
		next, changes := write.Apply(base)
		return &next, action, changes, "", nil
	}
}

// entryDecision receives the current entry (nil if absent) and returns its
// replacement (nil to delete), action, changed fields and decision comment.
type entryDecision func(current *elements.Entry) (*elements.Entry, elements.EntryAction, map[string][2]*string, string, error)

// DeleteEntry removes an entry; its history keeps the deletion.
func (s *Store) DeleteEntry(ctx context.Context, typ, id, key string, author elements.Author, at time.Time) error {
	_, err := s.change(ctx, typ, id, key, author, at, func(current *elements.Entry) (*elements.Entry, elements.EntryAction, map[string][2]*string, string, error) {
		if current == nil {
			return nil, "", nil, "", elements.ErrEntryNotFound
		}
		return nil, elements.EntryDeleted, map[string][2]*string{}, "", nil
	})
	return err
}

// DecideEntry approves an open entry awaiting a person, which becomes done,
// or refuses it, which becomes failed. The comment replaces the detail,
// which is cleared without one.
func (s *Store) DecideEntry(ctx context.Context, typ, id, key string, approve bool, comment, expectedVersion string, author elements.Author, at time.Time) (elements.Entry, error) {
	if err := elements.CheckNote("comment", comment); err != nil {
		return elements.Entry{}, err
	}
	return s.change(ctx, typ, id, key, author, at, func(current *elements.Entry) (*elements.Entry, elements.EntryAction, map[string][2]*string, string, error) {
		if current == nil {
			return nil, "", nil, "", elements.ErrEntryNotFound
		}
		if expectedVersion != "" && current.Version() != expectedVersion {
			return nil, "", nil, "", elements.ErrEntryChanged
		}
		if !current.AwaitsPerson() {
			return nil, "", nil, "", elements.ErrNotAwaitingPerson
		}
		state, action := string(elements.EntryDone), elements.EntryApproved
		if !approve {
			state, action = string(elements.EntryFailed), elements.EntryRefused
		}
		next, changes := elements.EntryWrite{State: &state, Detail: &comment}.Apply(*current)
		return &next, action, changes, comment, nil
	})
}

// change applies decide to an entry, nil when absent, and stores its result:
// the new entry, or nil to delete it. It records the change in the entry's
// history and for the entries trigger definitions watching it.
func (s *Store) change(ctx context.Context, typ, id, key string, author elements.Author, at time.Time, decide entryDecision) (elements.Entry, error) {
	var result elements.Entry
	err := s.database.Write(ctx, func(tx *sql.Tx) (err error) {
		result, err = s.changeTx(ctx, tx, typ, id, key, author, at, decide)
		return err
	})
	return result, err
}

func (s *Store) changeTx(ctx context.Context, tx *sql.Tx, typ, id, key string, author elements.Author, at time.Time, decide entryDecision) (elements.Entry, error) {
	encoded, err := json.Marshal(author)
	if err != nil {
		return elements.Entry{}, err
	}
	when := formatTime(at)
	var result elements.Entry
	record, err := s.get(ctx, tx, typ, id)
	if err != nil {
		return elements.Entry{}, err
	}
	before, err := s.entries(ctx, tx, typ, id)
	if err != nil {
		return elements.Entry{}, err
	}
	var previous *elements.Entry
	if index := slices.IndexFunc(before, func(entry elements.Entry) bool { return entry.Key == key }); index >= 0 {
		previous = &before[index]
	}
	next, action, changes, comment, err := decide(previous)
	if err != nil {
		return elements.Entry{}, err
	}
	if next != nil && previous != nil && len(changes) == 0 && action == elements.EntryUpdated {
		result = *previous
		return result, nil
	}
	switch {
	case next == nil:
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.tables.entries+" WHERE type = ? AND id = ? AND key = ?", typ, id, key)
	case previous == nil:
		if len(before) >= elements.MaxEntries {
			return elements.Entry{}, elements.ErrTooManyEntries
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.tables.entries+" (type, id, "+entryColumns+", created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			typ, id, key, next.Title, next.Section, string(next.State), string(next.Who), next.Link, next.Detail, when, string(encoded), when)
	default:
		_, err = tx.ExecContext(ctx, "UPDATE "+s.tables.entries+" SET title = ?, section = ?, state = ?, who = ?, link = ?, detail = ?, updated_at = ?, updated_by = ? WHERE type = ? AND id = ? AND key = ?",
			next.Title, next.Section, string(next.State), string(next.Who), next.Link, next.Detail, when, string(encoded), typ, id, key)
	}
	if err != nil {
		return elements.Entry{}, fmt.Errorf("writing entry %s of element %s/%s: %w", key, typ, id, err)
	}
	if next != nil {
		next.UpdatedAt, next.UpdatedBy = at.UTC(), author
		result = *next
	}
	history, err := json.Marshal(changes)
	if err != nil {
		return elements.Entry{}, err
	}
	recorded, err := tx.ExecContext(ctx, "INSERT INTO "+s.tables.changes+" (type, id, key, at, author, action, changes, comment) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		typ, id, key, when, string(encoded), string(action), string(history), comment)
	if err != nil {
		return elements.Entry{}, fmt.Errorf("recording the change of entry %s of element %s/%s: %w", key, typ, id, err)
	}
	sequence, err := recorded.LastInsertId()
	if err != nil {
		return elements.Entry{}, err
	}
	after := slices.DeleteFunc(slices.Clone(before), func(entry elements.Entry) bool { return entry.Key == key })
	if next != nil {
		after = append(after, *next)
	}
	err = s.fire(ctx, tx, record, entryChange{before: before, after: after, previous: previous, next: next, key: key, action: action, author: author, comment: comment, sequence: sequence, at: at})
	return result, err
}

// DeclaredEntry is an entry each element of a type receives.
type DeclaredEntry struct {
	Key   string
	Write elements.EntryWrite
}

// receiveDeclaredTx gives an element, from ordos, the declared entries
// it never had: an entry deleted since is not created again. A full element
// receives no more.
func (s *Store) receiveDeclaredTx(ctx context.Context, tx *sql.Tx, start RunStart, declared []DeclaredEntry) error {
	if len(declared) == 0 {
		return nil
	}
	typ, id := start.Type, start.ID
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT key FROM "+s.tables.changes+" WHERE type = ? AND id = ?", typ, id)
	if err != nil {
		return fmt.Errorf("reading the entries element %s/%s had: %w", typ, id, err)
	}
	seenKeys := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		seenKeys[key] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, entry := range declared {
		if seenKeys[entry.Key] {
			continue
		}
		_, err := s.changeTx(ctx, tx, typ, id, entry.Key, elements.OrdosAuthor(), start.At, putDecision(entry.Key, entry.Write))
		if errors.Is(err, elements.ErrTooManyEntries) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("giving element %s/%s its declared entry %s: %w", typ, id, entry.Key, err)
		}
	}
	return nil
}

// EntryHistory returns the changes of an entry, newest first. A deleted
// entry keeps its history.
func (s *Store) EntryHistory(ctx context.Context, typ, id, key string) ([]elements.EntryChange, error) {
	changes := []elements.EntryChange{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		if _, err := s.get(ctx, tx, typ, id); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT at, author, action, changes, comment FROM "+s.tables.changes+" WHERE type = ? AND id = ? AND key = ? ORDER BY sequence DESC", typ, id, key)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var change elements.EntryChange
			var at, author, action, fields string
			if err := rows.Scan(&at, &author, &action, &fields, &change.Comment); err != nil {
				return err
			}
			change.Action = elements.EntryAction(action)
			if change.At, err = parseTime(at); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(author), &change.Author); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(fields), &change.Changes); err != nil {
				return err
			}
			changes = append(changes, change)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(changes) == 0 {
			return elements.ErrEntryNotFound
		}
		return nil
	})
	return changes, err
}

// entryChange is one entry change within its element's entries.
type entryChange struct {
	before, after  []elements.Entry
	previous, next *elements.Entry
	key            string
	action         elements.EntryAction
	author         elements.Author
	comment        string
	sequence       int64
	at             time.Time
}

// fire records the change for each entries trigger definition with a trigger
// watching the changed entry, with the input of each of its triggers whose
// condition the change meets. Triggers fire whatever the element's status.
func (s *Store) fire(ctx context.Context, tx *sql.Tx, record elements.Record, change entryChange) error {
	if s.triggers == nil {
		return nil
	}
	triggers, err := s.triggers(ctx, tx, record.Type)
	if err != nil {
		return fmt.Errorf("reading the entries triggers of element type %s: %w", record.Type, err)
	}
	event := elements.TriggerEvent{Action: change.action, Author: change.author, Comment: change.comment, At: change.at.UTC()}
	event.Element.Type, event.Element.ID = record.Type, record.ID
	event.Entry.Key, event.Entry.Before, event.Entry.After = change.key, change.previous, change.next
	calls := map[string]map[string]json.RawMessage{}
	var endpoints []string
	for _, trigger := range triggers {
		if !trigger.Watches(change.previous, change.next) {
			continue
		}
		fired, known := calls[trigger.Endpoint]
		if !known {
			fired = map[string]json.RawMessage{}
			calls[trigger.Endpoint] = fired
			endpoints = append(endpoints, trigger.Endpoint)
		}
		if !trigger.Fires(change.before, change.after, change.previous, change.next) {
			continue
		}
		input := event
		input.Trigger, input.On, input.Entries = trigger.Name, trigger.On, trigger.Selected(change.after)
		if fired[trigger.Name], err = json.Marshal(input); err != nil {
			return err
		}
	}
	if len(endpoints) == 0 {
		return nil
	}
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	for _, endpoint := range endpoints {
		fired, err := json.Marshal(calls[endpoint])
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO "+s.tables.calls+" (id, type, element_id, endpoint, body, fired, at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			callID(change.sequence, endpoint), record.Type, record.ID, endpoint, string(body), string(fired), formatTime(change.at))
		if err != nil {
			return fmt.Errorf("recording the change of entry %s for trigger definition %s: %w", change.key, endpoint, err)
		}
	}
	return nil
}

// callID identifies one change for one entries trigger definition.
func callID(sequence int64, endpoint string) string {
	digest := sha256.New()
	for _, part := range []string{"entries", strconv.FormatInt(sequence, 10), endpoint} {
		digest.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
	}
	return "entries-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest.Sum(nil)))[:26]
}

// TriggerCall is an entry change an entries trigger definition must receive.
type TriggerCall struct {
	ID                     string
	ElementType, ElementID string
	Endpoint               string
	Body                   []byte
	// Fired holds the input of each trigger whose condition the change
	// meets, by trigger name.
	Fired map[string][]byte
	At    time.Time
	// Attempts counts the deliveries that failed for a transient reason.
	Attempts int
}

// DueCalls returns at most limit calls to deliver at now, oldest first.
func (s *Store) DueCalls(ctx context.Context, now time.Time, limit int) ([]TriggerCall, error) {
	var calls []TriggerCall
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id, type, element_id, endpoint, body, fired, at, attempts FROM "+s.tables.calls+
			" WHERE next_attempt_at <= ? ORDER BY sequence LIMIT ?", formatTime(now), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var call TriggerCall
			var body, fired, at string
			if err := rows.Scan(&call.ID, &call.ElementType, &call.ElementID, &call.Endpoint, &body, &fired, &at, &call.Attempts); err != nil {
				return err
			}
			call.Body = []byte(body)
			var inputs map[string]json.RawMessage
			if err := json.Unmarshal([]byte(fired), &inputs); err != nil {
				return fmt.Errorf("reading entries call %s: %w", call.ID, err)
			}
			call.Fired = make(map[string][]byte, len(inputs))
			for name, input := range inputs {
				call.Fired[name] = input
			}
			if call.At, err = parseTime(at); err != nil {
				return err
			}
			calls = append(calls, call)
		}
		return rows.Err()
	})
	return calls, err
}

// CallReceived removes a call its definition received.
func (s *Store) CallReceived(ctx context.Context, id string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM "+s.tables.calls+" WHERE id = ?", id)
		return err
	})
}

// RetryCall keeps a call whose delivery failed for a transient reason, for
// another attempt at next.
func (s *Store) RetryCall(ctx context.Context, id string, next time.Time) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE "+s.tables.calls+" SET attempts = attempts + 1, next_attempt_at = ? WHERE id = ?", formatTime(next), id)
		return err
	})
}
