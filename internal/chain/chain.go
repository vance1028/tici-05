// Package chain seals a pack's chain of custody so that a later reader can prove
// nothing in it was altered.
//
// Each handover is written out in a canonical form - the same fields, in the same order,
// with the same separators, no maps and no floating point - and the digest of those bytes
// is chained onto the digest of the handover before it. A reader is given both the bytes
// and the digest and can recompute one from the other, which is the whole point: the
// digest alone proves nothing if the bytes it was taken over are not the bytes handed
// back.
//
// One buffer is reused for every record, because sealing a long chain otherwise
// allocates a payload's worth of memory per handover. A reused buffer hands out a window
// onto storage it still owns, so what comes out of it has to be copied before the next
// record is written; keep the window instead and every record ends up displaying
// whichever record was written into that storage last, while its digest - taken while the
// bytes were still right - goes on looking perfectly correct.
package chain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"tici/internal/errs"
	"tici/internal/model"
)

// Root is the digest a chain starts from, before any handover has happened.
const Root = "0000000000000000000000000000000000000000000000000000000000000000"

// Sealed is one handover, its canonical bytes, and the digest chained onto the one
// before it.
type Sealed struct {
	Seq int `json:"seq"`
	// Payload is the canonical bytes this seal was taken over.
	Payload []byte `json:"payload"`
	// Digest is the hex digest of Payload.
	Digest string `json:"digest"`
	// Prev is the digest of the handover before this one, or Root for the first.
	Prev string `json:"prev"`
}

// Sealer seals chains. It is not safe for concurrent use: it owns one buffer.
type Sealer struct {
	buf bytes.Buffer
}

// NewSealer builds a sealer.
func NewSealer() *Sealer {
	return &Sealer{}
}

// Seal turns a run of handovers into a chain.
//
// The events are taken in the order given, which is the order they happened. Each
// record's payload is the canonical form of the handover together with the digest it is
// chained onto, so moving a handover in the chain changes its bytes and therefore its
// digest.
func (s *Sealer) Seal(events []model.CustodyEvent) []Sealed {
	out := make([]Sealed, 0, len(events))
	prev := Root
	for i, e := range events {
		// The position in the chain is part of what is sealed, so it is the position
		// that goes into the canonical form rather than whatever the event arrived
		// carrying.
		e.Seq = i + 1
		s.buf.Reset()
		writeCanonical(&s.buf, e, prev)
		// The buffer's bytes are only on loan until the next record is written, so
		// take a copy of them to keep.
		payload := append([]byte(nil), s.buf.Bytes()...)
		sum := sha256.Sum256(payload)
		digest := hex.EncodeToString(sum[:])
		out = append(out, Sealed{Seq: i + 1, Payload: payload, Digest: digest, Prev: prev})
		prev = digest
	}
	return out
}

// writeCanonical writes one handover in the form its digest is taken over.
func writeCanonical(w *bytes.Buffer, e model.CustodyEvent, prev string) {
	w.WriteString("tici/1")
	field(w, "seq", strconv.Itoa(e.Seq))
	field(w, "pack", e.PackID)
	field(w, "from", e.FromID)
	field(w, "to", e.ToID)
	field(w, "purpose", e.Purpose)
	field(w, "day", strconv.Itoa(e.Day))
	field(w, "mass_g", strconv.FormatInt(e.MassG, 10))
	field(w, "prev", prev)
	w.WriteByte('\n')
}

// field writes one name and value of the canonical form.
func field(w *bytes.Buffer, name, value string) {
	w.WriteByte('|')
	w.WriteString(name)
	w.WriteByte('=')
	w.WriteString(value)
}

// Digest is the hex digest of a run of bytes.
func Digest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// Verify checks a sealed chain against itself.
//
// Every record has to re-digest to the digest it carries, every record has to be chained
// onto the one before it, and the sequence numbers have to run 1, 2, 3 without a gap. A
// chain that passes this has not been altered since it was sealed.
func Verify(sealed []Sealed) error {
	prev := Root
	for i, one := range sealed {
		if one.Seq != i+1 {
			return errs.New(errs.CodeUnprocessable,
				"chain record %d is numbered %d", i+1, one.Seq)
		}
		if one.Prev != prev {
			return errs.New(errs.CodeUnprocessable,
				"chain record %d is chained onto %s, want %s", one.Seq, short(one.Prev), short(prev))
		}
		got := Digest(one.Payload)
		if got != one.Digest {
			return errs.New(errs.CodeUnprocessable,
				"chain record %d carries digest %s but its bytes digest to %s",
				one.Seq, short(one.Digest), short(got))
		}
		prev = one.Digest
	}
	return nil
}

// Head is the digest a chain ends on, or Root when it is empty.
func Head(sealed []Sealed) string {
	if len(sealed) == 0 {
		return Root
	}
	return sealed[len(sealed)-1].Digest
}

// short trims a digest to the first eight characters, which is what the boards print.
func short(digest string) string {
	if len(digest) <= 8 {
		return digest
	}
	return digest[:8]
}
