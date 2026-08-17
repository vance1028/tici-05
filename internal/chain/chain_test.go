package chain

import (
	"bytes"
	"testing"

	"tici/internal/errs"
	"tici/internal/model"
)

func TestHeadOfAChain(t *testing.T) {
	if got := Head(nil); got != Root {
		t.Fatalf("an empty chain ends on %q, want the root", got)
	}
	sealed := NewSealer().Seal(handovers(3))
	if got := Head(sealed); got != sealed[2].Digest {
		t.Fatalf("Head = %s, want %s", got[:8], sealed[2].Digest[:8])
	}
}

func TestVerifyCatchesARecordThatWasRenumbered(t *testing.T) {
	sealed := NewSealer().Seal(handovers(3))
	sealed[1].Seq = 9
	err := Verify(sealed)
	if err == nil {
		t.Fatalf("a renumbered record was not caught")
	}
	if got := errs.CodeOf(err); got != errs.CodeUnprocessable {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeUnprocessable)
	}
}

func TestVerifyCatchesABrokenLink(t *testing.T) {
	sealed := NewSealer().Seal(handovers(3))
	sealed[2].Prev = Root
	if err := Verify(sealed); err == nil {
		t.Fatalf("a broken link was not caught")
	}
}

func TestVerifyCatchesBytesThatWereChanged(t *testing.T) {
	sealed := NewSealer().Seal(handovers(2))
	sealed[0].Payload = append([]byte(nil), sealed[0].Payload...)
	sealed[0].Payload[0] = 'X'
	if err := Verify(sealed); err == nil {
		t.Fatalf("changed bytes were not caught")
	}
}

func TestVerifyCatchesARecordThatWasDropped(t *testing.T) {
	sealed := NewSealer().Seal(handovers(3))
	gapped := []Sealed{sealed[0], sealed[2]}
	if err := Verify(gapped); err == nil {
		t.Fatalf("a dropped record was not caught")
	}
}

func TestDigestIsStable(t *testing.T) {
	if got := Digest(nil); got != Digest([]byte{}) {
		t.Fatalf("the digest of nothing is not stable")
	}
	if len(Digest([]byte("x"))) != 64 {
		t.Fatalf("a digest is %d characters long", len(Digest([]byte("x"))))
	}
	if Digest([]byte("a")) == Digest([]byte("b")) {
		t.Fatalf("two different runs of bytes have the same digest")
	}
}

func TestCanonicalFormCarriesEveryFieldOfTheHandover(t *testing.T) {
	event := model.CustodyEvent{
		Seq: 2, PackID: "pack-a1", FromID: "pty-grade", ToID: "pty-repurpose",
		Purpose: "second-life", Day: 12, MassG: 48000,
	}
	sealed := NewSealer().Seal([]model.CustodyEvent{event})
	payload := sealed[0].Payload
	for _, want := range []string{
		"tici/1", "|seq=1|", "|pack=pack-a1|", "|from=pty-grade|",
		"|to=pty-repurpose|", "|purpose=second-life|", "|day=12|", "|mass_g=48000|",
		"|prev=" + Root,
	} {
		if !bytes.Contains(payload, []byte(want)) {
			t.Fatalf("the canonical form does not contain %q: %q", want, payload)
		}
	}
}

func TestMovingAHandoverInTheChainChangesItsDigest(t *testing.T) {
	// The position is part of what is sealed, so the same handover in a different place
	// is a different record.
	events := handovers(3)
	first := NewSealer().Seal(events)
	swapped := []model.CustodyEvent{events[1], events[0], events[2]}
	second := NewSealer().Seal(swapped)
	if first[0].Digest == second[0].Digest {
		t.Fatalf("swapping two handovers left the first record's digest unchanged")
	}
}

func TestSealNumbersTheRecordsFromOne(t *testing.T) {
	// The sequence in the chain is the position, whatever the events carry.
	events := handovers(3)
	for i := range events {
		events[i].Seq = 99
	}
	sealed := NewSealer().Seal(events)
	for i, one := range sealed {
		if one.Seq != i+1 {
			t.Fatalf("record %d is numbered %d", i, one.Seq)
		}
	}
	if err := Verify(sealed); err != nil {
		t.Fatalf("the chain does not check out: %v", err)
	}
}
