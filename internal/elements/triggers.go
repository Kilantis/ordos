package elements

import "time"

// On names the condition of an entries trigger.
type On string

const (
	// AllDone fires when every selected entry with a state is settled, at
	// least one being selected, and fires again after a reopen and a new
	// settlement.
	AllDone On = "all-done"
	// AnyFailed fires when a selected entry becomes failed.
	AnyFailed On = "any-failed"
	// Changed fires at each change of a selected entry: its creation, a
	// change of its fields, its deletion, an approval or a refusal.
	Changed On = "changed"
)

// Trigger is a published entries trigger with the workflows subscribing to
// it. It selects the entries of one section, or one entry by key, of the
// elements of one type.
type Trigger struct {
	// Endpoint is the ID of the trigger definition declaring it.
	Endpoint    string
	Name        string
	ElementType string
	Section     string
	Entry       string
	On          On
	Subscribers []Subscriber
}

// Subscriber is a workflow a trigger starts, with its optional starting step.
type Subscriber struct {
	Workflow, Step string
}

// Selects reports whether t selects entry, regardless of its state.
func (t Trigger) Selects(entry Entry) bool {
	if t.Entry != "" {
		return entry.Key == t.Entry
	}
	return entry.Section == t.Section
}

// Selected returns the entries t selects that have a state.
func (t Trigger) Selected(entries []Entry) []Entry {
	selected := []Entry{}
	for _, entry := range entries {
		if entry.State != "" && t.Selects(entry) {
			selected = append(selected, entry)
		}
	}
	return selected
}

// Watches reports whether t selects the entry changing from previous to
// next, nil when absent, before or after the change.
func (t Trigger) Watches(previous, next *Entry) bool {
	return previous != nil && t.Selects(*previous) || next != nil && t.Selects(*next)
}

// Fires reports whether changing one entry from previous to next fires t.
// Either version is nil if the entry was absent. Before and after contain
// all entries of the element on either side of the change.
func (t Trigger) Fires(before, after []Entry, previous, next *Entry) bool {
	if !t.Watches(previous, next) {
		return false
	}
	switch t.On {
	case AllDone:
		return !allSettled(t.Selected(before)) && allSettled(t.Selected(after))
	case AnyFailed:
		failed := func(entry *Entry) bool { return entry != nil && t.Selects(*entry) && entry.State == EntryFailed }
		return failed(next) && !failed(previous)
	case Changed:
		return true
	}
	return false
}

func allSettled(entries []Entry) bool {
	for _, entry := range entries {
		if !entry.State.Settled() {
			return false
		}
	}
	return len(entries) > 0
}

// TriggerEvent is the input an entries trigger gives the runs it starts.
type TriggerEvent struct {
	Element struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"element"`
	// Trigger and On name the trigger and its condition; absent from the
	// change an entries trigger definition receives.
	Trigger string `json:"trigger,omitempty"`
	On      On     `json:"on,omitempty"`
	// Action is the kind of change: created, updated, deleted, approved or
	// refused.
	Action EntryAction `json:"action"`
	// Entry is the changed entry before and after the change; nil when it
	// did not exist before or no longer exists.
	Entry struct {
		Key    string `json:"key"`
		Before *Entry `json:"before"`
		After  *Entry `json:"after"`
	} `json:"entry"`
	Author Author `json:"author"`
	// Comment is the comment of an approval or refusal.
	Comment string    `json:"comment,omitempty"`
	At      time.Time `json:"at"`
	// Entries are the selected entries with a state, after the change;
	// absent from the change an entries trigger definition receives.
	Entries []Entry `json:"entries,omitzero"`
}
