package protocol

// MaxActionBytes includes the complete encoded JSON request, not just its body.
const MaxActionBytes = 64 << 10

// Action is a job result with an optional next element and body.
type Action struct {
	Name        string `json:"action" doc:"A known action selects its transition after step success. Empty or unknown actions follow normal step order."`
	ElementType string `json:"element,omitempty" doc:"Optional next element type. Omitted retains the current type."`
	ElementID   string `json:"id,omitempty" doc:"Optional next element identifier. Omitted retains the current element."`
	Body        string `json:"body,omitempty" doc:"Output passed to subsequent work."`
}
