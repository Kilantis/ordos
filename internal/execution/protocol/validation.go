package protocol

import (
	"fmt"
	"strings"
)

// CheckJob validates records against the server's attempt and command count.
// Matching attempts and single-line text prevent misattributed or forged log lines.
func (batch Batch) CheckJob(attempt, commands int) error {
	if batch.Attempt != attempt {
		return fmt.Errorf("field attempt: want %d from the job manifest, got %d", attempt, batch.Attempt)
	}
	if err := batch.Check(commands); err != nil {
		return err
	}
	for i, record := range batch.Records {
		if lines := strings.Count(record.Text, "\n"); lines > 0 {
			return fmt.Errorf(
				"batch %d, record %d: field text: want one line without a newline, got %d lines",
				batch.Number, i, lines+1)
		}
	}
	return nil
}
