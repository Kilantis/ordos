package protocol

import "time"

// JobToken is a renewable access credential for one job attempt.
type JobToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}
