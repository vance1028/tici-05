// Package audit is the append-only journal a regulator reads when it wants to know what
// this service did and in what order.
//
// Records are written one JSON object per line through a buffered writer, because a
// journal that hits the disk once per record turns every handover into a synchronous
// write. Buffering means a record that has been appended is not yet a record that has
// been kept: only Flush or Close puts it where a reader can find it. Any path that leaves
// the process has to go through one of those two first - and a deferred Close is not one
// of those paths, because a process that leaves through os.Exit runs no deferred calls at
// all. The record that says why the service stopped is exactly the one that will be lost
// that way.
//
// Every record carries the digest of its own canonical bytes chained onto the digest of
// the record before it, so a journal that has been edited after the fact can be caught by
// replaying it.
package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strconv"

	"tici/internal/chain"
	"tici/internal/errs"
)

// The kinds of record the journal carries.
const (
	// KindBoot is written once when the service starts.
	KindBoot = "boot"
	// KindTransfer is written for every handover of a pack.
	KindTransfer = "transfer"
	// KindManifest is written when a transfer manifest is filed.
	KindManifest = "manifest"
	// KindSelfCheckFailed is written when the journal's own chain does not hold up. It
	// is the last thing the service does before it stops, and it is the only record
	// anybody will have to go on afterwards.
	KindSelfCheckFailed = "selfcheck_failed"
)

// Record is one line of the journal.
type Record struct {
	// Seq counts from 1 in the order records were appended.
	Seq    int    `json:"seq"`
	Kind   string `json:"kind"`
	PackID string `json:"pack_id,omitempty"`
	Note   string `json:"note,omitempty"`
	// Prev is the digest of the record before this one, or chain.Root for the first.
	Prev string `json:"prev"`
	// Digest is the digest of this record's canonical bytes.
	Digest string `json:"digest"`
}

// canonical writes one record in the form its digest is taken over. The digest field
// itself is not part of it.
func canonical(r Record) []byte {
	var b bytes.Buffer
	b.WriteString("tici-audit/1")
	field(&b, "seq", strconv.Itoa(r.Seq))
	field(&b, "kind", r.Kind)
	field(&b, "pack", r.PackID)
	field(&b, "note", r.Note)
	field(&b, "prev", r.Prev)
	return b.Bytes()
}

func field(b *bytes.Buffer, name, value string) {
	b.WriteByte('|')
	b.WriteString(name)
	b.WriteByte('=')
	b.WriteString(value)
}

// Journal is an open append-only journal.
type Journal struct {
	path string
	file *os.File
	w    *bufio.Writer
	seq  int
	head string
	// pending counts records appended since the last time the buffer was emptied.
	pending int
	closed  bool
}

// bufferBytes is how much the journal buffers before it writes through of its own accord.
// It is comfortably larger than a handful of records, so a short run keeps everything in
// memory until it is told otherwise.
const bufferBytes = 16 << 10

// Open opens a journal for appending, reading whatever is already in it so that the next
// record continues the chain.
//
// A journal that does not exist yet is created. A journal whose existing content does not
// hold up is still opened - saying so is the caller's job, and saying so is usually the
// last useful thing a caller can do.
func Open(path string) (*Journal, error) {
	if path == "" {
		return nil, errs.New(errs.CodeBadRequest, "no journal path was given")
	}
	// Whatever is already there is read only to find out where the chain stands. A
	// journal whose content does not hold up is still opened and still continued from
	// its end, so that nothing already written is overwritten; saying that it does not
	// hold up is the caller's job.
	existing, _ := Replay(path)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, err, "cannot open the journal at %s", path)
	}
	j := &Journal{
		path: path,
		file: file,
		w:    bufio.NewWriterSize(file, bufferBytes),
		seq:  len(existing),
		head: chain.Root,
	}
	if len(existing) > 0 {
		j.head = existing[len(existing)-1].Digest
	}
	return j, nil
}

// Path is where the journal lives.
func (j *Journal) Path() string {
	return j.path
}

// Len is how many records the journal holds, counting the ones not written through yet.
func (j *Journal) Len() int {
	return j.seq
}

// Pending is how many appended records are still only in memory.
func (j *Journal) Pending() int {
	return j.pending
}

// Head is the digest the journal currently ends on.
func (j *Journal) Head() string {
	return j.head
}

// Append adds one record to the journal.
//
// It fills in the sequence number, the link to the record before it and its digest. The
// record is buffered: it is not on disk until Flush or Close says so.
func (j *Journal) Append(r Record) (Record, error) {
	if j.closed {
		return Record{}, errs.New(errs.CodeConflict, "the journal at %s is closed", j.path)
	}
	if r.Kind == "" {
		return Record{}, errs.New(errs.CodeBadRequest, "a journal record needs a kind")
	}
	r.Seq = j.seq + 1
	r.Prev = j.head
	r.Digest = chain.Digest(canonical(r))

	line, err := json.Marshal(r)
	if err != nil {
		return Record{}, errs.Wrap(errs.CodeInternal, err, "cannot write journal record %d", r.Seq)
	}
	if _, err := j.w.Write(append(line, '\n')); err != nil {
		return Record{}, errs.Wrap(errs.CodeInternal, err, "cannot write journal record %d", r.Seq)
	}
	j.seq = r.Seq
	j.head = r.Digest
	j.pending++
	return r, nil
}

// Flush puts everything appended so far where a reader can find it.
func (j *Journal) Flush() error {
	if j.closed {
		return nil
	}
	if err := j.w.Flush(); err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot flush the journal at %s", j.path)
	}
	if err := j.file.Sync(); err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot sync the journal at %s", j.path)
	}
	j.pending = 0
	return nil
}

// Close flushes and closes the journal. It is safe to call more than once.
func (j *Journal) Close() error {
	if j.closed {
		return nil
	}
	err := j.Flush()
	j.closed = true
	if cerr := j.file.Close(); cerr != nil && err == nil {
		err = errs.Wrap(errs.CodeInternal, cerr, "cannot close the journal at %s", j.path)
	}
	return err
}

// Replay reads a journal back. A journal that is not there yet reads as empty.
func Replay(path string) ([]Record, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, err, "cannot read the journal at %s", path)
	}
	out := make([]Record, 0, 16)
	for n, line := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(line, &r); err != nil {
			return out, errs.Wrap(errs.CodeUnprocessable, err,
				"journal line %d at %s cannot be read", n+1, path)
		}
		out = append(out, r)
	}
	return out, nil
}

// Check verifies a replayed journal against itself: the sequence numbers run 1, 2, 3
// without a gap, each record is chained onto the one before it, and each record's digest
// is the digest of its own bytes.
func Check(records []Record) error {
	prev := chain.Root
	for i, r := range records {
		if r.Seq != i+1 {
			return errs.New(errs.CodeUnprocessable,
				"journal record %d is numbered %d", i+1, r.Seq)
		}
		if r.Prev != prev {
			return errs.New(errs.CodeUnprocessable,
				"journal record %d is chained onto %s, want %s", r.Seq, shorten(r.Prev), shorten(prev))
		}
		if got := chain.Digest(canonical(r)); got != r.Digest {
			return errs.New(errs.CodeUnprocessable,
				"journal record %d carries digest %s but its bytes digest to %s",
				r.Seq, shorten(r.Digest), shorten(got))
		}
		prev = r.Digest
	}
	return nil
}

// Verify replays a journal and checks it in one step.
func Verify(path string) ([]Record, error) {
	records, err := Replay(path)
	if err != nil {
		return records, err
	}
	return records, Check(records)
}

// shorten trims a digest to the first eight characters, which is what the logs print.
func shorten(digest string) string {
	if len(digest) <= 8 {
		return digest
	}
	return digest[:8]
}
