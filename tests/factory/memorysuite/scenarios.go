package memorysuite

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// intent is the element the jobs of one intent and its dream run on.
const intent = "intent/rooms-12"

// Scenarios plays memory.sh's revision rules, one or two jobs at a time, on a
// new project from OPEN for each scenario: once on project notes, once on the
// element notes of one intent, then the scenarios that mix the two scopes.
func Scenarios(t *testing.T, open Open) {
	revisions := []struct {
		name string
		play func(*testing.T, *job)
	}{
		{"WriteNewKeyWithoutRead", writeNewKeyWithoutRead},
		{"WriteRefusesExistingKeyNeverRead", writeRefusesExistingKeyNeverRead},
		{"ReadThenWriteReplaces", readThenWriteReplaces},
		{"WriteRefusesChangeSinceRead", writeRefusesChangeSinceRead},
		{"WriteRefusesKeyCreatedSinceRead", writeRefusesKeyCreatedSinceRead},
		{"WriteRefusesDeletedKey", writeRefusesDeletedKey},
		{"Forget", forget},
		{"ForgetAbsentKey", forgetAbsentKey},
		{"ForgetRefusesChangeSinceRead", forgetRefusesChangeSinceRead},
		{"DumpRemembersRevisions", dumpRemembersRevisions},
		{"List", list},
		{"ListAndDumpEveryPage", listAndDumpEveryPage},
	}
	for _, scope := range []string{"project", "element"} {
		t.Run(scope, func(t *testing.T) {
			for _, scenario := range revisions {
				t.Run(scenario.name, func(t *testing.T) {
					t.Parallel()
					if scope == "project" {
						scenario.play(t, newJob(t, open(t)))
					} else {
						scenario.play(t, jobOn(t, open(t), intent, scope))
					}
				})
			}
		})
	}
	for _, scenario := range []struct {
		name string
		play func(*testing.T, Project)
	}{
		{"WriteDefaultsToElement", writeDefaultsToElement},
		{"ListShowsBothScopes", listShowsBothScopes},
		{"DumpWritesOneDirectoryPerScope", dumpWritesOneDirectoryPerScope},
		{"SeenRevisionsPerScope", seenRevisionsPerScope},
		{"DreamPromotesElementNotes", dreamPromotesElementNotes},
		{"ConsolidationMergesLateChanges", consolidationMergesLateChanges},
		{"BatchReadsChangedElements", batchReadsChangedElements},
		{"ReportsUnreachableOrdos", reportsUnreachableOrdos},
		{"ReportsOtherWriteFailures", reportsOtherWriteFailures},
		{"RejectsInvalidArguments", rejectsInvalidArguments},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			scenario.play(t, open(t))
		})
	}
}

func writeNewKeyWithoutRead(t *testing.T, j *job) {
	expect(t, j.write("pitfalls", "first"), 0, "")
	expectContent(t, j, "pitfalls", "first")
	// The job remembers the revision it created and can replace it.
	r := j.write("pitfalls", "second")
	expect(t, r, 0, "")
	if r.stdout != "memory "+j.label("pitfalls")+" saved\n" {
		t.Fatalf("write printed %q", r.stdout)
	}
	expectContent(t, j, "pitfalls", "second")
}

func writeRefusesExistingKeyNeverRead(t *testing.T, j *job) {
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	r := j.write("pitfalls", "mine")
	expect(t, r, 3, "memory "+j.label("pitfalls")+" already exists: run 'memory.sh read "+j.label("pitfalls")+"'")
	expectContent(t, j, "pitfalls", "theirs")
	if n := j.mutations(); n != 1 {
		t.Fatalf("%d mutations, want only the other job's", n)
	}
}

func readThenWriteReplaces(t *testing.T, j *job) {
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	r := j.run("read", j.name("pitfalls"))
	expect(t, r, 0, "")
	if r.stdout != "theirs\n" {
		t.Fatalf("read printed %q", r.stdout)
	}
	expect(t, j.write("pitfalls", "theirs and mine"), 0, "")
	expectContent(t, j, "pitfalls", "theirs and mine")
}

func writeRefusesChangeSinceRead(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "v1"), 0, "")
	expect(t, j.run("read", j.name("pitfalls")), 0, "")
	expect(t, other.write("pitfalls", "v2 by the other job"), 0, "")

	r := j.write("pitfalls", "v1 and mine")
	expect(t, r, 3, "memory "+j.label("pitfalls")+" changed since you read it")
	if !strings.Contains(r.stderr, "REVISION_CONFLICT") {
		t.Fatalf("stderr does not show ordos' refusal: %q", r.stderr)
	}
	expectContent(t, j, "pitfalls", "v2 by the other job")

	// Reading again gives the job the current revision.
	expect(t, j.run("read", j.name("pitfalls")), 0, "")
	expect(t, j.write("pitfalls", "v2 and mine"), 0, "")
	expectContent(t, j, "pitfalls", "v2 and mine")
}

func writeRefusesKeyCreatedSinceRead(t *testing.T, j *job) {
	r := j.run("read", j.name("pitfalls"))
	expect(t, r, 0, "")
	if r.stdout != "" {
		t.Fatalf("read of an absent memory printed %q", r.stdout)
	}
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	expect(t, j.write("pitfalls", "mine"), 3, "memory "+j.label("pitfalls")+" was created since you read it")
	expectContent(t, j, "pitfalls", "theirs")
}

func writeRefusesDeletedKey(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "old"), 0, "")
	expect(t, other.run("forget", other.name("pitfalls")), 0, "")

	expect(t, j.write("pitfalls", "new"), 3, "memory "+j.label("pitfalls")+" was deleted earlier and cannot be recreated under this key")
	expectDeleted(t, j, "pitfalls")
}

func forget(t *testing.T, j *job) {
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	expect(t, j.run("forget", j.name("pitfalls")), 3, "read memory "+j.label("pitfalls")+" before forgetting it")
	expectContent(t, j, "pitfalls", "theirs")

	expect(t, j.run("read", j.name("pitfalls")), 0, "")
	r := j.run("forget", j.name("pitfalls"))
	expect(t, r, 0, "")
	if r.stdout != "memory "+j.label("pitfalls")+" forgotten\n" {
		t.Fatalf("forget printed %q", r.stdout)
	}
	expectDeleted(t, j, "pitfalls")
}

func forgetAbsentKey(t *testing.T, j *job) {
	expect(t, j.run("read", j.name("pitfalls")), 0, "")
	r := j.run("forget", j.name("pitfalls"))
	expect(t, r, 0, "")
	if r.stdout != "memory "+j.label("pitfalls")+" does not exist\n" || j.mutations() != 0 {
		t.Fatalf("forget printed %q after %d mutations", r.stdout, j.mutations())
	}
}

func forgetRefusesChangeSinceRead(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "v1"), 0, "")
	expect(t, j.run("read", j.name("pitfalls")), 0, "")
	expect(t, other.write("pitfalls", "v2"), 0, "")

	expect(t, j.run("forget", j.name("pitfalls")), 3, "memory "+j.label("pitfalls")+" changed since you read it")
	expectContent(t, j, "pitfalls", "v2")
}

func dumpRemembersRevisions(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "careful"), 0, "")
	expect(t, other.write("proofs", "screenshots"), 0, "")

	dir := filepath.Join(j.work, "dump")
	expect(t, j.run("dump", dir), 0, "")
	data, err := os.ReadFile(filepath.Join(dir, j.scope, "pitfalls.md"))
	if err != nil || string(data) != "# Title of pitfalls\n\ncareful\n" {
		t.Fatalf("%s/pitfalls.md = %q, %v", j.scope, data, err)
	}
	// Dumped memories may be rewritten and forgotten without another read.
	expect(t, j.write("pitfalls", "more careful"), 0, "")
	expectContent(t, j, "pitfalls", "more careful")
	expect(t, j.run("forget", j.name("proofs")), 0, "")
	expectDeleted(t, j, "proofs")
}

func list(t *testing.T, j *job) {
	expect(t, j.write("pitfalls", "careful"), 0, "")
	expect(t, j.write("proofs", "screenshots"), 0, "")
	r := j.run("list")
	expect(t, r, 0, "")
	want := j.label("pitfalls") + ": Title of pitfalls\n" + j.label("proofs") + ": Title of proofs\n"
	if r.stdout != want {
		t.Fatalf("list printed %q, want %q", r.stdout, want)
	}
}

// pageNotes is more notes than one page of a list holds by default, 50.
const pageNotes = 53

// list and dump follow the list's pages to the last one.
func listAndDumpEveryPage(t *testing.T, j *job) {
	var want strings.Builder
	keys := make([]string, pageNotes)
	for i := range keys {
		keys[i] = fmt.Sprintf("note-%02d", i)
	}
	for _, key := range keys {
		expect(t, j.write(key, "content of "+key), 0, "")
		want.WriteString(j.label(key) + ": Title of " + key + "\n")
	}
	r := j.run("list")
	expect(t, r, 0, "")
	got := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	slices.Sort(got)
	if strings.Join(got, "\n")+"\n" != want.String() {
		t.Fatalf("list printed %d notes, want %d:\n%s", len(got), pageNotes, r.stdout)
	}
	dir := filepath.Join(j.work, "dump")
	expect(t, j.otherJob().run("dump", dir), 0, "")
	files, _ := filepath.Glob(filepath.Join(dir, j.scope, "*.md"))
	if len(files) != pageNotes {
		t.Fatalf("dump wrote %d notes, want %d", len(files), pageNotes)
	}
}

// A note is an element note unless --project or project/KEY names it.
func writeDefaultsToElement(t *testing.T, project Project) {
	j := jobOn(t, project, intent, "element")
	r := j.run("write", "decisions", "Decisions", j.file("for this intent"))
	expect(t, r, 0, "")
	if r.stdout != "memory element/decisions saved\n" {
		t.Fatalf("write printed %q", r.stdout)
	}
	expectContent(t, j, "decisions", "for this intent")
	if _, ok := project.Stored(t, "decisions"); ok {
		t.Fatal("a write without --project created a project note")
	}

	r = j.run("write", "--project", "decisions", "Decisions", j.file("for every intent"))
	expect(t, r, 0, "")
	if r.stdout != "memory project/decisions saved\n" {
		t.Fatalf("write --project printed %q", r.stdout)
	}
	expectContent(t, j.in("project"), "decisions", "for every intent")
	expectContent(t, j, "decisions", "for this intent")

	for name, want := range map[string]string{
		"decisions":           "for this intent\n",
		"element/decisions":   "for this intent\n",
		"project/decisions":   "for every intent\n",
		"--project decisions": "for every intent\n",
	} {
		r := j.run(append([]string{"read"}, strings.Fields(name)...)...)
		expect(t, r, 0, "")
		if r.stdout != want {
			t.Fatalf("read %s printed %q, want %q", name, r.stdout, want)
		}
	}
}

// list shows the project notes, then the element notes of the job's element;
// another element's notes stay with it.
func listShowsBothScopes(t *testing.T, project Project) {
	j := jobOn(t, project, intent, "element")
	expect(t, j.write("decisions", "chosen"), 0, "")
	expect(t, j.in("project").write("conventions", "habits"), 0, "")
	expect(t, j.in("project").write("pitfalls", "careful"), 0, "")
	expect(t, jobOn(t, project, "intent/rooms-13", "element").write("elsewhere", "not here"), 0, "")

	r := j.run("list")
	expect(t, r, 0, "")
	want := "project/conventions: Title of conventions\nproject/pitfalls: Title of pitfalls\nelement/decisions: Title of decisions\n"
	if r.stdout != want {
		t.Fatalf("list printed %q, want %q", r.stdout, want)
	}
}

func dumpWritesOneDirectoryPerScope(t *testing.T, project Project) {
	j := jobOn(t, project, intent, "element")
	expect(t, j.write("pitfalls", "on this intent"), 0, "")
	expect(t, j.in("project").write("pitfalls", "on every intent"), 0, "")
	expect(t, j.in("project").write("conventions", "habits"), 0, "")

	dir := filepath.Join(j.work, "dump")
	expect(t, j.otherJob().run("dump", dir), 0, "")
	for path, want := range map[string]string{
		"project/pitfalls.md":    "# Title of pitfalls\n\non every intent\n",
		"project/conventions.md": "# Title of conventions\n\nhabits\n",
		"element/pitfalls.md":    "# Title of pitfalls\n\non this intent\n",
	} {
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v; want %q", path, data, err, want)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*"))
	if len(files) != 3 {
		t.Fatalf("dump wrote %v, want three notes", files)
	}

	// An element without notes still has both directories.
	empty := filepath.Join(j.work, "empty")
	expect(t, jobOn(t, project, "intent/rooms-13", "element").run("dump", empty), 0, "")
	for _, scope := range []string{"project", "element"} {
		if info, err := os.Stat(filepath.Join(empty, scope)); err != nil || !info.IsDir() {
			t.Fatalf("dump made no %s directory: %v", scope, err)
		}
	}
}

// The revision a job read of an element note says nothing of the project note
// with the same key, and the reverse.
func seenRevisionsPerScope(t *testing.T, project Project) {
	other := jobOn(t, project, intent, "element")
	expect(t, other.write("pitfalls", "element v1"), 0, "")
	expect(t, other.in("project").write("pitfalls", "project v1"), 0, "")

	j := jobOn(t, project, intent, "element")
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, j.run("forget", "project/pitfalls"), 3, "read memory project/pitfalls before forgetting it")
	expect(t, j.in("project").write("pitfalls", "mine"), 3, "memory project/pitfalls already exists")
	expectContent(t, j.in("project"), "pitfalls", "project v1")

	expect(t, j.run("read", "--project", "pitfalls"), 0, "")
	expect(t, other.write("pitfalls", "element v2"), 0, "")
	expect(t, j.in("project").write("pitfalls", "project v1 and mine"), 0, "")
	expect(t, j.write("pitfalls", "element v1 and mine"), 3, "memory element/pitfalls changed since you read it")
	expectContent(t, j, "pitfalls", "element v2")
	expectContent(t, j.in("project"), "pitfalls", "project v1 and mine")
}

// The dream, as the dreaming workflow runs it on the delivered intent's
// element, merges the intent's element notes into the project notes it
// dumped, then forgets the element notes it consolidated. Another intent's
// notes are not its own.
func dreamPromotesElementNotes(t *testing.T, project Project) {
	agent := jobOn(t, project, intent, "element")
	expect(t, agent.write("decisions", "rooms are booked by the hour"), 0, "")
	expect(t, agent.write("pitfalls", "the calendar caches slots"), 0, "")
	expect(t, agent.in("project").write("conventions", "dates are ISO 8601"), 0, "")
	elsewhere := jobOn(t, project, "intent/rooms-13", "element")
	expect(t, elsewhere.write("decisions", "another intent"), 0, "")

	dream := agent.otherJob()
	dump := filepath.Join(dream.work, "dump")
	expect(t, dream.run("dump", dump), 0, "")
	var merged strings.Builder
	for _, path := range []string{"project/conventions.md", "element/decisions.md", "element/pitfalls.md"} {
		data, err := os.ReadFile(filepath.Join(dump, path))
		if err != nil {
			t.Fatal(err)
		}
		merged.Write(data)
	}
	if _, err := os.Stat(filepath.Join(dump, "element", "elsewhere.md")); err == nil {
		t.Fatal("the dream dumped another intent's notes")
	}

	expect(t, dream.run("write", "--project", "conventions", "Conventions", dream.file(merged.String())), 0, "")
	expect(t, dream.run("forget", "decisions"), 0, "")
	expect(t, dream.run("forget", "element/pitfalls"), 0, "")

	conventions, _ := project.Stored(t, "conventions")
	for _, want := range []string{"dates are ISO 8601", "booked by the hour", "caches slots"} {
		if !strings.Contains(conventions.Content, want) {
			t.Fatalf("project/conventions lacks %q: %q", want, conventions.Content)
		}
	}
	expectDeleted(t, agent, "decisions")
	expectDeleted(t, agent, "pitfalls")
	expectContent(t, elsewhere, "decisions", "another intent")
	r := agent.run("list")
	expect(t, r, 0, "")
	if r.stdout != "project/conventions: Conventions\n" {
		t.Fatalf("list printed %q", r.stdout)
	}
}

// A note an agent revised after the dream's dump is not forgotten unseen: the
// dream reads it again and merges the revision.
func consolidationMergesLateChanges(t *testing.T, project Project) {
	agent := jobOn(t, project, intent, "element")
	for key, note := range map[string]string{"note-1": "one", "note-2": "two", "note-3": "three"} {
		expect(t, agent.write(key, note), 0, "")
	}
	dream := agent.otherJob()
	dump := filepath.Join(dream.work, "dump")
	expect(t, dream.run("dump", dump), 0, "")
	var merged strings.Builder
	for _, key := range []string{"note-1", "note-2", "note-3"} {
		data, err := os.ReadFile(filepath.Join(dump, "element", key+".md"))
		if err != nil {
			t.Fatal(err)
		}
		merged.Write(data)
	}

	expect(t, agent.write("note-2", "two, revised"), 0, "")

	expect(t, dream.in("project").write("habits", merged.String()), 0, "")
	expect(t, dream.run("forget", "note-1"), 0, "")
	expect(t, dream.run("forget", "note-2"), 3, "memory element/note-2 changed since you read it")
	expect(t, dream.run("forget", "note-3"), 0, "")
	expectContent(t, agent, "note-2", "two, revised")

	r := dream.run("read", "note-2")
	expect(t, r, 0, "")
	expect(t, dream.in("project").write("habits", merged.String()+"# Title of note-2\n\n"+r.stdout), 0, "")
	expect(t, dream.run("forget", "note-2"), 0, "")

	habits, _ := project.Stored(t, "habits")
	if !strings.Contains(habits.Content, "two, revised") {
		t.Fatalf("habits lost the late revision: %q", habits.Content)
	}
	for _, key := range []string{"note-1", "note-2", "note-3"} {
		expectDeleted(t, agent, key)
	}
	r = agent.run("list")
	expect(t, r, 0, "")
	if r.stdout != "project/habits: Title of habits\n" {
		t.Fatalf("list printed %q", r.stdout)
	}
}

// The batch dream lists the intents whose notes changed since a time, the
// least recently changed first, and dumps an intent's notes with the keys of
// those changed since that time. It reads them only, and a job without the
// grant reads none.
func batchReadsChangedElements(t *testing.T, project Project) {
	first := jobOn(t, project, intent, "element")
	expect(t, first.write("decisions", "rooms are booked by the hour"), 0, "")
	expect(t, first.write("pitfalls", "the calendar caches slots"), 0, "")
	second := jobOn(t, project, "intent/rooms-13", "element")
	expect(t, second.write("decisions", "rooms have a capacity"), 0, "")
	topic := jobOn(t, project, "topic/ideas", "element")
	expect(t, topic.write("answers", "not an intent"), 0, "")

	batch := batchJob(t, project, "dreaming/batch", "intent")
	expect(t, first.in("project").write("habits", "shared habits"), 0, "")
	habits := filepath.Join(batch.work, "habits")
	expect(t, batch.run("dump", "--project", habits), 0, "")
	expectFile(t, filepath.Join(habits, "project/habits.md"), "# Title of habits\n\nshared habits\n")
	elements := func(args ...string) [][]string {
		t.Helper()
		r := batch.run(append([]string{"elements", "intent"}, args...)...)
		expect(t, r, 0, "")
		var rows [][]string
		for line := range strings.Lines(r.stdout) {
			rows = append(rows, strings.Split(strings.TrimSuffix(line, "\n"), "\t"))
		}
		return rows
	}
	rows := elements()
	if len(rows) != 2 || rows[0][0] != "rooms-12" || rows[0][2] != "2" || rows[1][0] != "rooms-13" || rows[1][2] != "1" {
		t.Fatalf("elements printed %q", rows)
	}
	after := rows[0][1]
	if rows = elements(after); len(rows) != 1 || rows[0][0] != "rooms-13" {
		t.Fatalf("elements changed after %s: %q", after, rows)
	}

	dump := filepath.Join(batch.work, "rooms-12")
	expect(t, batch.run("dump-element", "intent", "rooms-12", dump), 0, "")
	expectFile(t, filepath.Join(dump, "decisions.md"), "# Title of decisions\n\nrooms are booked by the hour\n")
	expectFile(t, filepath.Join(dump, "pitfalls.md"), "# Title of pitfalls\n\nthe calendar caches slots\n")
	expectFile(t, filepath.Join(dump, "changed.txt"), "decisions\npitfalls\n")

	reviser := first.otherJob()
	expect(t, reviser.run("read", "pitfalls"), 0, "")
	expect(t, reviser.write("pitfalls", "the calendar caches slots for a minute"), 0, "")
	if rows = elements(after); len(rows) != 2 || rows[0][0] != "rooms-13" || rows[1][0] != "rooms-12" {
		t.Fatalf("elements changed after %s, once rooms-12 changed again: %q", after, rows)
	}
	again := filepath.Join(batch.work, "again")
	expect(t, batch.run("dump-element", "intent", "rooms-12", again, after), 0, "")
	expectFile(t, filepath.Join(again, "decisions.md"), "# Title of decisions\n\nrooms are booked by the hour\n")
	expectFile(t, filepath.Join(again, "pitfalls.md"), "# Title of pitfalls\n\nthe calendar caches slots for a minute\n")
	expectFile(t, filepath.Join(again, "changed.txt"), "pitfalls\n")
	expectContent(t, first, "decisions", "rooms are booked by the hour")

	expect(t, batch.run("elements", "topic"), 1, "memory.sh: cannot list the elements of type topic")
	expect(t, batch.run("dump-element", "intent", "rooms-12", again, "yesterday"), 1, "memory.sh: invalid time 'yesterday'")
	plain := jobOn(t, project, "dreaming/batch", "element")
	expect(t, plain.run("elements", "intent"), 1, "memory.sh: cannot list the elements of type intent")
	expect(t, plain.run("dump-element", "intent", "rooms-12", filepath.Join(plain.work, "dump")), 1,
		"memory.sh: cannot list the memories of element intent/rooms-12")
}

func expectFile(t *testing.T, path, content string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != content {
		t.Fatalf("%s = %q (%v), want %q", path, data, err, content)
	}
}

// When ordos cannot be reached, every command fails instead of looking like
// an empty memory.
func reportsUnreachableOrdos(t *testing.T, project Project) {
	j := newJob(t, project)
	expect(t, j.write("pitfalls", "careful"), 0, "")
	j.down = true
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "memory.sh: cannot list the memories"},
		{[]string{"read", "project/pitfalls"}, "memory.sh: cannot read memory project/pitfalls"},
		{[]string{"read", "pitfalls"}, "memory.sh: cannot read memory element/pitfalls"},
		{[]string{"dump", filepath.Join(j.work, "dump")}, "memory.sh: cannot list the memories"},
		{[]string{"write", "notes", "Notes", j.file("x")}, "memory.sh: cannot read memory element/notes"},
		{[]string{"write", "--project", "notes", "Notes", j.file("x")}, "memory.sh: cannot read memory project/notes"},
	} {
		r := j.run(c.args...)
		expect(t, r, 1, c.want)
		if !strings.Contains(r.stderr, "connection refused") {
			t.Fatalf("%v hides ordos' error: %q", c.args, r.stderr)
		}
		if r.stdout != "" {
			t.Fatalf("%v printed %q", c.args, r.stdout)
		}
	}
}

// A refusal other than a revision conflict is a failure, not a refusal to merge.
func reportsOtherWriteFailures(t *testing.T, project Project) {
	j := newJob(t, project)
	expect(t, j.run("read", "project/pitfalls"), 0, "")
	j.down = true
	expect(t, j.write("pitfalls", "careful"), 1, "memory.sh: cannot change memory project/pitfalls")
	if _, ok := j.stored("pitfalls"); ok {
		t.Fatal("memory written while ordos was unreachable")
	}
}

func rejectsInvalidArguments(t *testing.T, project Project) {
	j := newJob(t, project)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"read", "Pitfalls"}, "invalid key 'Pitfalls'"},
		{[]string{"read", "../escape"}, "invalid key '../escape'"},
		{[]string{"read", "--key"}, "invalid key '--key'"},
		{[]string{"read", "--project"}, "invalid key '--project'"},
		{[]string{"read", "project/"}, "invalid key ''"},
		{[]string{"read", "project/a/b"}, "invalid key 'a/b'"},
		{[]string{"read", "--project", "element/pitfalls"}, "--project names a project note, not 'element/pitfalls'"},
		{[]string{"read"}, "usage: memory.sh read [--project] NOTE"},
		{[]string{"read", "pitfalls", "proofs"}, "usage: memory.sh read [--project] NOTE"},
		{[]string{"write", "pitfalls", "Title"}, "usage: memory.sh write [--project] NOTE TITLE FILE"},
		{[]string{"write", "--project", "pitfalls", "Title"}, "usage: memory.sh write [--project] NOTE TITLE FILE"},
		{[]string{"write", "pitfalls", "Title", filepath.Join(j.work, "missing.md")}, "no such file"},
		{[]string{"forget", "a/b"}, "invalid key 'a/b'"},
		{[]string{"forget"}, "usage: memory.sh forget [--project] NOTE"},
		{[]string{"dump"}, "usage: memory.sh dump [--project] DIR"},
		{[]string{"elements"}, "usage: memory.sh elements TYPE [AFTER]"},
		{[]string{"elements", "Intent"}, "invalid key 'Intent'"},
		{[]string{"dump-element", "intent", "rooms-12"}, "usage: memory.sh dump-element TYPE ID DIR [AFTER]"},
		{[]string{"dump-element", "intent", "../escape", filepath.Join(j.work, "dump")}, "invalid key '../escape'"},
	} {
		expect(t, j.run(c.args...), 1, c.want)
	}
	if all, _ := j.project.Requests(); all != 0 {
		t.Fatalf("invalid arguments sent %d requests to ordos", all)
	}
}
