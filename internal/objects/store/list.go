package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/objects"
)

// cursor binds the listing position to its scope, filters and ordering.
type cursor struct {
	Namespace    string
	Prefix       string
	Delimiter    string
	After        string
	Group        bool
	Sort         string
	Order        string
	Size         int64
	Metadata     map[string]string
	MetaPrefixes map[string]string
}

// metaFilter is one label condition of a listing: an exact value, or a value
// prefix. Both are ranges of the (namespace, name, value) index.
type metaFilter struct {
	name   string
	value  string
	prefix bool
}

// metaFilters orders a request's label conditions by name so one request
// always produces the same statement text, exact conditions before prefixes.
func metaFilters(options objects.ListOptions) []metaFilter {
	filters := make([]metaFilter, 0, len(options.Metadata)+len(options.MetaPrefixes))
	for name, value := range options.Metadata {
		filters = append(filters, metaFilter{name: name, value: value})
	}
	for name, value := range options.MetaPrefixes {
		filters = append(filters, metaFilter{name: name, value: value, prefix: true})
	}
	slices.SortFunc(filters, func(a, b metaFilter) int {
		if a.prefix != b.prefix {
			if a.prefix {
				return 1
			}
			return -1
		}
		return strings.Compare(a.name+"\x00"+a.value, b.name+"\x00"+b.value)
	})
	return filters
}

// clause filters labels by exact value or prefix; an empty prefix matches any value.
func (f metaFilter) clause() string {
	condition := " AND m.value=?"
	switch {
	case f.prefix && f.value == "":
		condition = ""
	case f.prefix:
		condition = " AND m.value>=? AND m.value<?"
	}
	return " AND EXISTS(SELECT 1 FROM ordos_resource_object_metadata m WHERE m.namespace=o.namespace AND m.key=o.key AND m.name=?" + condition + ")"
}

func (f metaFilter) args() []any {
	switch {
	case f.prefix && f.value == "":
		return []any{f.name}
	case f.prefix:
		return []any{f.name, f.value, prefixEnd(f.value)}
	}
	return []any{f.name, f.value}
}

func (s *Store) List(ctx context.Context, namespace string, options objects.ListOptions) (objects.Page, error) {
	page := objects.Page{Items: []objects.Object{}, Prefixes: []string{}}
	if _, err := objects.Key(namespace); err != nil {
		return page, err
	}
	if options.Prefix != "" {
		if _, err := objects.Key(options.Prefix); err != nil {
			return page, err
		}
	}
	if options.Limit < 1 || options.Limit > 1000 || (options.Delimiter != "" && options.Delimiter != "/") {
		return page, fmt.Errorf("limit must be 1–1000 and delimiter empty or /: %w", objects.ErrInvalid)
	}
	sorting, order := options.Sort, options.Order
	if sorting == "" {
		sorting = objects.ByKey
	}
	if order == "" {
		order = objects.Ascending
	}
	if sorting != objects.ByKey && sorting != objects.BySize {
		return page, fmt.Errorf("sort must be key or size: %w", objects.ErrInvalid)
	}
	if order != objects.Ascending && order != objects.Descending {
		return page, fmt.Errorf("order must be asc or desc: %w", objects.ErrInvalid)
	}
	// Grouping collapses the keys sharing a prefix into one entry, which only
	// a key-ordered walk can do in a single pass: sizes say nothing about
	// where a group starts or ends, and a group has no size of its own.
	if sorting == objects.BySize && options.Delimiter != "" {
		return page, fmt.Errorf("size ordering lists keys individually and cannot be combined with a delimiter: %w", objects.ErrInvalid)
	}
	filters := metaFilters(options)
	for _, filter := range filters {
		if _, err := objects.MetaName(filter.name); err != nil {
			return page, err
		}
		if _, err := objects.MetaValue(filter.value); err != nil {
			return page, err
		}
	}
	position := cursor{Namespace: namespace, Prefix: options.Prefix, Delimiter: options.Delimiter, Sort: sorting, Order: order, Metadata: options.Metadata, MetaPrefixes: options.MetaPrefixes}
	if options.Cursor != "" {
		if len(options.Cursor) > 11000 {
			return page, fmt.Errorf("invalid listing cursor: %w", objects.ErrInvalid)
		}
		data, err := base64.RawURLEncoding.DecodeString(options.Cursor)
		if err != nil || len(data) > 8192 {
			return page, fmt.Errorf("invalid listing cursor: %w", objects.ErrInvalid)
		}
		if err := json.Unmarshal(data, &position); err != nil || position.Namespace != namespace || position.Prefix != options.Prefix || position.Delimiter != options.Delimiter || position.Sort != sorting || position.Order != order || !strings.HasPrefix(position.After, options.Prefix) ||
			!maps.Equal(position.Metadata, options.Metadata) || !maps.Equal(position.MetaPrefixes, options.MetaPrefixes) {
			return page, fmt.Errorf("cursor does not match listing: %w", objects.ErrInvalid)
		}
		if _, err := objects.Key(position.After); err != nil {
			return page, fmt.Errorf("invalid cursor position: %w", objects.ErrInvalid)
		}
		if position.Size < 0 {
			return page, fmt.Errorf("invalid cursor position: %w", objects.ErrInvalid)
		}
		if position.Group && (options.Delimiter != "/" || !strings.HasSuffix(position.After, "/")) {
			return page, fmt.Errorf("invalid cursor group: %w", objects.ErrInvalid)
		}
	}
	// Both values are checked against a closed set above, which is what makes
	// them safe to place in the statement text.
	ordering := "key " + order
	if sorting == objects.BySize {
		ordering = "size " + order + ", " + ordering
	}
	beyond := ">"
	if order == objects.Descending {
		beyond = "<"
	}
	// The label conditions are the same in both branches: they restrict which
	// objects the walk sees, leaving the ordering and the grouping alone.
	labelled, labelArgs := "", []any{}
	for _, filter := range filters {
		labelled += filter.clause()
		labelArgs = append(labelArgs, filter.args()...)
	}
	walk := func(tx *sql.Tx) error {
		if options.Delimiter == "" {
			query := "SELECT " + columns + " FROM ordos_resource_objects o WHERE namespace=? AND key>=?" + labelled
			args := append([]any{namespace, options.Prefix}, labelArgs...)
			if options.Prefix != "" {
				query += " AND key<?"
				args = append(args, prefixEnd(options.Prefix))
			}
			if position.After != "" {
				if sorting == objects.BySize {
					query += " AND (size, key) " + beyond + " (?, ?)"
					args = append(args, position.Size, position.After)
				} else {
					query += " AND key " + beyond + " ?"
					args = append(args, position.After)
				}
			}
			args = append(args, options.Limit+1)
			rows, err := tx.QueryContext(ctx, query+" ORDER BY "+ordering+" LIMIT ?", args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				entry, err := scan(rows)
				if err != nil {
					return err
				}
				if len(page.Items) == options.Limit {
					data, err := json.Marshal(position)
					if err != nil {
						return err
					}
					page.Next = base64.RawURLEncoding.EncodeToString(data)
					return nil
				}
				page.Items = append(page.Items, entry.Object)
				position.After, position.Size = entry.Key, entry.Size
			}
			return rows.Err()
		}
		for count := 0; ; count++ {
			query := "SELECT " + columns + " FROM ordos_resource_objects o WHERE namespace = ? AND key >= ?" + labelled
			args := append([]any{namespace, options.Prefix}, labelArgs...)
			if options.Prefix != "" {
				query += " AND key < ?"
				args = append(args, prefixEnd(options.Prefix))
			}
			if position.After != "" {
				switch {
				case order == objects.Descending:
					// Walking down, one bound serves both cases: the next
					// key is below the key just reported, and below a
					// group's prefix lies everything outside that group,
					// which the walk has just finished collapsing.
					query += " AND key < ?"
					args = append(args, position.After)
				case position.Group:
					query += " AND key >= ?"
					args = append(args, prefixEnd(position.After))
				default:
					query += " AND key > ?"
					args = append(args, position.After)
				}
			}
			entry, err := scan(tx.QueryRowContext(ctx, query+" ORDER BY "+ordering+" LIMIT 1", args...))
			if errors.Is(err, objects.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if count == options.Limit {
				data, err := json.Marshal(position)
				if err != nil {
					return err
				}
				page.Next = base64.RawURLEncoding.EncodeToString(data)
				return nil
			}
			position.After, position.Group, position.Size = entry.Key, false, entry.Size
			if options.Delimiter == "/" {
				if slash := strings.IndexByte(strings.TrimPrefix(entry.Key, options.Prefix), '/'); slash >= 0 {
					position.After = entry.Key[:len(options.Prefix)+slash+1]
					position.Group = true
					page.Prefixes = append(page.Prefixes, position.After)
					continue
				}
			}
			page.Items = append(page.Items, entry.Object)
		}
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		if err := walk(tx); err != nil || !options.IncludeMetadata {
			return err
		}
		// Labels and object revisions come from the same database snapshot.
		return attachMetadata(ctx, tx, namespace, page.Items)
	})
	if err == nil && s.runID != "" {
		err = s.database.Write(ctx, func(tx *sql.Tx) error {
			return s.audit(ctx, tx, journal{operation: "list", address: objects.Address{Namespace: namespace, Key: options.Prefix}})
		})
	}
	return page, err
}

// attachMetadata fills a page's labels in one query over the keys it reported,
// rather than one query per row.
func attachMetadata(ctx context.Context, tx *sql.Tx, namespace string, items []objects.Object) error {
	if len(items) == 0 {
		return nil
	}
	args := make([]any, 0, len(items)+1)
	args = append(args, namespace)
	for i := range items {
		args = append(args, items[i].Key)
	}
	query := "SELECT key, name, value FROM ordos_resource_object_metadata WHERE namespace = ? AND key IN (?" + strings.Repeat(",?", len(items)-1) + ")"
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	collected := map[string]map[string]string{}
	for rows.Next() {
		var key, name, value string
		if err := rows.Scan(&key, &name, &value); err != nil {
			return err
		}
		if collected[key] == nil {
			collected[key] = map[string]string{}
		}
		collected[key][name] = value
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range items {
		items[i].Metadata = collected[items[i].Key]
	}
	return nil
}

// SQLite's binary ordering makes this the exclusive bound of a UTF-8 prefix.
func prefixEnd(prefix string) string {
	bytes := []byte(prefix)
	bytes[len(bytes)-1]++
	return string(bytes)
}
