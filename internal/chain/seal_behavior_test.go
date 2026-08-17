package chain

import (
	"bytes"
	"strconv"
	"testing"

	"tici/internal/model"
)

// A seal is a pair: the bytes, and the digest of those bytes. Handing back a digest next to
// bytes it was not taken over proves nothing at all, and it is worse than proving nothing,
// because it looks exactly like proof. One buffer is reused for every record in a chain, so
// what comes out of that buffer belongs to the buffer until it is copied; keep the window
// instead of a copy and every record ends up displaying whichever record was written last
// while carrying a digest that was correct at the time it was taken.

// handovers builds a chain of n handovers whose canonical forms are all different.
func handovers(n int) []model.CustodyEvent {
	out := make([]model.CustodyEvent, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, model.CustodyEvent{
			Seq:     i,
			PackID:  "pack-x",
			FromID:  "pty-" + strconv.Itoa(i),
			ToID:    "pty-" + strconv.Itoa(i+1),
			Purpose: "step-" + strconv.Itoa(i),
			Day:     i * 3,
			MassG:   48000,
		})
	}
	return out
}

func TestSealEachRecordKeepsTheBytesItsDigestWasTakenOver(t *testing.T) {
	sealed := NewSealer().Seal(handovers(5))
	if len(sealed) != 5 {
		t.Fatalf("sealed %d records, want 5", len(sealed))
	}
	for _, one := range sealed {
		if got := Digest(one.Payload); got != one.Digest {
			t.Fatalf("record %d carries digest %s but its bytes digest to %s",
				one.Seq, one.Digest[:8], got[:8])
		}
	}
	if err := Verify(sealed); err != nil {
		t.Fatalf("the chain does not check out: %v", err)
	}
}

func TestSealRecordsDoNotShareTheirBytes(t *testing.T) {
	sealed := NewSealer().Seal(handovers(4))
	for i := range sealed {
		for j := i + 1; j < len(sealed); j++ {
			if bytes.Equal(sealed[i].Payload, sealed[j].Payload) {
				t.Fatalf("records %d and %d came back with the same bytes: %q",
					sealed[i].Seq, sealed[j].Seq, sealed[i].Payload)
			}
		}
	}
	// And they must not be windows onto one another's storage: writing over one may not
	// be visible in any other.
	for i := range sealed {
		sealed[i].Payload[0] = byte('0' + i)
	}
	for i := range sealed {
		if sealed[i].Payload[0] != byte('0'+i) {
			t.Fatalf("record %d changed when another record's bytes were written over",
				sealed[i].Seq)
		}
	}
}

func TestSealPayloadNamesItsOwnHandover(t *testing.T) {
	events := handovers(4)
	sealed := NewSealer().Seal(events)
	for i, one := range sealed {
		want := "|seq=" + strconv.Itoa(events[i].Seq) + "|"
		if !bytes.Contains(one.Payload, []byte(want)) {
			t.Fatalf("record %d does not describe handover %d; its bytes are %q",
				one.Seq, events[i].Seq, one.Payload)
		}
		purpose := "|purpose=" + events[i].Purpose + "|"
		if !bytes.Contains(one.Payload, []byte(purpose)) {
			t.Fatalf("record %d does not carry purpose %q; its bytes are %q",
				one.Seq, events[i].Purpose, one.Payload)
		}
	}
}

func TestSealResultsSurviveALaterSeal(t *testing.T) {
	// A sealer is used again and again over the life of the service. What it handed back
	// the first time has to still be true afterwards.
	sealer := NewSealer()
	first := sealer.Seal(handovers(3))
	firstDigests := make([]string, 0, len(first))
	for _, one := range first {
		firstDigests = append(firstDigests, one.Digest)
	}

	second := sealer.Seal(handovers(3))
	for i := range second {
		if second[i].Digest != firstDigests[i] {
			t.Fatalf("sealing the same chain twice gave record %d two digests: %s and %s",
				i+1, firstDigests[i][:8], second[i].Digest[:8])
		}
	}
	// The first result is what a caller may still be holding.
	if err := Verify(first); err != nil {
		t.Fatalf("the chain sealed first no longer checks out after a later seal: %v", err)
	}
}

func TestSealAcrossPacksKeepsThemApart(t *testing.T) {
	sealer := NewSealer()
	left := sealer.Seal([]model.CustodyEvent{{
		Seq: 1, PackID: "pack-left", FromID: "a", ToID: "b", Purpose: "x", Day: 1, MassG: 1000,
	}})
	right := sealer.Seal([]model.CustodyEvent{{
		Seq: 1, PackID: "pack-right", FromID: "a", ToID: "b", Purpose: "x", Day: 1, MassG: 1000,
	}})
	if bytes.Equal(left[0].Payload, right[0].Payload) {
		t.Fatalf("two different packs sealed to the same bytes: %q", left[0].Payload)
	}
	if left[0].Digest == right[0].Digest {
		t.Fatalf("two different packs sealed to the same digest")
	}
	if !bytes.Contains(left[0].Payload, []byte("pack-left")) {
		t.Fatalf("the first chain's bytes no longer name pack-left: %q", left[0].Payload)
	}
}

// A chain of one record has nothing after it to overwrite it, so this passes either way
// and is the control.
func TestSealOfASingleHandoverIsTheControl(t *testing.T) {
	sealed := NewSealer().Seal(handovers(1))
	if len(sealed) != 1 {
		t.Fatalf("sealed %d records, want 1", len(sealed))
	}
	if sealed[0].Prev != Root {
		t.Fatalf("the first record is chained onto %s, want the root", sealed[0].Prev[:8])
	}
	if Digest(sealed[0].Payload) != sealed[0].Digest {
		t.Fatalf("the only record does not match its own digest")
	}
	if err := Verify(sealed); err != nil {
		t.Fatalf("a chain of one does not check out: %v", err)
	}
}

// An empty chain seals to nothing and ends on the root. Also a control.
func TestSealOfAnEmptyChainIsTheControl(t *testing.T) {
	sealed := NewSealer().Seal(nil)
	if len(sealed) != 0 {
		t.Fatalf("sealed %d records from no handovers", len(sealed))
	}
	if Head(sealed) != Root {
		t.Fatalf("an empty chain ends on %s, want the root", Head(sealed))
	}
	if err := Verify(sealed); err != nil {
		t.Fatalf("an empty chain does not check out: %v", err)
	}
}
