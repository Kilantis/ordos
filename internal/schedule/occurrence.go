package schedule

import (
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

// Trigger identifies a schedule across edits to its definition.
type Trigger struct {
	Endpoint string
	Name     string
}

// Subscriber captures the workflow and starting step for one delivery.
type Subscriber struct {
	Workflow string
	Step     string
}

// Occurrence captures the target and subscribers at a scheduled instant.
type Occurrence struct {
	Trigger
	At          time.Time
	Timezone    string
	Element     workflow.Element
	Subscribers []Subscriber
}

// Delivery is one persisted run request awaiting a receipt.
type Delivery struct {
	Occurrence
	Subscriber
	OccurrenceID int64
	Attempts     int
}
