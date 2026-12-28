package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestMemoryAndKnowledgeGrantsDefinitionRoundTrip(t *testing.T) {
	data := []byte(`{"definitions":{"workflows":{"build":{"steps":[{"name":"work","jobs":["code"]}],"jobs":{"code":{"access":{"read":{"memory":false,"knowledge":[]},"write":{"memory":true,"knowledge":["docs/"]}}}}}},"triggers":{}}}`)
	var draft api.DraftContents
	if err := json.Unmarshal(data, &draft); err != nil {
		t.Fatal(err)
	}
	spec := draft.Definitions.Workflows["build"]
	// Exercise the same conversion as definition publication and snapshots.
	original := spec.Jobs["code"]
	saved, err := json.Marshal(workflowJob("code", original))
	if err != nil {
		t.Fatal(err)
	}
	var restored workflow.Job[definitions.Job]
	if err = json.Unmarshal(saved, &restored); err != nil {
		t.Fatal(err)
	}
	result, err := workflowJobRepresentation(restored)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Access, original.Access) || result.Access.Read.Memory == nil || result.Access.Read.Knowledge == nil {
		t.Fatalf("lost grants: %+v", result)
	}
}
