package ordoscli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/api"
)

// Listings use rows with uppercase headers; details use labeled fields.
// Empty detail fields are omitted and empty table cells use a dash.

// maxCellBytes caps table values at 64 bytes so one long value does not widen
// every row. Detail views retain full values. This is a display policy rather
// than an identifier limit.
const maxCellBytes = 64

// field is a labeled value in a detail view.
type field struct {
	name  string
	value string
}

// writeFields prints nonempty fields, one per line.
func writeFields(out io.Writer, fields []field) error {
	to := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, field := range fields {
		if field.value == "" {
			continue
		}
		if _, err := fmt.Fprintf(to, "%s\t%s\n", oneLine(field.name), oneLine(field.value)); err != nil {
			return err
		}
	}
	return to.Flush()
}

// writeTable retains the header for empty results to distinguish them from missing output.
func writeTable(out io.Writer, header []string, rows [][]string) error {
	to := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(to, strings.Join(header, "\t")); err != nil {
		return err
	}
	for _, row := range rows {
		cells := make([]string, 0, len(row))
		for _, value := range row {
			cells = append(cells, cell(value))
		}
		if _, err := fmt.Fprintln(to, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return to.Flush()
}

// writeLine writes a line to the command's output.
func writeLine(out io.Writer, text string) error {
	_, err := fmt.Fprintln(out, text)
	return err
}

// cell formats a bounded single-line value, using a dash for empty cells.
func cell(value string) string {
	if value == "" {
		return "-"
	}
	return cut(oneLine(value))
}

// oneLine keeps metadata on one row and renders terminal control bytes visibly.
func oneLine(text string) string {
	text = strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "; ")
	var shown strings.Builder
	for _, char := range text {
		if unicode.IsControl(char) {
			quoted := strconv.QuoteRune(char)
			shown.WriteString(quoted[1 : len(quoted)-1])
		} else {
			shown.WriteRune(char)
		}
	}
	return shown.String()
}

// cut marks truncated values with an ellipsis rather than presenting them as complete.
func cut(text string) string {
	if len(text) <= maxCellBytes {
		return text
	}
	end := maxCellBytes
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "…"
}

// showTime formats nonzero timestamps as RFC3339.
func showTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Format(time.RFC3339)
}

// showEntry omits zero, which means no step entry rather than entry number zero.
func showEntry(entry int) string {
	if entry == 0 {
		return ""
	}
	return strconv.Itoa(entry)
}

// showBool formats a boolean as yes or no.
func showBool(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// showElement formats an element as type/ID, omitting an empty element.
func showElement(element api.Element) string {
	if element.Type == "" && element.ID == "" {
		return ""
	}
	return element.Type + "/" + element.ID
}

// showResult joins populated outcome fields. A present but empty result is
// displayed as succeeded; a missing result is omitted.
func showResult(result *api.Result) string {
	if result == nil {
		return ""
	}
	var details []string
	if result.Failure != "" {
		details = append(details, result.Failure)
	}
	if result.ExitCode != 0 {
		details = append(details, "exit code "+strconv.Itoa(result.ExitCode))
	}
	if result.Action != "" {
		details = append(details, "action "+result.Action)
	}
	if result.Output != "" {
		details = append(details, "output "+result.Output)
	}
	if result.Detail != "" {
		details = append(details, result.Detail)
	}
	if len(details) == 0 {
		return "succeeded"
	}
	return strings.Join(details, ", ")
}

// writeRun displays current run state, its inputs and outcome.
func writeRun(out io.Writer, run api.Run) error {
	fields := []field{
		{"run", run.ID},
		{"workflow", run.Workflow.ID},
		{"element", showElement(run.Element)},
		{"state", run.State},
		{"step", run.Step},
		{"step entry", showEntry(run.StepEntry)},
		{"priority", strconv.Itoa(run.Priority)},
		{"created", showTime(run.CreatedAt)},
		{"started", showTime(run.StartedAt)},
		{"ended", showTime(run.EndedAt)},
		{"step since", showTime(run.StepSince)},
	}
	if trial := run.Trial; trial != nil {
		fields = append(fields, field{"trial of", "draft " + trial.Draft + " revision " + strconv.FormatInt(trial.DraftRevision, 10)},
			field{"only step", trial.Step}, field{"only job", trial.Job}, field{"keeps in", showElement(trial.Element)})
		if trial.Replay != nil {
			inputs := "run " + trial.Replay.Run
			if trial.Replay.StepEntry != 0 {
				inputs += ", step entry " + showEntry(trial.Replay.StepEntry)
			}
			fields = append(fields, field{"inputs of", inputs})
		}
	}
	for _, experiment := range slices.Sorted(maps.Keys(run.Arms)) {
		fields = append(fields, field{"arm of " + experiment, run.Arms[experiment]})
	}
	for _, event := range run.Events {
		fields = append(fields, field{"event", showEvent(event)})
	}
	for _, transition := range run.CameFrom {
		fields = append(fields, field{"came from", showTransition(transition)})
	}
	for _, step := range run.Workflow.Steps {
		fields = append(fields, field{"step " + showEntry(step.StepEntry), showWorkflowStep(step)})
	}
	fields = append(fields, field{"result", showResult(run.Result)})
	return writeFields(out, fields)
}

// showWorkflowStep names one visit to a step and what its jobs did, keeping the
// run summary on one line per visit.
func showWorkflowStep(step api.RunWorkflowStep) string {
	text := step.Name
	for _, job := range step.Jobs {
		text += " " + job.Name + "=" + job.State
		if len(job.Attempts) > 1 {
			text += " (" + strconv.Itoa(len(job.Attempts)) + " attempts)"
		}
	}
	return text
}

func writeRunJobs(out io.Writer, page api.JobList, run string) error {
	rows := make([][]string, 0, len(page.Jobs))
	for _, attempt := range page.Jobs {
		rows = append(rows, []string{attempt.ID, attempt.Step, showEntry(attempt.StepEntry), attempt.Job, strconv.Itoa(attempt.Number), attempt.State,
			showTime(attempt.StartedAt), showTime(attempt.EndedAt), showResult(attempt.Result)})
	}
	if err := writeTable(out, []string{"ID", "STEP", "ENTRY", "JOB", "NUMBER", "STATE", "STARTED", "ENDED", "RESULT"}, rows); err != nil {
		return err
	}
	return writeNext(out, shellArgument(run), page.Next)
}

// showEvent displays the event's name and its inline content.
func showEvent(event api.Event) string {
	return strings.TrimSpace(event.Name + " " + event.Content)
}

// showTransition displays a source workflow, step, action and element.
func showTransition(transition api.Transition) string {
	text := transition.Workflow + " " + transition.Step
	if transition.Action != "" {
		text += " on " + transition.Action
	}
	return text + " over " + showElement(transition.Element)
}

// writeRuns displays a run page and its continuation arguments.
func writeRuns(out io.Writer, page api.RunList, filters string) error {
	rows := make([][]string, 0, len(page.Runs))
	for _, run := range page.Runs {
		rows = append(rows, []string{
			run.ID, run.Workflow.ID, showElement(run.Element), run.State, run.Step, showTime(run.CreatedAt),
		})
	}
	if err := writeTable(out, []string{"ID", "WORKFLOW", "ELEMENT", "STATE", "STEP", "CREATED"}, rows); err != nil {
		return err
	}
	return writeNext(out, filters, page.Next)
}

// showFilters repeats filters with the cursor because the API binds cursors to
// the original query and rejects continuation under different filters.
func showFilters(draft, workflow, element, id string, states []string) string {
	var flags []string
	for _, filter := range []struct{ name, value string }{
		{"draft", draft}, {"workflow", workflow}, {"element", element}, {"id", id},
	} {
		if filter.value != "" {
			flags = append(flags, showFlag(filter.name, filter.value))
		}
	}
	for _, state := range states {
		flags = append(flags, showFlag("state", state))
	}
	return strings.Join(flags, " ")
}

// showFlag quotes shell metacharacters so continuation hints can be copied safely.
func showFlag(name, value string) string {
	return "--" + name + " " + shellArgument(value)
}

func shellArgument(value string) string {
	value = oneLine(value)
	if strings.ContainsAny(value, " \t\r\n\"'\\$`;&|<>(){}[]*?!~#") {
		value = "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
	}
	return value
}

// writeRunEvents displays entries and a continuation hint bound to the same
// run. Step-entry identifiers distinguish loop visits, as in the jobs table;
// differences between entry numbers are not visit counts.
func writeRunEvents(out io.Writer, page api.RunEvents, run string) error {
	rows := make([][]string, 0, len(page.Entries))
	for _, entry := range page.Entries {
		rows = append(rows, []string{showTime(entry.At), entry.Kind, entry.Step, showEntry(entry.StepEntry), entry.Attempt, entry.Detail})
	}
	if err := writeTable(out, []string{"AT", "KIND", "STEP", "ENTRY", "ATTEMPT", "DETAIL"}, rows); err != nil {
		return err
	}
	return writeNext(out, shellArgument(run), page.Next)
}

// writeNext displays a nonempty cursor with any required filters or run ID.
func writeNext(out io.Writer, under, next string) error {
	if next == "" {
		return nil
	}
	hint := "\ncontinue with "
	if under != "" {
		hint += under + " "
	}
	return writeLine(out, hint+showFlag("cursor", next))
}

// writeStatus displays scheduling state and counters.
func writeStatus(out io.Writer, status api.Status) error {
	return writeFields(out, []field{
		{"paused", showBool(status.Paused)},
		{"capacity", strconv.Itoa(status.Capacity)},
		{"jobs running", strconv.Itoa(status.JobsRunning)},
		{"runs running", strconv.Itoa(status.RunsRunning)},
		{"runs queued", strconv.Itoa(status.RunsQueued)},
	})
}
