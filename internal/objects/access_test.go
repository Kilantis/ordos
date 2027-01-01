package objects

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestAccessToFiles(t *testing.T) {
	for declared, want := range map[string][8]bool{
		`{}`: {true, true, true, true},
		`{"read":{"files":false,"input":false,"scratch":false,"memory":false}}`: {},
		`{"read":{"files":true,"input":false}}`:                                 {true, false, true, true},
		`{"write":{"files":true,"output":true,"scratch":true,"memory":true}}`:   {true, true, true, true, true, true, true, true},
		`{"write":{"output":true}}`:                                             {true, true, true, true, false, true},
	} {
		var access, restored Access
		if err := json.Unmarshal([]byte(declared), &access); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(access)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(encoded, &restored); err != nil {
			t.Fatal(err)
		}
		got := [8]bool{restored.ReadsFiles(), restored.ReadsInput(), restored.ReadsScratch(), restored.ReadsMemory(), restored.Write.Files, restored.Write.Output, restored.Write.Scratch, restored.Write.Memory}
		if got != want {
			t.Errorf("%s grants %v, want %v", declared, got, want)
		}
	}
}

func TestAccessToMemoryAndKnowledge(t *testing.T) {
	for _, test := range []struct {
		declared          string
		readsMemory       bool
		readable, written []string
	}{
		{`{}`, true, nil, []string{}},
		{`{"read":{"memory":true,"knowledge":["*"]},"write":{"knowledge":["*"]}}`, true, nil, nil},
		{`{"read":{"memory":false,"knowledge":[]},"write":{"knowledge":[]}}`, false, []string{}, []string{}},
		{`{"read":{"knowledge":["guides/","api"]},"write":{"knowledge":["guides/go"]}}`, true, []string{"guides/", "api"}, []string{"guides/go"}},
	} {
		var access Access
		if err := json.Unmarshal([]byte(test.declared), &access); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(access)
		if err != nil {
			t.Fatal(err)
		}
		var restored Access
		if err := json.Unmarshal(encoded, &restored); err != nil {
			t.Fatal(err)
		}
		if err := restored.Validate(); err != nil {
			t.Errorf("%s: %v", test.declared, err)
		}
		if restored.ReadsMemory() != test.readsMemory || !reflect.DeepEqual(restored.KnowledgeRead(), test.readable) || !reflect.DeepEqual(restored.KnowledgeWrite(), test.written) {
			t.Errorf("%s: memory %v, knowledge read %#v, written %#v", test.declared, restored.ReadsMemory(), restored.KnowledgeRead(), restored.KnowledgeWrite())
		}
	}
	for _, prefix := range []string{"", "/guides", "guides//go", "Guides", "guides/*", "-a", "a-/b", "a--b", "a/-", strings.Repeat("a", 201), strings.Repeat("a", 199) + "/"} {
		if err := (Access{Read: ReadAccess{Knowledge: []string{prefix}}}).Validate(); err == nil {
			t.Errorf("accepted the knowledge prefix %q", prefix)
		}
	}
}

// Cache is a plain grant: it needs a stable round trip and has no default.
func TestAccessCacheGrantRoundTrips(t *testing.T) {
	for _, tc := range []struct {
		input             string
		read, write, none bool
	}{
		{`{}`, false, false, true},
		{`{"read":{"cache":true}}`, true, false, false},
		{`{"write":{"cache":true}}`, false, true, false},
		{`{"read":{"cache":true},"write":{"cache":true}}`, true, true, false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var a Access
			if err := json.Unmarshal([]byte(tc.input), &a); err != nil {
				t.Fatal(err)
			}
			if a.Read.Cache != tc.read || a.Write.Cache != tc.write {
				t.Fatalf("decoded = %+v, want read=%v write=%v", a, tc.read, tc.write)
			}
			encoded, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			if tc.none && strings.Contains(string(encoded), `"cache"`) {
				t.Fatalf("false cache grant was not omitted: %s", encoded)
			}
			var restored Access
			if err = json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if restored.Read.Cache != tc.read || restored.Write.Cache != tc.write {
				t.Fatalf("lost cache grant after %s: %+v", encoded, restored)
			}
			if err := a.Validate(); err != nil {
				t.Fatalf("cache grant rejected by Validate: %v", err)
			}
		})
	}
}

func TestAccessSecretNames(t *testing.T) {
	for _, names := range [][]string{{""}, {"token", "token"}} {
		if err := (Access{Read: ReadAccess{Secrets: names}}).Validate(); err == nil {
			t.Fatalf("accepted invalid secret names: %v", names)
		}
	}
}

func TestKnowledgeGrantLimits(t *testing.T) {
	prefixes := []string{"a-", "b/", strings.Repeat("a", 200)}
	for len(prefixes) < 256 {
		prefixes = append(prefixes, strconv.Itoa(len(prefixes)))
	}
	access := Access{Read: ReadAccess{Knowledge: prefixes}}
	if err := access.Validate(); err != nil {
		t.Fatal(err)
	}
	access.Read.Knowledge = append(prefixes, "more")
	if err := access.Validate(); err == nil {
		t.Fatal("accepted more prefixes than a query can use")
	}
}
