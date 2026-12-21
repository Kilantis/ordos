package objects

import (
	"encoding/json"
	"reflect"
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
		{Access{Read: ReadAccess{Memory: []Scope{Input}}}, true},
		{Access{Write: WriteAccess{Knowledge: []Scope{Output}}}, true},
		{Access{Read: ReadAccess{Objects: []Scope{Run, Run}}}, true},
		{Access{Read: ReadAccess{Memory: []Scope{Run}}}, true},
		{Access{Write: WriteAccess{Memory: []Scope{Workflow}}}, true},
		{Access{Read: ReadAccess{Knowledge: []Scope{Workflow}}}, true},
		{Access{Write: WriteAccess{Knowledge: []Scope{Run}}}, true},
		{Access{Read: ReadAccess{MemoryElements: []string{"intent", "intent"}}}, true},
		{Access{Read: ReadAccess{MemoryElements: []string{""}}}, true},
		{Access{Read: ReadAccess{MemoryElements: []string{"Intent"}}}, true},
		{Access{Read: ReadAccess{MemoryElements: []string{"an-element-type-too-long"}}}, true},
		{Access{Read: ReadAccess{MemoryElements: []string{"two--hyphens"}}}, true},
		{Access{Read: ReadAccess{MemoryElements: []string{"-intent"}}}, true},
	} {
		if err := tc.a.Validate(tc.producer); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	if err := (Access{Write: WriteAccess{Objects: []Scope{Output}}}).Validate(true); err != nil {
		t.Fatal(err)
	}
	// Objects keep their run and workflow scopes.
	objects := Access{Read: ReadAccess{Objects: []Scope{Run, Workflow}}, Write: WriteAccess{Objects: []Scope{Run, Workflow}}}
	if err := objects.Validate(false); err != nil {
		t.Fatal(err)
	}
	corpus := Access{
		Read:  ReadAccess{Memory: []Scope{Project, Element}, Knowledge: []Scope{Project, Element}},
		Write: WriteAccess{Memory: []Scope{Project, Element}, Knowledge: []Scope{Project, Element}},
	}
	if err := corpus.Validate(false); err != nil {
		t.Fatal(err)
	}
	err := (Access{Write: WriteAccess{Memory: []Scope{Run}}}).Validate(false)
	if err == nil || !strings.Contains(err.Error(), "belong to element") {
		t.Fatalf("former scope refusal: %v", err)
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

// Cache is a plain grant, unlike the objects, memory and knowledge entry scope lists: it
// needs no default-fallback behavior, just a stable round trip.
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

func TestAccessAcceptsMemoryElementTypes(t *testing.T) {
	a := Access{Read: ReadAccess{MemoryElements: []string{"intent", "user-story", "t2"}}}
	if err := a.Validate(false); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"memoryElements":["intent","user-story","t2"]`) {
		t.Fatalf("encoded access: %s", encoded)
	}
}
