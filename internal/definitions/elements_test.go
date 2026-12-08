package definitions_test

import (
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
)

func TestElementCounterKeysFitUsageReports(t *testing.T) {
	for _, length := range []int{64, 65} {
		declarations := map[string]definitions.ElementDeclaration{
			"issue": {
				Counters: []definitions.CounterDeclaration{
					{Key: strings.Repeat("a", length), Title: "Count", Mode: "sum"},
				},
			},
		}
		err := definitions.CheckElementDeclarations(declarations)
		if (err == nil) != (length == 64) {
			t.Errorf("counter key of %d bytes: %v", length, err)
		}
	}
}

func TestDeclaredEntriesMustBeWritable(t *testing.T) {
	sections := []definitions.SectionDeclaration{{Key: "acceptance", Title: "Acceptance"}}
	for _, test := range []struct {
		entry definitions.EntryDeclaration
		field string
	}{
		{definitions.EntryDeclaration{Key: "recette-client", Title: "Recette client", Section: "acceptance", State: "open", Who: "person"}, ""},
		{definitions.EntryDeclaration{Key: "recette-client", Title: ""}, "elements.issue.entries[0]"},
		{definitions.EntryDeclaration{Key: "Recette", Title: "Recette"}, "elements.issue.entries[0].key"},
		{definitions.EntryDeclaration{Key: "recette-client", Title: "Recette", Section: "reviews"}, "elements.issue.entries[0].section"},
		{definitions.EntryDeclaration{Key: "recette-client", Title: "Recette", State: "waiting"}, "elements.issue.entries[0]"},
		{definitions.EntryDeclaration{Key: "recette-client", Title: "Recette", Link: "ftp://files.example"}, "elements.issue.entries[0]"},
	} {
		err := definitions.CheckElementDeclarations(map[string]definitions.ElementDeclaration{"issue": {Sections: sections, Entries: []definitions.EntryDeclaration{test.entry}}})
		var refusal *definitions.Refusal
		switch {
		case test.field == "" && err != nil:
			t.Errorf("%+v refused: %v", test.entry, err)
		case test.field != "" && (!errors.As(err, &refusal) || refusal.Faults[0].Field != test.field):
			t.Errorf("%+v: %v, want a fault on %s", test.entry, err, test.field)
		}
	}
	twice := []definitions.EntryDeclaration{{Key: "guide", Title: "Guide"}, {Key: "guide", Title: "Guide"}}
	if err := definitions.CheckElementDeclarations(map[string]definitions.ElementDeclaration{"issue": {Entries: twice}}); err == nil {
		t.Error("an entry key declared twice was accepted")
	}
}
