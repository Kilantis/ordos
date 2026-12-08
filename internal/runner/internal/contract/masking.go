package contract

import "code.kilantis.com/ordos/internal/redact"

// MaskError removes known confidential values without losing error
// classification. Job.Confidential supplies a job's environment and registry
// credentials. Apply it before shortening a runtime diagnostic or logging it.
func MaskError(err error, confidential map[string]string) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	values := make([]string, 0, len(confidential))
	for _, value := range confidential {
		values = append(values, value)
	}
	return maskedError{cause: err, message: redact.Text(message, values, "redacted")}
}

type maskedError struct {
	cause   error
	message string
}

func (e maskedError) Error() string      { return e.message }
func (e maskedError) Unwrap() error      { return e.cause }
func (e maskedError) Diagnostic() string { return e.message }
