package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/objects"
)

// position is where a page ended: after a key, or after a group of keys
// sharing a prefix.
type position struct {
	After   string `json:"k"`
	Group   bool   `json:"g,omitempty"`
	Size    int64  `json:"s,omitempty"`
	Updated string `json:"u,omitempty"`
}

// selection builds the FROM and WHERE clauses of a listing.
type selection struct {
	from  string
	where []string
	args  []any
	// order is the listing's direction, and column what it sorts by before the
	// key, if anything.
	order, column string
	grouped       bool
}

func (q *selection) add(condition string, args ...any) {
	q.where, q.args = append(q.where, condition), append(q.args, args...)
}

// view selects the rows the binding shows of a namespace.
func (s *Store) view(namespace string) selection {
	if !s.binding.Over || objects.LayerElement(namespace) == "" {
		return selection{from: table + " o", where: []string{"o.namespace=?"}, args: []any{namespace}}
	}
	// In key order, SQLite reads both branches from their indexes and merges them.
	return selection{from: "(SELECT * FROM " + table + " WHERE namespace=? AND kind<>'hidden' UNION ALL" +
		" SELECT g.* FROM " + table + " g WHERE g.namespace='" + objects.Files + "' AND NOT EXISTS(SELECT 1 FROM " + table + " l WHERE l.namespace=? AND l.key=g.key)) o",
		where: []string{"1"}, args: []any{namespace, namespace}}
}

func (s *Store) selected(namespace string, options objects.ListOptions) (selection, error) {
	q := s.view(namespace)
	if _, err := objects.Key(namespace); err != nil {
		return q, err
	}
	if options.Limit < 1 || options.Limit > 1000 || options.Delimiter != "" && options.Delimiter != "/" {
		return q, fmt.Errorf("limit must be 1–1000 and delimiter empty or /: %w", objects.ErrInvalid)
	}
	q.grouped = options.Delimiter != ""
	switch options.Sort {
	case objects.ByKey, "":
		q.order = objects.Ascending
	case objects.BySize:
		q.column, q.order = "o.size", objects.Descending
	case objects.ByUpdated:
		q.column, q.order = "o.updated_at", objects.Descending
	default:
		return q, fmt.Errorf("sort must be key, size or updated: %w", objects.ErrInvalid)
	}
	switch options.Order {
	case "":
	case objects.Ascending, objects.Descending:
		q.order = options.Order
	default:
		return q, fmt.Errorf("order must be asc or desc: %w", objects.ErrInvalid)
	}
	// Grouping collapses the keys sharing a prefix, which only a walk in key
	// order can do in a single pass.
	if q.grouped && q.column != "" {
		return q, fmt.Errorf("a delimiter groups by key, and cannot be combined with another order: %w", objects.ErrInvalid)
	}
	if options.Prefix != "" {
		if _, err := objects.Key(options.Prefix); err != nil {
			return q, err
		}
		q.add("o.key>=? AND o.key<?", options.Prefix, prefixEnd(options.Prefix))
	}
	if !options.UpdatedAfter.IsZero() {
		q.add("o.updated_at>?", timestamp(options.UpdatedAfter))
	}
	if !options.UpdatedBefore.IsZero() {
		q.add("o.updated_at<?", timestamp(options.UpdatedBefore))
	}
	const labelled = "EXISTS(SELECT 1 FROM ordos_resource_labels m WHERE m.namespace=o.namespace AND m.key=o.key AND "
	if options.Text != "" {
		q.add("(instr(lower(o.key),lower(?))>0 OR "+labelled+"(instr(m.name,lower(?))>0 OR instr(lower(m.value),lower(?))>0)))", options.Text, options.Text, options.Text)
	}
	for _, conditions := range []struct {
		labels map[string]string
		prefix bool
	}{{options.Labels, false}, {options.LabelPrefixes, true}} {
		for _, name := range slices.Sorted(maps.Keys(conditions.labels)) {
			value := conditions.labels[name]
			if err := objects.CheckLabels(map[string]string{name: value}, 0); err != nil {
				return q, err
			}
			switch {
			case !conditions.prefix:
				q.add(labelled+"m.name=? AND m.value=?)", name, value)
			case value == "":
				q.add(labelled+"m.name=?)", name)
			default:
				q.add(labelled+"m.name=? AND m.value>=? AND m.value<?)", name, value, prefixEnd(value))
			}
		}
	}
	return q, nil
}

// next reads up to limit rows after a position.
func (q selection) next(ctx context.Context, tx *sql.Tx, after position, limit int) ([]record, error) {
	where, args := slices.Clone(q.where), slices.Clone(q.args)
	beyond := ">"
	if q.order == objects.Descending {
		beyond = "<"
	}
	switch {
	case after.After == "":
	case q.column == "o.size":
		where, args = append(where, "(o.size,o.key)"+beyond+"(?,?)"), append(args, after.Size, after.After)
	case q.column != "":
		where, args = append(where, "("+q.column+",o.key)"+beyond+"(?,?)"), append(args, after.Updated, after.After)
	case after.Group && q.order == objects.Ascending:
		where, args = append(where, "o.key>=?"), append(args, prefixEnd(after.After))
	default:
		// Walking down, everything outside a group is below its prefix.
		where, args = append(where, "o.key"+beyond+"?"), append(args, after.After)
	}
	order := "o.key " + q.order
	if q.column != "" {
		order = q.column + " " + q.order + "," + order
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM "+q.from+" WHERE "+strings.Join(where, " AND ")+" ORDER BY "+order+" LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []record
	for rows.Next() {
		entry, err := scan(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// List pages the objects of a namespace the binding shows.
func (s *Store) List(ctx context.Context, namespace string, options objects.ListOptions) (objects.Page, error) {
	page := objects.Page{Items: []objects.Object{}, Prefixes: []string{}}
	query, err := s.selected(namespace, options)
	if err != nil {
		return page, err
	}
	var at position
	if options.Cursor != "" && json.Unmarshal([]byte(options.Cursor), &at) != nil {
		return page, fmt.Errorf("invalid page: %w", objects.ErrInvalid)
	}
	err = s.observe(ctx, func(tx *sql.Tx) error {
		// A group takes one query, whatever the number of keys it collapses.
		batch := options.Limit + 1
		if query.grouped {
			batch = 1
		}
		for more := true; more; more = query.grouped {
			entries, err := query.next(ctx, tx, at, batch)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				break
			}
			for _, entry := range entries {
				if len(page.Items)+len(page.Prefixes) == options.Limit {
					encoded, err := json.Marshal(at)
					page.Next = string(encoded)
					return errors.Join(err, s.recordList(ctx, tx, namespace, options))
				}
				at = position{After: entry.Key, Size: entry.Size, Updated: timestamp(entry.UpdatedAt)}
				if query.grouped {
					if folder, _, grouped := strings.Cut(strings.TrimPrefix(entry.Key, options.Prefix), "/"); grouped {
						at = position{After: options.Prefix + folder + "/", Group: true}
						page.Prefixes = append(page.Prefixes, at.After)
						continue
					}
				}
				if entry.Labels, err = readLabels(ctx, tx, entry.Object); err != nil {
					return err
				}
				page.Items = append(page.Items, entry.Object)
			}
		}
		return s.recordList(ctx, tx, namespace, options)
	})
	if err != nil {
		return objects.Page{}, err
	}
	return page, nil
}

func (s *Store) recordList(ctx context.Context, tx *sql.Tx, namespace string, options objects.ListOptions) error {
	call := s.call(activity.List, activity.Retained, objects.Address{Namespace: namespace, Key: options.Prefix})
	call.Query = options.Text
	return s.activity.Record(ctx, tx, s.binding.Caller, call)
}

// SQLite's binary ordering makes this the exclusive bound of a UTF-8 prefix.
func prefixEnd(prefix string) string {
	bytes := []byte(prefix)
	bytes[len(bytes)-1]++
	return string(bytes)
}

// LayerRows selects one row per file the elements changed, for a summary of
// their layers: element, key, memories, files, hidden, stale and updated_at.
const LayerRows = "SELECT substr(o.namespace,length('element/')+1) AS element,o.key AS key,0 AS memories,o.kind<>'hidden' AS files,o.kind='hidden' AS hidden," + stale + " AS stale,o.updated_at AS updated_at" +
	" FROM " + table + " o WHERE o.namespace>='element/' AND o.namespace<'element0'"
