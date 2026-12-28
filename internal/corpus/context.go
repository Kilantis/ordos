package corpus

import "code.kilantis.com/ordos/internal/objects"

// JobContext is captured by the server, never supplied as authorization by a client.
type JobContext struct {
	RunID string `json:"runId"`
	// Element is the element the run works on, as type/id.
	Element   string         `json:"element"`
	Workflow  string         `json:"workflow"`
	Languages Languages      `json:"languages"`
	Access    objects.Access `json:"access"`
}
