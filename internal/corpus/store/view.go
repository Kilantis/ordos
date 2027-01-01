package store

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/entrykey"
	"code.kilantis.com/ordos/internal/corpus/index"
	"code.kilantis.com/ordos/internal/workflow"
)

// View selects the entries of one collection a caller reads or writes.
type View struct {
	Collection corpus.Collection
	// Element names the layer, as type/id. Empty selects the global entries.
	Element string
	// Overlay adds the global entries the layer does not change, and leaves out
	// what a job must not see: it is the view of the element's jobs.
	Overlay bool
	// Layers selects every element's layer, narrowed by ElementType and
	// ElementState. Trial layers require an explicit trial element type.
	Layers       bool
	ElementType  string
	ElementState string
	// Prefixes keeps the keys that start with one of them. Nil keeps every
	// key, an empty list none.
	Prefixes []string
}

// Filter narrows a view for one request.
type Filter struct {
	Prefix        string
	UpdatedAfter  time.Time
	UpdatedBefore time.Time
	// States defaults to every state but deleted.
	States     []corpus.State
	IndexState string
	Languages  []string
	Sources    []string
}

// Covers reports whether the view's prefixes include a key.
func (v View) Covers(key string) bool {
	return v.Prefixes == nil || slices.ContainsFunc(v.Prefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
}

// condition builds an SQL condition from fragments and their arguments.
type condition struct {
	parts []string
	args  []any
}

func (c *condition) add(part string, args ...any) {
	c.parts, c.args = append(c.parts, part), append(c.args, args...)
}

func (c *condition) in(column string, values []string) {
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	c.add(column+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(values)), ",")+")", args...)
}

// startsWith uses the key's index: keys are ASCII, so incrementing the last
// byte of a prefix bounds its range.
func (c *condition) startsWith(prefixes []string) {
	var ranges []string
	for _, prefix := range prefixes {
		if prefix == "" {
			return
		}
	}
	var args []any
	for _, prefix := range prefixes {
		end := []byte(prefix)
		end[len(end)-1]++
		ranges = append(ranges, "(d.key>=? AND d.key<?)")
		args = append(args, prefix, string(end))
	}
	if len(ranges) == 0 {
		ranges = []string{"0"}
	}
	c.add("("+strings.Join(ranges, " OR ")+")", args...)
}

func (c *condition) sql() string { return "(" + strings.Join(c.parts, " AND ") + ")" }

// maxSources stays below SQLite's limits on expressions and arguments.
const maxSources = 256

func (s *Store) viewed(view View) (condition, error) {
	var c condition
	if err := corpus.CheckElement(view.Element); err != nil {
		return c, err
	}
	if len(view.Prefixes) > entrykey.MaxPrefixes {
		return c, &corpus.ValidationError{Field: "prefix", Problem: fmt.Sprintf("must contain at most %d prefixes", entrykey.MaxPrefixes)}
	}
	for _, prefix := range view.Prefixes {
		if err := corpus.CheckPrefix(prefix); err != nil {
			return c, err
		}
	}
	c.add("d.collection=?", string(view.Collection))
	switch {
	case view.Layers:
		c.add("d.element<>''")
		if view.ElementType == "" {
			c.add("d.element NOT GLOB '" + workflow.TrialElementType + "/*'")
		} else {
			if err := corpus.CheckElement(view.ElementType + "/x"); err != nil {
				return c, err
			}
			// '0' follows '/', which ends the type.
			c.add("d.element>=? AND d.element<?", view.ElementType+"/", view.ElementType+"0")
		}
		if view.ElementState != "" {
			c.add(s.elementState("d.element"), view.ElementState)
		}
	case view.Overlay && view.Element != "":
		c.add("d.state='active' AND (d.element=? OR d.element='' AND NOT EXISTS(SELECT 1 FROM "+table+" o"+
			" WHERE o.collection=d.collection AND o.element=? AND o.key=d.key AND o.state<>'deleted'))", view.Element, view.Element)
	default:
		c.add("d.element=?", view.Element)
		if view.Overlay {
			c.add("d.state='active'")
		}
	}
	if view.Prefixes != nil {
		c.startsWith(view.Prefixes)
	}
	return c, nil
}

func (s *Store) filtered(view View, filter Filter) (condition, error) {
	c, err := s.viewed(view)
	if err != nil {
		return c, err
	}
	if err := corpus.CheckPrefix(filter.Prefix); err != nil {
		return c, err
	}
	c.startsWith([]string{filter.Prefix})
	if !filter.UpdatedAfter.IsZero() {
		c.add("d.updated_at>?", timestamp(filter.UpdatedAfter))
	}
	if !filter.UpdatedBefore.IsZero() {
		c.add("d.updated_at<?", timestamp(filter.UpdatedBefore))
	}
	if len(filter.States) == 0 {
		c.add("d.state<>'deleted'")
	} else {
		states := make([]string, len(filter.States))
		for i, state := range filter.States {
			if !slices.Contains([]corpus.State{corpus.Active, corpus.Excluded, corpus.Hidden, corpus.Deleted}, state) {
				return c, &corpus.ValidationError{Field: "state", Problem: "must be active, excluded, hidden or deleted"}
			}
			states[i] = string(state)
		}
		c.in("d.state", states)
	}
	if filter.IndexState != "" {
		c.add(index.State+"=?", filter.IndexState)
	}
	if len(filter.Languages) > 0 {
		languages, err := corpus.NormalizeLanguages(filter.Languages)
		if err != nil {
			return c, err
		}
		c.in("d.language", languages)
	}
	if len(filter.Sources) > maxSources {
		return c, &corpus.ValidationError{Field: "source", Problem: fmt.Sprintf("must contain at most %d names", maxSources)}
	}
	if len(filter.Sources) > 0 {
		c.in("d.source_name", filter.Sources)
	}
	return c, nil
}

// LayerRows selects one row per memory the elements changed, for a summary of
// their layers: element, key, memories, files, hidden, stale and updated_at.
const LayerRows = "SELECT d.element AS element,d.key AS key,d.state<>'hidden' AS memories,0 AS files,d.state='hidden' AS hidden," + stale + " AS stale,d.updated_at AS updated_at" +
	" FROM " + table + " d WHERE d.collection='memory' AND d.element<>'' AND d.state<>'deleted'"
