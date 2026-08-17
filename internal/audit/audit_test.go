package audit

import (
	"os"
	"path/filepath"
	"testing"

	"tici/internal/chain"
	"tici/internal/errs"
)

func journalPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "audit.jsonl")
}

func TestOpenAJournalThatIsNotThereYet(t *testing.T) {
	path := journalPath(t)
	j, err := Open(path)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	defer j.Close()
	if j.Len() != 0 {
		t.Fatalf("a fresh journal holds %d records", j.Len())
	}
	if j.Head() != chain.Root {
		t.Fatalf("a fresh journal ends on %s, want the root", j.Head())
	}
	if j.Path() != path {
		t.Fatalf("Path = %q, want %q", j.Path(), path)
	}
}

func TestOpenWithoutAPath(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatalf("opening a journal with no path reported nothing wrong")
	} else if got := errs.CodeOf(err); got != errs.CodeBadRequest {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeBadRequest)
	}
}

func TestAppendChainsAndNumbersTheRecords(t *testing.T) {
	j, err := Open(journalPath(t))
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	defer j.Close()

	first, err := j.Append(Record{Kind: KindBoot, Note: "port 56421"})
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if first.Seq != 1 || first.Prev != chain.Root || first.Digest == "" {
		t.Fatalf("first record = %+v", first)
	}
	second, err := j.Append(Record{Kind: KindTransfer, PackID: "pack-a1"})
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if second.Seq != 2 {
		t.Fatalf("second record is numbered %d", second.Seq)
	}
	if second.Prev != first.Digest {
		t.Fatalf("the second record is chained onto %s, want %s", second.Prev, first.Digest)
	}
	if j.Head() != second.Digest {
		t.Fatalf("the journal ends on %s, want %s", j.Head(), second.Digest)
	}
	if j.Len() != 2 {
		t.Fatalf("the journal holds %d records, want 2", j.Len())
	}
}

func TestAppendNeedsAKind(t *testing.T) {
	j, err := Open(journalPath(t))
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	defer j.Close()
	if _, err := j.Append(Record{PackID: "pack-a1"}); err == nil {
		t.Fatalf("a record with no kind was accepted")
	} else if got := errs.CodeOf(err); got != errs.CodeBadRequest {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeBadRequest)
	}
}

func TestAppendedRecordsAreNotKeptUntilTheyAreFlushed(t *testing.T) {
	path := journalPath(t)
	j, err := Open(path)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	defer j.Close()

	if _, err := j.Append(Record{Kind: KindBoot}); err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if j.Pending() != 1 {
		t.Fatalf("%d records are waiting, want 1", j.Pending())
	}
	// This is the whole reason the flush matters: nothing is on disk yet.
	if records, err := Replay(path); err != nil || len(records) != 0 {
		t.Fatalf("an unflushed journal read back %d records (err %v)", len(records), err)
	}
	if err := j.Flush(); err != nil {
		t.Fatalf("cannot flush: %v", err)
	}
	if j.Pending() != 0 {
		t.Fatalf("%d records are still waiting after a flush", j.Pending())
	}
	records, err := Replay(path)
	if err != nil || len(records) != 1 {
		t.Fatalf("a flushed journal read back %d records (err %v)", len(records), err)
	}
}

func TestCloseIsSafeToCallTwiceAndRefusesLaterAppends(t *testing.T) {
	j, err := Open(journalPath(t))
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if _, err := j.Append(Record{Kind: KindBoot}); err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("cannot close: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("closing twice reported %v", err)
	}
	if _, err := j.Append(Record{Kind: KindBoot}); err == nil {
		t.Fatalf("a closed journal took another record")
	} else if got := errs.CodeOf(err); got != errs.CodeConflict {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeConflict)
	}
}

func TestReopeningContinuesTheChain(t *testing.T) {
	path := journalPath(t)
	first, err := Open(path)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if _, err := first.Append(Record{Kind: KindBoot}); err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if _, err := first.Append(Record{Kind: KindTransfer, PackID: "pack-a1"}); err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("cannot close: %v", err)
	}

	second, err := Open(path)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	defer second.Close()
	if second.Len() != 2 {
		t.Fatalf("the reopened journal holds %d records, want 2", second.Len())
	}
	third, err := second.Append(Record{Kind: KindManifest, PackID: "pack-a4"})
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if third.Seq != 3 {
		t.Fatalf("the next record is numbered %d, want 3", third.Seq)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("cannot close: %v", err)
	}
	records, err := Verify(path)
	if err != nil {
		t.Fatalf("the journal does not hold up after being reopened: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("the journal holds %d records, want 3", len(records))
	}
}

func TestReplayOfAJournalThatIsNotThereIsEmpty(t *testing.T) {
	records, err := Replay(filepath.Join(t.TempDir(), "nothing-here.jsonl"))
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("read back %d records", len(records))
	}
}

func TestReplayOfALineThatCannotBeRead(t *testing.T) {
	path := journalPath(t)
	if err := os.WriteFile(path, []byte("not json at all\n"), 0o644); err != nil {
		t.Fatalf("cannot lay down a journal: %v", err)
	}
	if _, err := Replay(path); err == nil {
		t.Fatalf("a journal of nonsense read back cleanly")
	} else if got := errs.CodeOf(err); got != errs.CodeUnprocessable {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeUnprocessable)
	}
}

func TestCheckCatchesAJournalThatWasEdited(t *testing.T) {
	path := journalPath(t)
	j, err := Open(path)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	for _, kind := range []string{KindBoot, KindTransfer, KindManifest} {
		if _, err := j.Append(Record{Kind: kind, PackID: "pack-a1"}); err != nil {
			t.Fatalf("unexpected failure: %v", err)
		}
	}
	if err := j.Close(); err != nil {
		t.Fatalf("cannot close: %v", err)
	}
	if _, err := Verify(path); err != nil {
		t.Fatalf("a journal written by this package does not hold up: %v", err)
	}

	records, err := Replay(path)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	// Change what a record says without changing its digest.
	edited := append([]Record(nil), records...)
	edited[1].Note = "somebody else took it"
	if err := Check(edited); err == nil {
		t.Fatalf("an edited record was not caught")
	}
	// Drop a record out of the middle.
	gapped := []Record{records[0], records[2]}
	if err := Check(gapped); err == nil {
		t.Fatalf("a missing record was not caught")
	}
	// Break the linkage.
	relinked := append([]Record(nil), records...)
	relinked[2].Prev = chain.Root
	if err := Check(relinked); err == nil {
		t.Fatalf("a broken link was not caught")
	}
	if err := Check(nil); err != nil {
		t.Fatalf("an empty journal does not hold up: %v", err)
	}
}
