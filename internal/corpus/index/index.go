// Package index maintains the search index of one text collection: its
// full-text index, its passages and their embeddings. They live in the same
// SQLite database as the collection's entries, so an entry and its index
// change in one transaction.
//
// The collection's schema creates the tables. Its entries table provides the
// columns id, seq, key, state, title, text, media_type and language.
package index

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"github.com/google/uuid"
)

// maxAttempts counts the initial attempt and all transient retries
// before the entry waits for a change or an explicit reindex.
const maxAttempts = 5

// Index is safe for concurrent use. Methods that take a transaction join the
// caller's; the others open their own.
//
// An entry's passages always describe its current text: a changed text loses
// them until the engine embeds it again.
type Index struct {
	db       *db.Database
	entries  string
	search   string
	targets  string
	passages string
	state    string
}

// New returns the index of the collection whose tables start with prefix.
func New(database *db.Database, prefix string) *Index {
	return &Index{
		db: database, entries: prefix + "entries", search: prefix + "search",
		targets: prefix + "targets", passages: prefix + "passages", state: prefix + "index",
	}
}

// Track queues an entry's text for embedding. A text that was already tracked
// keeps its embeddings.
func (x *Index) Track(ctx context.Context, tx *sql.Tx, entry, title, mediaType, language, text string) error {
	hash := inputHash(title, mediaType, language, text)
	result, err := tx.ExecContext(ctx, "INSERT INTO "+x.targets+" (entry,input_hash) VALUES(?,?)"+
		" ON CONFLICT(entry) DO UPDATE SET input_hash=excluded.input_hash,attempt_id=excluded.attempt_id,"+
		" request='',state='pending',attempts=0,next_attempt=0,error='' WHERE input_hash<>excluded.input_hash", entry, hash)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM "+x.passages+" WHERE entry=?", entry)
	return err
}

// Forget removes an entry's passages and its place in the queue.
func (x *Index) Forget(ctx context.Context, tx *sql.Tx, entry string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+x.passages+" WHERE entry=?", entry); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM "+x.targets+" WHERE entry=?", entry)
	return err
}

// inputHash covers everything that decides an entry's embeddings: the text the
// model reads, how it is cut into passages, and whether the model knows its
// language.
func inputHash(values ...string) string {
	h := sha256.New()
	for _, value := range values {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		h.Write(length[:])
		h.Write([]byte(value))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// IndexReady reports whether vector search can use this model. It starts a
// rebuild on a model change. Ordinary pending entries do not block search.
func (x *Index) IndexReady(ctx context.Context, fingerprint string) (bool, error) {
	var ready bool
	err := x.db.Read(ctx, func(tx *sql.Tx) (err error) {
		ready, err = x.ready(ctx, tx, fingerprint)
		return err
	})
	if ready || err != nil {
		return ready, err
	}
	err = x.db.Write(ctx, func(tx *sql.Tx) error {
		var built string
		if err := tx.QueryRowContext(ctx, "SELECT fingerprint FROM "+x.state).Scan(&built); err != nil {
			return err
		}
		if built != fingerprint {
			if err := x.clear(ctx, tx); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+x.state+" SET fingerprint=?", fingerprint); err != nil {
				return err
			}
		}
		if err := x.settle(ctx, tx); err != nil {
			return err
		}
		ready, err = x.ready(ctx, tx, fingerprint)
		return err
	})
	return ready, err
}

func (x *Index) ready(ctx context.Context, tx *sql.Tx, fingerprint string) (bool, error) {
	var ready bool
	err := tx.QueryRowContext(ctx, "SELECT fingerprint=? AND rebuilding=0 FROM "+x.state, fingerprint).Scan(&ready)
	return ready, err
}

// settle ends a rebuild once no entry is waiting.
func (x *Index) settle(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE "+x.state+" SET rebuilding=0 WHERE rebuilding=1 AND NOT EXISTS(SELECT 1 FROM "+x.targets+" WHERE state='pending')")
	return err
}

// clear drops every embedding and queues every entry again.
func (x *Index) clear(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		"DELETE FROM " + x.passages,
		"UPDATE " + x.targets + " SET attempt_id=randomblob(16),request=CASE WHEN state='pending' THEN request ELSE '' END,state='pending',attempts=0,next_attempt=0,error=''",
		"UPDATE " + x.state + " SET rebuilding=1,request=CASE WHEN rebuilding=1 THEN request ELSE '' END",
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// Reindex recomputes one entry's embeddings, or every entry's when entry is
// empty. It returns the request Overview reports on; a request that is still
// pending is returned again.
func (x *Index) Reindex(ctx context.Context, tx *sql.Tx, entry string) (string, error) {
	var request string
	var pending bool
	if entry == "" {
		if err := tx.QueryRowContext(ctx, "SELECT request,rebuilding FROM "+x.state).Scan(&request, &pending); err != nil {
			return "", err
		}
		if pending && request != "" {
			return request, nil
		}
		request = uuid.NewString()
		if err := x.clear(ctx, tx); err != nil {
			return "", err
		}
		_, err := tx.ExecContext(ctx, "UPDATE "+x.state+" SET request=?", request)
		return request, err
	}
	err := tx.QueryRowContext(ctx, "SELECT request,state='pending' FROM "+x.targets+" WHERE entry=?", entry).Scan(&request, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return "", corpus.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if pending && request != "" {
		return request, nil
	}
	request = uuid.NewString()
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+x.passages+" WHERE entry=?", entry); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, "UPDATE "+x.targets+" SET attempt_id=randomblob(16),request=?,state='pending',attempts=0,next_attempt=0,error='' WHERE entry=?", request, entry)
	return request, err
}

// IndexWork returns entries due for embedding, oldest retry first.
func (x *Index) IndexWork(ctx context.Context, fingerprint string, limit int) ([]corpus.IndexWork, error) {
	var work []corpus.IndexWork
	err := x.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT d.id,d.title,d.media_type,d.language,d.text,t.attempt_id"+
			" FROM "+x.targets+" t JOIN "+x.entries+" d ON d.id=t.entry"+
			" WHERE (SELECT fingerprint FROM "+x.state+")=? AND t.state='pending' AND t.next_attempt<=? ORDER BY t.next_attempt,t.entry LIMIT ?", fingerprint, time.Now().UnixMilli(), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item corpus.IndexWork
			if err := rows.Scan(&item.Entry, &item.Title, &item.MediaType, &item.Language, &item.Text, &item.AttemptID); err != nil {
				return err
			}
			work = append(work, item)
		}
		return rows.Err()
	})
	return work, err
}

// SaveIndex records one embedding attempt. It ignores a result that a newer
// text or reindex request has overtaken.
func (x *Index) SaveIndex(ctx context.Context, result corpus.IndexResult) error {
	work := result.Work
	return x.db.Write(ctx, func(tx *sql.Tx) error {
		var attempts int
		err := tx.QueryRowContext(ctx, "SELECT attempts FROM "+x.targets+" WHERE entry=? AND attempt_id=? AND state='pending'",
			work.Entry, work.AttemptID).Scan(&attempts)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if result.Failure != "" {
			attempts++
			state, next := "pending", time.Now().Add(time.Second<<attempts).UnixMilli()
			if result.Permanent || attempts >= maxAttempts {
				state, next = "failed", 0
			}
			_, err := tx.ExecContext(ctx, "UPDATE "+x.targets+" SET attempt_id=randomblob(16),state=?,attempts=?,next_attempt=?,error=? WHERE entry=?", state, attempts, next, result.Failure, work.Entry)
			if err != nil {
				return err
			}
			return x.settle(ctx, tx)
		}
		insert, err := tx.PrepareContext(ctx, "INSERT INTO "+x.passages+" (entry,start,end,section,embedding) VALUES(?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer insert.Close()
		for _, passage := range result.Passages {
			if passage.Start < 0 || passage.End < passage.Start || passage.End > int64(len(work.Text)) || !utf8.ValidString(work.Text[passage.Start:passage.End]) {
				return fmt.Errorf("passage %s of entry %s does not match its text", passage.Passage(), work.Entry)
			}
			if _, err := insert.ExecContext(ctx, work.Entry, passage.Start, passage.End, passage.Section, encode(passage.Vector)); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE "+x.targets+" SET state='ready',attempts=0,next_attempt=0,error='' WHERE entry=?", work.Entry)
		if err != nil {
			return err
		}
		return x.settle(ctx, tx)
	})
}

// encode writes a vector in sqlite-vec's float32 format.
func encode(vector []float32) []byte {
	data := make([]byte, 0, 4*len(vector))
	for _, value := range vector {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(value))
	}
	return data
}

var _ corpus.IndexStore = (*Index)(nil)
