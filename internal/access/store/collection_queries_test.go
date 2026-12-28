//go:build integration

package store_test

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/access"
)

func TestCredentialQueriesFilterAndDescendingPages(t *testing.T) {
	vault, _ := testVault(t)
	ctx := t.Context()
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo"} {
		if err := vault.PutSecret(ctx, name, "value", "operator", true); err != nil {
			t.Fatal(err)
		}
		if err := vault.PutRegistry(ctx, name+".example", "account", "password", "operator", true); err != nil {
			t.Fatal(err)
		}
	}
	for _, filter := range []string{"%", "_"} {
		secrets, err := vault.ListSecrets(ctx, access.CredentialQuery{Limit: 20, Filter: filter})
		if err != nil || len(secrets) != 0 {
			t.Fatalf("literal secret filter %q: %+v, %v", filter, secrets, err)
		}
		registries, err := vault.ListRegistries(ctx, access.CredentialQuery{Limit: 20, Filter: filter})
		if err != nil || len(registries) != 0 {
			t.Fatalf("literal registry filter %q: %+v, %v", filter, registries, err)
		}
	}
	secrets, err := vault.ListSecrets(ctx, access.CredentialQuery{Limit: 20, Filter: "HAR"})
	if err != nil || len(secrets) != 1 || secrets[0].Key != "charlie" {
		t.Fatalf("secret substring: %+v, %v", secrets, err)
	}
	registries, err := vault.ListRegistries(ctx, access.CredentialQuery{Limit: 20, Filter: "HAR"})
	if err != nil || len(registries) != 1 || registries[0].Host != "charlie.example" {
		t.Fatalf("registry substring: %+v, %v", registries, err)
	}
	var names, hosts []string
	query := access.CredentialQuery{Limit: 2, Descending: true}
	for page := 0; page < 5; page++ {
		items, err := vault.ListSecrets(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			names = append(names, item.Key)
		}
		query.After = items[len(items)-1].Key
	}
	query.After = ""
	for page := 0; page < 5; page++ {
		items, err := vault.ListRegistries(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			hosts = append(hosts, item.Host)
		}
		query.After = items[len(items)-1].Host
	}
	if want := []string{"echo", "delta", "charlie", "bravo", "alpha"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("secret pages=%v, want %v", names, want)
	}
	if want := []string{"echo.example", "delta.example", "charlie.example", "bravo.example", "alpha.example"}; !reflect.DeepEqual(hosts, want) {
		t.Fatalf("registry pages=%v, want %v", hosts, want)
	}
}

func TestParameterQueryDescendingPages(t *testing.T) {
	vault, _ := testVault(t)
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo"} {
		if err := vault.PutParameter(t.Context(), name, "value", "operator", true); err != nil {
			t.Fatal(err)
		}
	}
	query := access.CredentialQuery{Limit: 2, Descending: true}
	var names []string
	for page := 0; page < 5; page++ {
		items, err := vault.ListParameters(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			names = append(names, item.Name)
		}
		query.After = items[len(items)-1].Name
	}
	if want := []string{"echo", "delta", "charlie", "bravo", "alpha"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("parameter pages=%v, want %v", names, want)
	}
}

func TestAuditQueryCombinesFiltersAndPagesBothDirections(t *testing.T) {
	vault, _ := testVault(t)
	ctx := t.Context()
	for _, entry := range []struct{ key, actor string }{{"deploy", "alice"}, {"deploy", "bob"}, {"other", "alice"}, {"deploy", "alice"}, {"deploy", "alice"}} {
		if err := vault.PutSecret(ctx, entry.key, "value", entry.actor, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := vault.DeleteSecret(ctx, "deploy", "alice"); err != nil {
		t.Fatal(err)
	}
	var ascending []int64
	for _, descending := range []bool{false, true} {
		query := access.AuditQuery{Limit: 2, Resource: "PLOY", Actor: "ALI", Operation: "secret.put", Descending: descending}
		var ids []int64
		for page := 0; page < 5; page++ {
			items, err := vault.ListAudit(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			if len(items) == 0 {
				break
			}
			for _, item := range items {
				if item.Key != "deploy" || item.Actor != "alice" || item.Operation != "secret.put" {
					t.Fatalf("unmatched audit entry: %+v", item)
				}
				ids = append(ids, item.ID)
			}
			query.After = items[len(items)-1].ID
		}
		if len(ids) != 3 {
			t.Fatalf("descending=%v ids=%v, want 3 matching events", descending, ids)
		}
		if !descending {
			ascending = ids
			continue
		}
		want := []int64{ascending[2], ascending[1], ascending[0]}
		if !reflect.DeepEqual(ids, want) {
			t.Fatalf("descending=%v, want %v", ids, want)
		}
	}
	for _, field := range []string{"resource", "actor"} {
		query := access.AuditQuery{Limit: 20}
		if field == "resource" {
			query.Resource = "%"
		} else {
			query.Actor = "_"
		}
		items, err := vault.ListAudit(ctx, query)
		if err != nil || len(items) != 0 {
			t.Fatalf("literal %s filter: %+v, %v", field, items, err)
		}
	}
}

func TestParameterCollectionPreviewBoundsUnicodeWithoutTruncatingValue(t *testing.T) {
	vault, _ := testVault(t)
	value := strings.Repeat("界🙂é", 100)
	if err := vault.PutParameter(t.Context(), "unicode", value, "operator", true); err != nil {
		t.Fatal(err)
	}
	items, err := vault.ListParameters(t.Context(), access.CredentialQuery{Limit: 10, Filter: "unicode"})
	if err != nil || len(items) != 1 {
		t.Fatalf("parameters=%+v, %v", items, err)
	}
	preview := items[0].Preview
	if !utf8.ValidString(preview) || utf8.RuneCountInString(preview) != 240 || preview != string([]rune(value)[:240]) {
		t.Fatalf("preview not a complete 240-rune prefix: %q", preview)
	}
	full, err := vault.GetParameter(t.Context(), "unicode")
	if err != nil || full.Value != value {
		t.Fatalf("preview changed stored value: %v", err)
	}
}
