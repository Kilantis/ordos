package schedule

import "errors"

var ErrNotFound = errors.New("schedule not found")

// Status contains the published configuration and its live pause state.
type Status struct {
	Cron        string
	Timezone    string
	Element     string
	Paused      bool
	Subscribers []Subscriber
}

type HistoryItem struct {
	ID int64
	Occurrence
	Outcomes []Outcome
}

// Outcome records the current result of delivery to one subscriber.
type Outcome struct {
	Subscriber
	Attempts int
	RunID    string
	Refusal  string
}

type HistoryPage struct {
	Items []HistoryItem
	// Next is the exclusive scheduled Unix time for the next page.
	Next *int64
}
