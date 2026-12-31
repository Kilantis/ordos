// Package elements holds the record of each element: its title, link, open or
// closed status and status history, and its entries, the lines of its
// tracking. Runs create and reopen records; jobs and people change them.
package elements

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Status is whether an element is open or closed.
type Status string

const (
	Open   Status = "open"
	Closed Status = "closed"
)

// Author identifies who made a change: a job of a run, a person, or ordos
// itself.
type Author struct {
	Kind     string `json:"kind" enum:"run,person,ordos"`
	Run      string `json:"run,omitempty" doc:"For a run: its ID."`
	Workflow string `json:"workflow,omitempty" doc:"For a run: its workflow."`
	Job      string `json:"job,omitempty" doc:"For a run: the job that made the change."`
	ID       string `json:"id,omitempty" doc:"For a person: the identity."`
	Name     string `json:"name,omitempty" doc:"For a person: the display name, when known."`
}

// RunAuthor names a job of a run, or the run itself when job is empty.
func RunAuthor(run, workflow, job string) Author {
	return Author{Kind: "run", Run: run, Workflow: workflow, Job: job}
}

// PersonAuthor names a signed-in person or service account.
func PersonAuthor(id string) Author { return Author{Kind: "person", ID: id} }

// OrdosAuthor names ordos, such as a migration.
func OrdosAuthor() Author { return Author{Kind: "ordos"} }

// Record is an element's own state, independent of its runs.
type Record struct {
	Type, ID        string
	Title, Link     string
	Status          Status
	StatusChangedAt time.Time
	StatusBy        Author
	StatusNote      string
	CreatedAt       time.Time
	// Arms are the arms it drew, by experiment.
	Arms map[string]string
}

// StatusChange is one entry of an element's status history.
type StatusChange struct {
	At     time.Time `json:"at"`
	Status Status    `json:"status" enum:"open,closed"`
	Author Author    `json:"author"`
	Note   string    `json:"note,omitempty"`
}

// EntryState is the state of an entry that has one.
type EntryState string

const (
	EntryOpen      EntryState = "open"
	EntryDone      EntryState = "done"
	EntryFailed    EntryState = "failed"
	EntryCancelled EntryState = "cancelled"
)

// Settled reports a state no longer awaiting anyone: done, failed or cancelled.
func (s EntryState) Settled() bool {
	return s == EntryDone || s == EntryFailed || s == EntryCancelled
}

// Actor is who must act on an open entry.
type Actor string

const (
	Person Actor = "person"
	Ordos  Actor = "ordos"
)

// Entry is one line of an element's tracking.
type Entry struct {
	Key       string     `json:"key" doc:"Unique within the element; never displayed."`
	Title     string     `json:"title"`
	Section   string     `json:"section,omitempty" doc:"Section key; entries without one, or in a section the element type does not declare, appear under Other."`
	State     EntryState `json:"state,omitempty" enum:"open,done,failed,cancelled" doc:"Absent for plain information."`
	Who       Actor      `json:"who,omitempty" enum:"person,ordos" doc:"Who must act on an open entry."`
	Link      string     `json:"link,omitempty" doc:"http or https address opened from the title."`
	Detail    string     `json:"detail,omitempty" doc:"Short text shown beside the title."`
	UpdatedAt time.Time  `json:"updatedAt"`
	UpdatedBy Author     `json:"updatedBy"`
}

// Version identifies the entry a person reviewed, including its author and update time.
func (e Entry) Version() string {
	data, err := json.Marshal(e)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// AwaitsPerson reports an open entry a person must act on.
func (e Entry) AwaitsPerson() bool { return e.State == EntryOpen && e.Who == Person }

// EntryWrite names the fields a put sets. A nil field is left as it is; an
// empty value clears it. A new entry requires a title.
type EntryWrite struct {
	Title, Section, State, Who, Link, Detail *string
}

// EntryAction names what a change did to an entry.
type EntryAction string

const (
	EntryCreated  EntryAction = "created"
	EntryUpdated  EntryAction = "updated"
	EntryDeleted  EntryAction = "deleted"
	EntryApproved EntryAction = "approved"
	EntryRefused  EntryAction = "refused"
)

// EntryChange is one change of an entry's history. Changes maps each changed
// field to its previous and new value, null when absent.
type EntryChange struct {
	At      time.Time             `json:"at"`
	Author  Author                `json:"author"`
	Action  EntryAction           `json:"action" enum:"created,updated,deleted,approved,refused"`
	Changes map[string][2]*string `json:"changes" doc:"Changed fields, each as [previous, new]; null for an absent value."`
	Comment string                `json:"comment,omitempty" doc:"The comment of an approval or refusal."`
}

// Limits on what people and jobs write. They keep the tracking readable and
// bound the size of an element's page.
const (
	MaxKeyBytes    = 120
	MaxTitleChars  = 300
	MaxDetailChars = 500
	MaxNoteChars   = 500
	MaxLinkBytes   = 2048
	// MaxEntries bounds the entries of one element.
	MaxEntries = 1000
)

var (
	ErrNotFound      = errors.New("element not found")
	ErrEntryNotFound = errors.New("entry not found")
	// ErrNotAwaitingPerson refuses a decision on an entry that is not open
	// or does not await a person.
	ErrNotAwaitingPerson = errors.New("only an open entry awaiting a person can be approved or refused")
	ErrEntryChanged      = errors.New("the entry changed, review it again before deciding")
	// ErrTooManyEntries refuses a new entry beyond MaxEntries.
	ErrTooManyEntries = fmt.Errorf("an element holds at most %d entries", MaxEntries)
)

// InvalidError refuses a value a caller supplied.
type InvalidError struct {
	Field, Problem string
}

func (e *InvalidError) Error() string { return e.Field + ": " + e.Problem }

func invalid(field, problem string) error { return &InvalidError{Field: field, Problem: problem} }

// ValidKey reports a key of lowercase letters, digits and single hyphens,
// without a leading or trailing hyphen, of at most MaxKeyBytes.
func ValidKey(key string) bool {
	if key == "" || len(key) > MaxKeyBytes || key[0] == '-' || key[len(key)-1] == '-' || strings.Contains(key, "--") {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// CheckKey refuses an invalid key, naming field.
func CheckKey(field, key string) error {
	if !ValidKey(key) {
		return invalid(field, fmt.Sprintf("use lowercase letters, digits and single hyphens, at most %d characters, without a leading or trailing hyphen", MaxKeyBytes))
	}
	return nil
}

// CheckLink refuses a link other than an absolute http or https address.
// Empty clears a link.
func CheckLink(field, link string) error {
	if link == "" {
		return nil
	}
	if len(link) > MaxLinkBytes {
		return invalid(field, fmt.Sprintf("at most %d bytes", MaxLinkBytes))
	}
	parsed, err := url.Parse(link)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.ContainsFunc(link, unicode.IsSpace) {
		return invalid(field, "an http or https address")
	}
	return nil
}

// CheckText refuses text longer than limit characters, with control
// characters, or with surrounding spaces.
func CheckText(field, text string, limit int) error {
	switch {
	case !utf8.ValidString(text) || strings.ContainsFunc(text, unicode.IsControl):
		return invalid(field, "printable UTF-8 text")
	case utf8.RuneCountInString(text) > limit:
		return invalid(field, fmt.Sprintf("at most %d characters", limit))
	case strings.TrimSpace(text) != text:
		return invalid(field, "no space at the start or the end")
	}
	return nil
}

// CheckTitle and CheckNote check the text of an element's title and of a
// status note or decision comment.
func CheckTitle(field, title string) error { return CheckText(field, title, MaxTitleChars) }
func CheckNote(field, note string) error   { return CheckText(field, note, MaxNoteChars) }

// Check refuses invalid values of a write; created requires a title.
func (w EntryWrite) Check(created bool) error {
	if w.Title != nil {
		if *w.Title == "" {
			return invalid("title", "an entry keeps a title")
		}
		if err := CheckTitle("title", *w.Title); err != nil {
			return err
		}
	} else if created {
		return invalid("title", "a new entry requires a title")
	}
	if w.Section != nil && *w.Section != "" {
		if err := CheckKey("section", *w.Section); err != nil {
			return err
		}
	}
	if w.State != nil {
		switch EntryState(*w.State) {
		case "", EntryOpen, EntryDone, EntryFailed, EntryCancelled:
		default:
			return invalid("state", "open, done, failed or cancelled")
		}
	}
	if w.Who != nil {
		switch Actor(*w.Who) {
		case "", Person, Ordos:
		default:
			return invalid("who", "person or ordos")
		}
	}
	if w.Link != nil {
		if err := CheckLink("link", *w.Link); err != nil {
			return err
		}
	}
	if w.Detail != nil {
		if err := CheckText("detail", *w.Detail, MaxDetailChars); err != nil {
			return err
		}
	}
	return nil
}

// Apply returns entry with the fields of w set, and the changed fields as
// [previous, new], null when absent.
func (w EntryWrite) Apply(entry Entry) (Entry, map[string][2]*string) {
	changes := map[string][2]*string{}
	set := func(name string, field *string, value *string) {
		if value == nil || *field == *value {
			return
		}
		changes[name] = [2]*string{optional(*field), optional(*value)}
		*field = *value
	}
	state, who := string(entry.State), string(entry.Who)
	set("title", &entry.Title, w.Title)
	set("section", &entry.Section, w.Section)
	set("state", &state, w.State)
	set("who", &who, w.Who)
	set("link", &entry.Link, w.Link)
	set("detail", &entry.Detail, w.Detail)
	entry.State, entry.Who = EntryState(state), Actor(who)
	return entry, changes
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
