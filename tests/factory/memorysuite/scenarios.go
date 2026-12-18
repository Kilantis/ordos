package memorysuite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Scenarios plays memory.sh's revision rules, one or two jobs at a time, on a
// new project from OPEN for each scenario.
func Scenarios(t *testing.T, open Open) {
	for _, scenario := range []struct {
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
		{"ConsolidationMergesLateChanges", consolidationMergesLateChanges},
		{"ReportsUnreachableOrdos", reportsUnreachableOrdos},
		{"ReportsOtherWriteFailures", reportsOtherWriteFailures},
		{"RejectsInvalidArguments", rejectsInvalidArguments},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			scenario.play(t, newJob(t, open(t)))
		})
	}
}

func writeNewKeyWithoutRead(t *testing.T, j *job) {
	expect(t, j.write("pitfalls", "first"), 0, "")
	expectContent(t, j, "pitfalls", "first")
	// The job remembers the revision it created and can replace it.
	expect(t, j.write("pitfalls", "second"), 0, "")
	expectContent(t, j, "pitfalls", "second")
}

func writeRefusesExistingKeyNeverRead(t *testing.T, j *job) {
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	r := j.write("pitfalls", "mine")
	expect(t, r, 3, "memory pitfalls already exists: run 'memory.sh read pitfalls'")
	expectContent(t, j, "pitfalls", "theirs")
	if n := j.mutations(); n != 1 {
		t.Fatalf("%d mutations, want only the other job's", n)
	}
}

func readThenWriteReplaces(t *testing.T, j *job) {
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	r := j.run("read", "pitfalls")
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
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, other.write("pitfalls", "v2 by the other job"), 0, "")

	r := j.write("pitfalls", "v1 and mine")
	expect(t, r, 3, "memory pitfalls changed since you read it")
	if !strings.Contains(r.stderr, "REVISION_CONFLICT") {
		t.Fatalf("stderr does not show ordos' refusal: %q", r.stderr)
	}
	expectContent(t, j, "pitfalls", "v2 by the other job")

	// Reading again gives the job the current revision.
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, j.write("pitfalls", "v2 and mine"), 0, "")
	expectContent(t, j, "pitfalls", "v2 and mine")
}

func writeRefusesKeyCreatedSinceRead(t *testing.T, j *job) {
	r := j.run("read", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "" {
		t.Fatalf("read of an absent memory printed %q", r.stdout)
	}
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	expect(t, j.write("pitfalls", "mine"), 3, "memory pitfalls was created since you read it")
	expectContent(t, j, "pitfalls", "theirs")
}

func writeRefusesDeletedKey(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "old"), 0, "")
	expect(t, other.run("forget", "pitfalls"), 0, "")

	expect(t, j.write("pitfalls", "new"), 3, "memory pitfalls was deleted earlier and cannot be recreated under this key")
	expectDeleted(t, j, "pitfalls")
}

func forget(t *testing.T, j *job) {
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	expect(t, j.run("forget", "pitfalls"), 3, "read memory pitfalls before forgetting it")
	expectContent(t, j, "pitfalls", "theirs")

	expect(t, j.run("read", "pitfalls"), 0, "")
	r := j.run("forget", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "memory pitfalls forgotten\n" {
		t.Fatalf("forget printed %q", r.stdout)
	}
	expectDeleted(t, j, "pitfalls")
}

func forgetAbsentKey(t *testing.T, j *job) {
	expect(t, j.run("read", "pitfalls"), 0, "")
	r := j.run("forget", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "memory pitfalls does not exist\n" || j.mutations() != 0 {
		t.Fatalf("forget printed %q after %d mutations", r.stdout, j.mutations())
	}
}

func forgetRefusesChangeSinceRead(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "v1"), 0, "")
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, other.write("pitfalls", "v2"), 0, "")

	expect(t, j.run("forget", "pitfalls"), 3, "memory pitfalls changed since you read it")
	expectContent(t, j, "pitfalls", "v2")
}

func dumpRemembersRevisions(t *testing.T, j *job) {
	other := j.otherJob()
	expect(t, other.write("pitfalls", "careful"), 0, "")
	expect(t, other.write("proofs", "screenshots"), 0, "")

	dir := filepath.Join(j.work, "dump")
	expect(t, j.run("dump", dir), 0, "")
	data, err := os.ReadFile(filepath.Join(dir, "pitfalls.md"))
	if err != nil || string(data) != "# Title of pitfalls\n\ncareful\n" {
		t.Fatalf("pitfalls.md = %q, %v", data, err)
	}
	// Dumped memories may be rewritten and forgotten without another read.
	expect(t, j.write("pitfalls", "more careful"), 0, "")
	expectContent(t, j, "pitfalls", "more careful")
	expect(t, j.run("forget", "proofs"), 0, "")
	expectDeleted(t, j, "proofs")
}

func list(t *testing.T, j *job) {
	expect(t, j.write("pitfalls", "careful"), 0, "")
	expect(t, j.write("proofs", "screenshots"), 0, "")
	r := j.run("list")
	expect(t, r, 0, "")
	if r.stdout != "pitfalls: Title of pitfalls\nproofs: Title of proofs\n" {
		t.Fatalf("list printed %q", r.stdout)
	}
}

// A consolidation, as the dreaming workflow runs it, merges the notes it
// dumped into one memory and forgets them. A note an agent revised after the
// dump is not forgotten unseen: the consolidation reads it again and merges
// the revision.
func consolidationMergesLateChanges(t *testing.T, agent *job) {
	for key, note := range map[string]string{"note-1": "one", "note-2": "two", "note-3": "three"} {
		expect(t, agent.write(key, note), 0, "")
	}
	consolidation := agent.otherJob()
	dump := filepath.Join(consolidation.work, "dump")
	expect(t, consolidation.run("dump", dump), 0, "")
	var merged strings.Builder
	for _, key := range []string{"note-1", "note-2", "note-3"} {
		data, err := os.ReadFile(filepath.Join(dump, key+".md"))
		if err != nil {
			t.Fatal(err)
		}
		merged.Write(data)
	}

	expect(t, agent.write("note-2", "two, revised"), 0, "")

	expect(t, consolidation.write("habits", merged.String()), 0, "")
	expect(t, consolidation.run("forget", "note-1"), 0, "")
	expect(t, consolidation.run("forget", "note-2"), 3, "memory note-2 changed since you read it")
	expect(t, consolidation.run("forget", "note-3"), 0, "")
	expectContent(t, agent, "note-2", "two, revised")

	r := consolidation.run("read", "note-2")
	expect(t, r, 0, "")
	expect(t, consolidation.write("habits", merged.String()+"# Title of note-2\n\n"+r.stdout), 0, "")
	expect(t, consolidation.run("forget", "note-2"), 0, "")

	habits, _ := agent.stored("habits")
	if !strings.Contains(habits.Content, "two, revised") {
		t.Fatalf("habits lost the late revision: %q", habits.Content)
	}
	for _, key := range []string{"note-1", "note-2", "note-3"} {
		expectDeleted(t, agent, key)
	}
	r = agent.run("list")
	expect(t, r, 0, "")
	if r.stdout != "habits: Title of habits\n" {
		t.Fatalf("list printed %q", r.stdout)
	}
}

// When ordos cannot be reached, every command fails instead of looking like
// an empty memory.
func reportsUnreachableOrdos(t *testing.T, j *job) {
	expect(t, j.write("pitfalls", "careful"), 0, "")
	j.down = true
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "memory.sh: cannot list the memories"},
		{[]string{"read", "pitfalls"}, "memory.sh: cannot read memory pitfalls"},
		{[]string{"dump", filepath.Join(j.work, "dump")}, "memory.sh: cannot list the memories"},
		{[]string{"write", "notes", "Notes", j.file("x")}, "memory.sh: cannot read memory notes"},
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
func reportsOtherWriteFailures(t *testing.T, j *job) {
	expect(t, j.run("read", "pitfalls"), 0, "")
	j.down = true
	expect(t, j.write("pitfalls", "careful"), 1, "memory.sh: cannot change memory pitfalls")
	if _, ok := j.stored("pitfalls"); ok {
		t.Fatal("memory written while ordos was unreachable")
	}
}

func rejectsInvalidArguments(t *testing.T, j *job) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"read", "Pitfalls"}, "invalid key 'Pitfalls'"},
		{[]string{"read", "../escape"}, "invalid key '../escape'"},
		{[]string{"read", "--key"}, "invalid key '--key'"},
		{[]string{"read"}, "usage: memory.sh read KEY"},
		{[]string{"write", "pitfalls", "Title"}, "usage: memory.sh write KEY TITLE FILE"},
		{[]string{"write", "pitfalls", "Title", filepath.Join(j.work, "missing.md")}, "no such file"},
		{[]string{"forget", "a/b"}, "invalid key 'a/b'"},
		{[]string{"dump"}, "usage: memory.sh dump DIR"},
	} {
		expect(t, j.run(c.args...), 1, c.want)
	}
	if all, _ := j.project.Requests(); all != 0 {
		t.Fatalf("invalid arguments sent %d requests to ordos", all)
	}
}
