package elements_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/elements"
)

func text(value string) *string { return &value }

func TestValidKey_FollowsTheMemoryKeyRules(t *testing.T) {
	for key, want := range map[string]bool{
		"mr-acme-client": true, "a": true, "question-12": true,
		"": false, "-a": false, "a-": false, "a--b": false, "A": false, "a_b": false, "a.b": false,
		strings.Repeat("a", elements.MaxKeyBytes):   true,
		strings.Repeat("a", elements.MaxKeyBytes+1): false,
	} {
		if got := elements.ValidKey(key); got != want {
			t.Errorf("ValidKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestCheckLink_AcceptsHTTPAndHTTPSOnly(t *testing.T) {
	for link, valid := range map[string]bool{
		"https://gitlab.example/group/project/-/merge_requests/12": true,
		"http://172.17.0.1:18131/files":                            true,
		"":                                                         true,
		"javascript:alert(1)":                                      false,
		"ftp://files.example/report":                               false,
		"/relative/path":                                           false,
		"https://":                                                 false,
		"https://example.com/a b":                                  false,
	} {
		if err := elements.CheckLink("link", link); (err == nil) != valid {
			t.Errorf("CheckLink(%q) = %v, want valid=%v", link, err, valid)
		}
	}
}

func TestEntryWrite_CreationRequiresATitle(t *testing.T) {
	if err := (elements.EntryWrite{State: text("open")}).Check(true); err == nil {
		t.Fatal("a new entry without a title was accepted")
	}
	if err := (elements.EntryWrite{State: text("done")}).Check(false); err != nil {
		t.Fatalf("a state change of an existing entry was refused: %v", err)
	}
	if err := (elements.EntryWrite{Title: text("")}).Check(false); err == nil {
		t.Fatal("clearing the title was accepted")
	}
	for _, write := range []elements.EntryWrite{
		{Title: text("t"), State: text("waiting")},
		{Title: text("t"), Who: text("robot")},
		{Title: text("t"), Section: text("Merge Requests")},
		{Title: text("t"), Link: text("file:///etc/passwd")},
	} {
		if err := write.Check(true); err == nil {
			t.Errorf("invalid write %+v was accepted", write)
		}
	}
}

func TestEntryWrite_ChangesOnlyTheNamedFields(t *testing.T) {
	entry := elements.Entry{Key: "mr", Title: "client !12", Section: "merge-requests", State: elements.EntryOpen, Who: elements.Ordos, Detail: "awaiting approval"}
	next, changes := elements.EntryWrite{State: text("done"), Detail: text("")}.Apply(entry)
	if next.State != elements.EntryDone || next.Detail != "" || next.Title != "client !12" || next.Section != "merge-requests" || next.Who != elements.Ordos {
		t.Fatalf("applied entry = %+v", next)
	}
	if len(changes) != 2 || *changes["state"][0] != "open" || *changes["state"][1] != "done" || *changes["detail"][0] != "awaiting approval" || changes["detail"][1] != nil {
		t.Fatalf("changes = %v", changes)
	}
	if _, unchanged := (elements.EntryWrite{State: text("open")}).Apply(entry); len(unchanged) != 0 {
		t.Fatalf("a write of the current value reported changes %v", unchanged)
	}
}

func entry(key, section string, state elements.EntryState) elements.Entry {
	return elements.Entry{Key: key, Title: key, Section: section, State: state}
}

func TestTrigger_AllDoneFiresWhenTheLastSelectedEntrySettles(t *testing.T) {
	trigger := elements.Trigger{Section: "merge-requests", On: elements.AllDone}
	info := elements.Entry{Key: "note", Title: "note", Section: "merge-requests"}
	a, b := entry("a", "merge-requests", elements.EntryDone), entry("b", "merge-requests", elements.EntryOpen)
	other := entry("c", "acceptance", elements.EntryOpen)
	before := []elements.Entry{a, b, other, info}
	settled := entry("b", "merge-requests", elements.EntryCancelled)
	after := []elements.Entry{a, settled, other, info}
	if !trigger.Fires(before, after, &b, &settled) {
		t.Fatal("settling the last open entry did not fire")
	}
	if trigger.Fires(after, after, &settled, &settled) {
		t.Fatal("an already settled section fired again")
	}
	reopened := entry("b", "merge-requests", elements.EntryOpen)
	if trigger.Fires(after, before, &settled, &reopened) {
		t.Fatal("reopening an entry fired")
	}
	if !trigger.Fires(before, after, &reopened, &settled) {
		t.Fatal("settling again after a reopen did not fire")
	}
	if trigger.Fires([]elements.Entry{info}, []elements.Entry{info, other}, nil, &other) {
		t.Fatal("a change outside the section fired")
	}
	if trigger.Fires(nil, []elements.Entry{info}, nil, &info) {
		t.Fatal("a section without stateful entries fired")
	}
}

func TestTrigger_AnyFailedAndChanged(t *testing.T) {
	open := entry("business-acceptance", "acceptance", elements.EntryOpen)
	failed := entry("business-acceptance", "acceptance", elements.EntryFailed)
	retitled := open
	retitled.Title = "another title"
	failing := elements.Trigger{Section: "acceptance", On: elements.AnyFailed}
	changed := elements.Trigger{Entry: "business-acceptance", On: elements.Changed}
	if !failing.Fires(nil, nil, &open, &failed) || failing.Fires(nil, nil, &failed, &failed) {
		t.Fatal("any-failed must fire when an entry becomes failed, only then")
	}
	for name, change := range map[string][2]*elements.Entry{
		"a refusal": {&open, &failed}, "a new title": {&open, &retitled},
		"a creation": {nil, &open}, "a deletion": {&open, nil},
	} {
		if !changed.Fires(nil, nil, change[0], change[1]) {
			t.Errorf("%s did not fire the changed trigger", name)
		}
	}
	other := entry("another-entry", "acceptance", elements.EntryOpen)
	if changed.Fires(nil, nil, nil, &other) {
		t.Fatal("a change of another entry fired the changed trigger")
	}
}

func TestTrigger_ChangedFiresForBothSectionsOfAMove(t *testing.T) {
	previous := entry("acceptance", "review", elements.EntryOpen)
	next := previous
	next.Section = "delivery"
	for _, section := range []string{"review", "delivery"} {
		trigger := elements.Trigger{Section: section, On: elements.Changed}
		if !trigger.Fires(nil, nil, &previous, &next) {
			t.Errorf("moving an entry did not fire section %q", section)
		}
	}
	if (elements.Trigger{Section: "archive", On: elements.Changed}).Fires(nil, nil, &previous, &next) {
		t.Fatal("moving an entry fired a section it never was in")
	}
}
