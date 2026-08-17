package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tici/internal/audit"
)

// The journal is buffered, so an appended record is not yet a kept record. Every path that
// leaves the process has to put the buffer where a reader can find it first - and a deferred
// Close is not such a path, because a process that leaves through os.Exit runs no deferred
// calls at all. The records lost that way are exactly the ones nobody can do without: the
// service writes down why it is refusing to serve and then stops, and if that record never
// reaches the journal the operator is left with a process that exited 1 and a journal that
// says nothing.

// childEnvVar tells a re-executed test binary to run the service instead of the test.
const childEnvVar = "TICI_EXIT_CHILD"

// tamperedLine is a journal record whose digest is not the digest of its own bytes, which is
// what the startup self-check is there to catch.
const tamperedLine = `{"seq":1,"kind":"transfer","pack_id":"pack-a1","note":"handover",` +
	`"prev":"0000000000000000000000000000000000000000000000000000000000000000",` +
	`"digest":"1111111111111111111111111111111111111111111111111111111111111111"}`

// runService re-executes this test binary as the service, with the journal and port given,
// and hands back the exit code and everything it printed.
func runService(t *testing.T, testName, journalPath, port string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$")
	cmd.Env = append(os.Environ(),
		childEnvVar+"=1",
		"TICI_JOURNAL="+journalPath,
		"PORT="+port,
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out)
	}
	t.Fatalf("could not run the service: %v (output %s)", err, out)
	return -1, ""
}

// asChild runs the service and reports whether this process is the child. Every test that
// re-executes the binary starts with it.
func asChild() bool {
	if os.Getenv(childEnvVar) != "1" {
		return false
	}
	main()
	return true
}

func TestExitWritesDownWhyItStoppedBeforeItStops(t *testing.T) {
	if asChild() {
		return
	}
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(path, []byte(tamperedLine+"\n"), 0o644); err != nil {
		t.Fatalf("could not lay down a tampered journal: %v", err)
	}

	code, output := runService(t, "TestExitWritesDownWhyItStoppedBeforeItStops", path, "0")
	if code != 1 {
		t.Fatalf("the service exited %d on a journal that does not hold up, want 1 (output %s)",
			code, output)
	}
	if !strings.Contains(output, "self-check failed") {
		t.Fatalf("the service did not say the self-check failed; it printed %s", output)
	}

	records, err := audit.Replay(path)
	if err != nil {
		t.Fatalf("the journal cannot be read back: %v", err)
	}
	if len(records) == 0 {
		t.Fatalf("the journal is empty")
	}
	last := records[len(records)-1]
	if last.Kind != audit.KindSelfCheckFailed {
		kinds := make([]string, 0, len(records))
		for _, r := range records {
			kinds = append(kinds, r.Kind)
		}
		t.Fatalf("the journal ends on a %q record, want %q; the whole journal is %v",
			last.Kind, audit.KindSelfCheckFailed, kinds)
	}
	if last.Note == "" {
		t.Fatalf("the service stopped and wrote down no reason")
	}
}

func TestExitKeepsEveryRecordItAppended(t *testing.T) {
	if asChild() {
		return
	}
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(path, []byte(tamperedLine+"\n"), 0o644); err != nil {
		t.Fatalf("could not lay down a tampered journal: %v", err)
	}

	code, output := runService(t, "TestExitKeepsEveryRecordItAppended", path, "0")
	if code != 1 {
		t.Fatalf("the service exited %d, want 1 (output %s)", code, output)
	}

	records, err := audit.Replay(path)
	if err != nil {
		t.Fatalf("the journal cannot be read back: %v", err)
	}
	// The one that was already there, plus the boot record, plus the reason it stopped.
	if len(records) != 3 {
		kinds := make([]string, 0, len(records))
		for _, r := range records {
			kinds = append(kinds, r.Kind)
		}
		t.Fatalf("the journal holds %d records %v, want 3: the tampered one, a %q and a %q",
			len(records), kinds, audit.KindBoot, audit.KindSelfCheckFailed)
	}
	if records[1].Kind != audit.KindBoot {
		t.Fatalf("record 2 is a %q, want %q", records[1].Kind, audit.KindBoot)
	}
	if records[2].Kind != audit.KindSelfCheckFailed {
		t.Fatalf("record 3 is a %q, want %q", records[2].Kind, audit.KindSelfCheckFailed)
	}
	// What was appended has to be chained onto what was there and onto each other.
	if records[1].Prev != records[0].Digest {
		t.Fatalf("the boot record is chained onto %s, want %s",
			records[1].Prev[:8], records[0].Digest[:8])
	}
	if records[2].Prev != records[1].Digest {
		t.Fatalf("the self-check record is chained onto %s, want %s",
			records[2].Prev[:8], records[1].Digest[:8])
	}
}

// A journal that cannot be opened at all leaves nothing to keep, so the service simply says
// so and stops. This passes either way and is the control.
func TestExitOnAJournalThatCannotBeOpenedIsTheControl(t *testing.T) {
	if asChild() {
		return
	}
	// A directory is not a journal.
	dir := t.TempDir()
	code, output := runService(t, "TestExitOnAJournalThatCannotBeOpenedIsTheControl", dir, "0")
	if code != 1 {
		t.Fatalf("the service exited %d, want 1 (output %s)", code, output)
	}
	if !strings.Contains(output, "cannot open the audit journal") {
		t.Fatalf("the service did not say it could not open the journal; it printed %s", output)
	}
}

// The journal itself keeps what it is told to keep: append, close, read it back. This is
// about the journal rather than about how the process leaves, so it passes either way and is
// the control.
func TestExitJournalKeepsWhatWasClosedIsTheControl(t *testing.T) {
	if asChild() {
		return
	}
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	journal, err := audit.Open(path)
	if err != nil {
		t.Fatalf("cannot open a journal: %v", err)
	}
	for _, kind := range []string{audit.KindBoot, audit.KindTransfer} {
		if _, err := journal.Append(audit.Record{Kind: kind, PackID: "pack-a1"}); err != nil {
			t.Fatalf("cannot append a %q record: %v", kind, err)
		}
	}
	if journal.Pending() != 2 {
		t.Fatalf("%d records are waiting to be written, want 2", journal.Pending())
	}
	if err := journal.Close(); err != nil {
		t.Fatalf("cannot close the journal: %v", err)
	}
	records, err := audit.Verify(path)
	if err != nil {
		t.Fatalf("the closed journal does not hold up: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("the closed journal holds %d records, want 2", len(records))
	}
}
