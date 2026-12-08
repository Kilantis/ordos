package objects

// SearchQuery filters current objects across namespaces by their key.
type SearchQuery struct {
	Scope       Scope
	ElementType string
	ElementID   string
	RunID       string
	WorkflowID  string
	Text        string
	Prefix      string
	Cursor      string
	Limit       int
}
type SearchPage struct {
	Items []Object `json:"items"`
	Next  string   `json:"next,omitempty"`
}
