package objects

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestAccessDefaultsAndExplicitRevocation(t *testing.T) {
	for _, tc := range []struct {
		input       string
		read, write []Scope
	}{
		{`{}`, []Scope{Project, Element, Run, Input, Assets}, nil},
		{`{"read":{"objects":[]},"write":{"objects":[]}}`, []Scope{}, []Scope{}},
		{`{"read":{"objects":["input"]},"write":{"objects":["run"]}}`, []Scope{Input}, []Scope{Run}},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var a Access
			if err := json.Unmarshal([]byte(tc.input), &a); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			var restored Access
			if err = json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(restored.ObjectsRead(), tc.read) || !reflect.DeepEqual(restored.ObjectsWrite(true), tc.write) {
				t.Fatalf("lost access after %s: %+v", encoded, restored)
			}
		})
	}
	if got := (Access{}).ObjectsWrite(false); len(got) != 0 {
		t.Fatalf("nonproducer default: %v", got)
	}
}

func TestAccessRejectsInvalidScopeAuthority(t *testing.T) {
	for _, tc := range []struct {
		a        Access
		producer bool
	}{
		{Access{Write: WriteAccess{Objects: []Scope{Output}}}, false},
		{Access{Read: ReadAccess{Objects: []Scope{Output}}}, true},
		{Access{Write: WriteAccess{Objects: []Scope{Input}}}, true},
		{Access{Write: WriteAccess{Objects: []Scope{Assets}}}, true},
		{Access{Read: ReadAccess{Objects: []Scope{Run, Run}}}, true},
	} {
		if err := tc.a.Validate(tc.producer); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	if err := (Access{Write: WriteAccess{Objects: []Scope{Output}}}).Validate(true); err != nil {
		t.Fatal(err)
	}
}

func TestAccessOutputRequiresExplicitEligibleGrant(t *testing.T) {
	access := Access{Write: WriteAccess{Objects: []Scope{Run, Output}}}
	if got := access.ObjectsWrite(false); !reflect.DeepEqual(got, []Scope{Run}) {
		t.Fatalf("nonproducer writes: %v", got)
	}
	if got := access.ObjectsWrite(true); !reflect.DeepEqual(got, []Scope{Run, Output}) {
		t.Fatalf("producer writes: %v", got)
	}
	if len((Access{}).ObjectsWrite(true)) != 0 {
		t.Fatal("implicit output grant")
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
		if err := restored.Validate(false); err != nil {
			t.Errorf("%s: %v", test.declared, err)
		}
		if restored.ReadsMemory() != test.readsMemory || !reflect.DeepEqual(restored.KnowledgeRead(), test.readable) || !reflect.DeepEqual(restored.KnowledgeWrite(), test.written) {
			t.Errorf("%s: memory %v, knowledge read %#v, written %#v", test.declared, restored.ReadsMemory(), restored.KnowledgeRead(), restored.KnowledgeWrite())
		}
	}
	for _, prefix := range []string{"", "/guides", "guides//go", "Guides", "guides/*", "-a", "a-/b", "a--b", "a/-", strings.Repeat("a", 201), strings.Repeat("a", 199) + "/"} {
		if err := (Access{Read: ReadAccess{Knowledge: []string{prefix}}}).Validate(false); err == nil {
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
			if err := a.Validate(false); err != nil {
				t.Fatalf("cache grant rejected by Validate: %v", err)
			}
		})
	}
}

func TestAccessSecretNames(t *testing.T) {
	for _, names := range [][]string{{""}, {"token", "token"}} {
		if err := (Access{Read: ReadAccess{Secrets: names}}).Validate(false); err == nil {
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
	if err := access.Validate(false); err != nil {
		t.Fatal(err)
	}
	access.Read.Knowledge = append(prefixes, "more")
	if err := access.Validate(false); err == nil {
		t.Fatal("accepted more prefixes than a query can use")
	}
}
