package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

const (
	// DraftPresenceExpiry ends the presence of a tab without a signal. The
	// interface signals every 30 seconds, so one missed signal is tolerated.
	DraftPresenceExpiry = 75 * time.Second
	// MaxDraftPresenceTabs bounds the memory one server spends on presence.
	MaxDraftPresenceTabs = 256
)

// DraftPresenceSignal reports that one interface tab works on a draft.
type DraftPresenceSignal struct {
	Tab  string `json:"tab" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$" doc:"Identifier the interface generates for one tab, such as a UUID. Letters, digits, underscores and hyphens."`
	Open string `json:"open,omitempty" maxLength:"200" pattern:"^[^\\x00-\\x1f\\x7f-\\x9f]*$" doc:"What the tab shows, such as workflow:build or triggers. Text chosen by the interface, without control characters."`
}

// DraftPresence lists the active tabs of one identity.
type DraftPresence struct {
	Identity   string             `json:"identity" doc:"Identity that signalled, in the form of a draft revision's author."`
	LastSeenAt time.Time          `json:"lastSeenAt" doc:"Latest signal among its tabs."`
	Tabs       []DraftPresenceTab `json:"tabs" doc:"Active tabs in identifier order."`
}

// DraftPresenceTab is one tab's latest signal.
type DraftPresenceTab struct {
	Tab        string    `json:"tab"`
	Open       string    `json:"open,omitempty"`
	LastSeenAt time.Time `json:"lastSeenAt"`
}

type DraftPresenceList struct {
	Items []DraftPresence `json:"items" doc:"Identities in order, each with its active tabs."`
}

type draftPresenceInput struct {
	ID   string `path:"id"`
	Body DraftPresenceSignal
}
type draftPresenceListInput struct {
	ID string `path:"id"`
}
type draftPresenceOutput struct{ Body DraftPresenceList }

// draftPresence keeps, in memory, the latest signal of each tab working on a
// draft. A tab is keyed by its identity, so one identity cannot replace
// another's tab, and works on one draft at a time. Expired tabs are dropped on
// each access; a new tab arriving while the bound is reached replaces the tab
// with the oldest signal.
type draftPresence struct {
	mu   sync.Mutex
	tabs map[presenceTab]presenceSignal
}

type presenceTab struct{ identity, tab string }

type presenceSignal struct {
	draft string
	open  string
	at    time.Time
}

func newDraftPresence() *draftPresence {
	return &draftPresence{tabs: make(map[presenceTab]presenceSignal)}
}

func (p *draftPresence) signal(draft, identity, tab, open string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire(now)
	key := presenceTab{identity, tab}
	if _, known := p.tabs[key]; !known && len(p.tabs) >= MaxDraftPresenceTabs {
		var oldest presenceTab
		var oldestAt time.Time
		for candidate, signal := range p.tabs {
			if oldestAt.IsZero() || signal.at.Before(oldestAt) {
				oldest, oldestAt = candidate, signal.at
			}
		}
		delete(p.tabs, oldest)
	}
	p.tabs[key] = presenceSignal{draft: draft, open: open, at: now}
}

// list returns the tabs working on draft.
func (p *draftPresence) list(draft string, now time.Time) []DraftPresence {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire(now)
	byIdentity := make(map[string]*DraftPresence)
	for key, signal := range p.tabs {
		if signal.draft != draft {
			continue
		}
		presence := byIdentity[key.identity]
		if presence == nil {
			presence = &DraftPresence{Identity: key.identity}
			byIdentity[key.identity] = presence
		}
		presence.Tabs = append(presence.Tabs, DraftPresenceTab{Tab: key.tab, Open: signal.open, LastSeenAt: signal.at})
		if signal.at.After(presence.LastSeenAt) {
			presence.LastSeenAt = signal.at
		}
	}
	listed := make([]DraftPresence, 0, len(byIdentity))
	for _, presence := range byIdentity {
		slices.SortFunc(presence.Tabs, func(a, b DraftPresenceTab) int { return cmp.Compare(a.Tab, b.Tab) })
		listed = append(listed, *presence)
	}
	slices.SortFunc(listed, func(a, b DraftPresence) int { return cmp.Compare(a.Identity, b.Identity) })
	return listed
}

// expire drops tabs whose latest signal is DraftPresenceExpiry old or older.
func (p *draftPresence) expire(now time.Time) {
	for key, signal := range p.tabs {
		if now.Sub(signal.at) >= DraftPresenceExpiry {
			delete(p.tabs, key)
		}
	}
}

func (s *Server) mountDraftPresence(group huma.API) {
	mountHolding(group, access.DefinitionsDraftsUpdate, huma.Operation{OperationID: "signal-definitions-draft-presence", Summary: "Signal that a tab works on a draft",
		Description: "Record or refresh the caller's tab, the draft it works on and what it shows. A tab works on one draft at a time; without a signal for 75 seconds it is no longer listed. The server keeps presence in memory only.",
		Method:      http.MethodPut, Path: "/definitions/drafts/{id}/presence", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4 << 10, Metadata: auditedAs(unaudited), Errors: refusals}, s.signalDraftPresence)
	mount(group, access.DefinitionsDraftsGet, huma.Operation{OperationID: "list-definitions-draft-presence", Summary: "List the tabs working on a draft",
		Description: "Group the tabs that signalled on this draft within the last 75 seconds by identity, the caller's included.",
		Method:      http.MethodGet, Path: "/definitions/drafts/{id}/presence", Metadata: auditedAs(unaudited), Errors: refusals}, s.listDraftPresence)
}

func (s *Server) signalDraftPresence(ctx context.Context, in *draftPresenceInput) (*struct{}, error) {
	if _, err := s.opts.DefinitionsDrafts.GetDraft(ctx, in.ID); err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the draft", err)
	}
	caller, _ := CallerOf(ctx)
	s.presence.signal(in.ID, caller.ID, in.Body.Tab, in.Body.Open, s.opts.Now())
	return nil, nil
}

func (s *Server) listDraftPresence(ctx context.Context, in *draftPresenceListInput) (*draftPresenceOutput, error) {
	return &draftPresenceOutput{Body: DraftPresenceList{Items: s.presence.list(in.ID, s.opts.Now())}}, nil
}
