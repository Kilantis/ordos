package main

import (
	"bytes"
	"encoding/json"
	"time"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

// logLinePrefix starts the lines that carry a job's log record on the standard
// output.
const logLinePrefix = "ORDOS-LOG "

// logLine is a log record with the job it comes from.
type logLine struct {
	ReceivedAt time.Time       `json:"receivedAt"`
	RunID      string          `json:"runId"`
	Workflow   string          `json:"workflow"`
	Element    string          `json:"element"`
	Step       string          `json:"step"`
	Job        string          `json:"job"`
	JobRunID   string          `json:"jobRunId"`
	Record     protocol.Record `json:"record"`
}

// printRecords writes a job's records to the standard output, one per line.
func (s *server) printRecords(attempt workflow.JobRun[definitions.Job], records []protocol.Record) error {
	identity := jobIdentity(attempt)
	var lines bytes.Buffer
	for _, record := range records {
		line, err := json.Marshal(logLine{
			ReceivedAt: time.Now().UTC(), RunID: identity.Run, Workflow: identity.Workflow, Element: identity.Element,
			Step: identity.Step, Job: identity.Name, JobRunID: identity.Execution, Record: record,
		})
		if err != nil {
			return err
		}
		lines.WriteString(logLinePrefix)
		lines.Write(line)
		lines.WriteByte('\n')
	}
	_, err := s.stdout.Write(lines.Bytes())
	return err
}
