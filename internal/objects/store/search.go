package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"

	"code.kilantis.com/ordos/internal/objects"
)

type searchCursor struct {
	Query     objects.SearchQuery
	Namespace string
	Key       string
}

// SearchAcrossScopes pages current objects in namespace/key order.
func (s *Store) SearchAcrossScopes(ctx context.Context, q objects.SearchQuery) (objects.SearchPage, error) {
	page := objects.SearchPage{Items: []objects.Object{}}
	if q.Limit < 1 || q.Limit > 1000 {
		return page, objects.ErrInvalid
	}
	if q.Prefix != "" {
		if _, err := objects.Key(q.Prefix); err != nil {
			return page, err
		}
	}
	for _, value := range []string{q.ElementType, q.ElementID, q.RunID, q.WorkflowID} {
		if value != "" {
			if _, err := objects.Key(value); err != nil {
				return page, objects.ErrInvalid
			}
		}
	}
	if q.ElementID != "" && q.ElementType == "" {
		return page, objects.ErrInvalid
	}
	if (q.ElementType != "" || q.ElementID != "") && (q.Scope != "" && q.Scope != objects.Element) {
		return page, objects.ErrInvalid
	}
	// Output namespaces contain job IDs; their run cannot be resolved by this catalog.
	if q.RunID != "" && q.Scope != "" && q.Scope != objects.Run && q.Scope != objects.Input && q.Scope != objects.Assets {
		return page, objects.ErrInvalid
	}
	if q.RunID != "" && (q.ElementType != "" || q.ElementID != "") {
		return page, objects.ErrInvalid
	}
	if q.WorkflowID != "" && ((q.Scope != "" && q.Scope != objects.Workflow) || q.RunID != "" || q.ElementType != "" || q.ElementID != "") {
		return page, objects.ErrInvalid
	}
	bound := q
	bound.Cursor = ""
	bound.Limit = 0
	position := searchCursor{Query: bound}
	if q.Cursor != "" {
		if len(q.Cursor) > 16384 {
			return page, objects.ErrInvalid
		}
		data, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		if err != nil || json.Unmarshal(data, &position) != nil || position.Query != bound {
			return page, objects.ErrInvalid
		}
	}
	where := []string{"1=1"}
	args := []any{}
	switch q.Scope {
	case "":
	case objects.Project:
		where = append(where, "namespace='project'")
	case objects.Element:
		where = append(where, "namespace GLOB 'element/*'")
	case objects.Run:
		where = append(where, "namespace GLOB 'run/*/storage'")
	case objects.Input:
		where = append(where, "(namespace GLOB 'input/*' OR namespace GLOB 'run/*/input' OR namespace GLOB 'run/*/input/*')")
	case objects.Output:
		where = append(where, "namespace GLOB 'output/*'")
	case objects.Workflow:
		where = append(where, "namespace GLOB 'workflow/*/storage'")
	case objects.Assets:
		// Without a run, the shared collection; with one, the copy older runs
		// kept of it.
		if q.RunID == "" {
			where = append(where, "namespace='assets'")
		} else {
			where = append(where, "namespace GLOB 'run/*/assets'")
		}
	default:
		return page, objects.ErrInvalid
	}
	if q.ElementType != "" {
		ns := "element/" + url.PathEscape(q.ElementType) + "/"
		if q.ElementID != "" {
			where = append(where, "namespace=?")
			args = append(args, ns+url.PathEscape(q.ElementID))
		} else {
			where = append(where, "namespace>=? AND namespace<?")
			args = append(args, ns, prefixEnd(ns))
		}
	}
	if q.RunID != "" {
		ns := "run/" + url.PathEscape(q.RunID) + "/"
		where = append(where, "namespace>=? AND namespace<?")
		args = append(args, ns, prefixEnd(ns))
	}
	if q.WorkflowID != "" {
		where = append(where, "namespace=?")
		args = append(args, "workflow/"+url.PathEscape(q.WorkflowID)+"/storage")
	}
	if q.Text != "" {
		where = append(where, "instr(lower(key),lower(?))>0")
		args = append(args, q.Text)
	}
	if q.Prefix != "" {
		where = append(where, "key>=? AND key<?")
		args = append(args, q.Prefix, prefixEnd(q.Prefix))
	}
	if q.Cursor != "" {
		where = append(where, "(namespace,key)>(?,?)")
		args = append(args, position.Namespace, position.Key)
	}
	args = append(args, q.Limit+1)
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM ordos_resource_objects WHERE "+strings.Join(where, " AND ")+" ORDER BY namespace,key LIMIT ?", args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			entry, err := scan(rows)
			if err != nil {
				rows.Close()
				return err
			}
			if len(page.Items) == q.Limit {
				data, err := json.Marshal(position)
				if err != nil {
					rows.Close()
					return err
				}
				page.Next = base64.RawURLEncoding.EncodeToString(data)
				break
			}
			page.Items = append(page.Items, entry.Object)
			position.Namespace, position.Key = entry.Namespace, entry.Key
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for start := 0; start < len(page.Items); {
			end := start + 1
			for end < len(page.Items) && page.Items[end].Namespace == page.Items[start].Namespace {
				end++
			}
			if err := attachMetadata(ctx, tx, page.Items[start].Namespace, page.Items[start:end]); err != nil {
				return err
			}
			start = end
		}
		return nil
	})
	return page, err
}
