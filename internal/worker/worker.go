// Package worker executes job commands and reports masked
// records and outcomes to a host. It does not create containers or access the
// server's persistence. Job timeouts belong to the application state machine;
// shutdown grace belongs to the container runner.
package worker
