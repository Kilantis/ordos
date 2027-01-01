package access

// InUseError refuses the deletion of a secret or a parameter that is still
// used. Users are written workflows/ID, triggers/ID or runs/ID.
type InUseError struct {
	Reason error
	Users  []string
}

func (e *InUseError) Error() string {
	if len(e.Users) == 0 {
		return e.Reason.Error()
	}
	return e.Reason.Error() + ": " + e.Users[0]
}

func (e *InUseError) Unwrap() error { return e.Reason }
