package api

import (
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

// Each route permission is in the catalog, and each catalog permission
// authorizes at least one route. secrets.use is the second permission of
// operations that save or publish definitions referencing a secret.
func TestPermissionCatalogMatchesRoutes(t *testing.T) {
	encoded, err := routesOnlyServer().OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]struct {
			Permission access.Permission `json:"x-ordos-permission"`
			OnTrial    access.Permission `json:"x-ordos-trial-permission"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(encoded, &contract); err != nil {
		t.Fatal(err)
	}
	used := map[access.Permission]bool{}
	for path, methods := range contract.Paths {
		for method, operation := range methods {
			if operation.Permission == "" {
				continue
			}
			if !operation.Permission.Valid() {
				t.Errorf("%s %s requires %q, absent from the catalog", method, path, operation.Permission)
			}
			used[operation.Permission] = true
			if strings.Contains(path, "/runs/{run}") {
				if !operation.OnTrial.Valid() || !strings.HasPrefix(string(operation.OnTrial), "trials.") {
					t.Errorf("%s %s lacks a trial permission", method, path)
				}
				used[operation.OnTrial] = true
			}
		}
	}
	used[access.SecretsUse] = true
	for _, permission := range access.Permissions() {
		if !used[permission] {
			t.Errorf("%s authorizes no route", permission)
		}
	}
}
