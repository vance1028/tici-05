package seed

import (
	"context"
	"testing"

	"tici/internal/errs"
	"tici/internal/model"
	"tici/internal/units"
)

func TestEveryPackIsWellFormed(t *testing.T) {
	packs := Packs()
	if len(packs) != 7 {
		t.Fatalf("packs = %d, want 7", len(packs))
	}
	parties := map[string]bool{}
	for _, p := range Parties() {
		parties[p.ID] = true
	}
	seen := map[string]bool{}
	for _, p := range packs {
		if seen[p.ID] {
			t.Fatalf("pack %s appears twice", p.ID)
		}
		seen[p.ID] = true
		if len(p.Cells) != CellsPerPack {
			t.Fatalf("%s has %d cells, want %d", p.ID, len(p.Cells), CellsPerPack)
		}
		if p.RatedMAh != RatedMAh {
			t.Fatalf("%s is rated %d mAh, want %d", p.ID, p.RatedMAh, RatedMAh)
		}
		if p.MassG <= 0 {
			t.Fatalf("%s weighs %d g", p.ID, p.MassG)
		}
		if !parties[p.HolderID] {
			t.Fatalf("%s is held by %q, which is not a party in the dataset", p.ID, p.HolderID)
		}
		cellIDs := map[string]bool{}
		for _, c := range p.Cells {
			if cellIDs[c.ID] {
				t.Fatalf("%s has two cells called %s", p.ID, c.ID)
			}
			cellIDs[c.ID] = true
			if c.CapacityMAh <= 0 || c.ResistanceUOhm <= 0 {
				t.Fatalf("%s cell %s = %+v", p.ID, c.ID, c)
			}
		}
	}
}

func TestTheDocumentedStatesOfHealth(t *testing.T) {
	want := map[string]int64{
		PackVehicle:    8360,
		PackStorage:    7200,
		PackWideSpread: 8360,
		PackMaterial:   2800,
		PackScrap:      1200,
		PackHighCycles: 8360,
		PackLowPower:   5200,
	}
	for _, p := range Packs() {
		got := units.SOH(p.MeasuredMAh(), p.RatedMAh)
		if got != want[p.ID] {
			t.Fatalf("%s measures %d, want %d", p.ID, got, want[p.ID])
		}
	}
}

func TestTheDocumentedCellSpreads(t *testing.T) {
	want := map[string]int64{
		PackVehicle:    30,
		PackStorage:    100,
		PackWideSpread: 720,
		PackMaterial:   900,
		PackScrap:      500,
		PackHighCycles: 30,
		PackLowPower:   80,
	}
	for _, p := range Packs() {
		got := units.Spread(p.Capacities())
		if got != want[p.ID] {
			t.Fatalf("%s cells are %d mAh apart, want %d", p.ID, got, want[p.ID])
		}
	}
}

func TestExactlyOnePartyIsOffTheAcceptedList(t *testing.T) {
	off := 0
	for _, p := range Parties() {
		if !p.Whitelisted {
			off++
			if p.ID != PartyGrey {
				t.Fatalf("%s is off the accepted list", p.ID)
			}
			if p.Licence != "" {
				t.Fatalf("%s is off the list but holds licence %q", p.ID, p.Licence)
			}
		}
	}
	if off != 1 {
		t.Fatalf("%d parties are off the accepted list, want 1", off)
	}
}

func TestOnlyTheLicensedDismantlerMayTakePacksApart(t *testing.T) {
	licensed := 0
	for _, p := range Parties() {
		if p.Kind != model.KindDismantler {
			if p.Licence != "" {
				t.Fatalf("%s is a %s but holds a hazardous-waste licence", p.ID, p.Kind)
			}
			continue
		}
		if p.Licence != "" {
			licensed++
		}
	}
	if licensed != 1 {
		t.Fatalf("%d dismantlers hold a licence, want 1", licensed)
	}
}

func TestCustodyChainsAreNumberedAndInOrder(t *testing.T) {
	perPack := map[string][]model.CustodyEvent{}
	for _, e := range Custody() {
		perPack[e.PackID] = append(perPack[e.PackID], e)
	}
	if len(perPack) != 7 {
		t.Fatalf("%d packs have a chain, want 7", len(perPack))
	}
	masses := map[string]int64{}
	for _, p := range Packs() {
		masses[p.ID] = p.MassG
	}
	for id, events := range perPack {
		for i, e := range events {
			if e.Seq != i+1 {
				t.Fatalf("%s: handover %d is numbered %d", id, i, e.Seq)
			}
			if e.MassG != masses[id] {
				t.Fatalf("%s: handover %d moved %d g of a %d g pack", id, i, e.MassG, masses[id])
			}
			if i > 0 && events[i-1].ToID != e.FromID {
				t.Fatalf("%s: handover %d comes from %q but the one before it went to %q",
					id, e.Seq, e.FromID, events[i-1].ToID)
			}
			if i > 0 && e.Day < events[i-1].Day {
				t.Fatalf("%s: handover %d is on day %d, before day %d",
					id, e.Seq, e.Day, events[i-1].Day)
			}
		}
	}
}

func TestTheChainEndsWhereThePackIsHeld(t *testing.T) {
	last := map[string]string{}
	for _, e := range Custody() {
		last[e.PackID] = e.ToID
	}
	for _, p := range Packs() {
		if last[p.ID] != p.HolderID {
			t.Fatalf("%s is held by %q but its chain ends at %q", p.ID, p.HolderID, last[p.ID])
		}
	}
}

func TestManifestsPointAtRealPacksAndParties(t *testing.T) {
	packs := map[string]int64{}
	for _, p := range Packs() {
		packs[p.ID] = p.MassG
	}
	parties := map[string]bool{}
	for _, p := range Parties() {
		parties[p.ID] = true
	}
	all := Manifests()
	if len(all) != 3 {
		t.Fatalf("manifests = %d, want 3", len(all))
	}
	drafts := 0
	for _, m := range all {
		mass, ok := packs[m.PackID]
		if !ok {
			t.Fatalf("%s names pack %q", m.ID, m.PackID)
		}
		if m.MassG != mass {
			t.Fatalf("%s moves %d g of a %d g pack", m.ID, m.MassG, mass)
		}
		if !parties[m.FromID] || !parties[m.ToID] {
			t.Fatalf("%s runs from %q to %q", m.ID, m.FromID, m.ToID)
		}
		if m.State == model.ManifestDraft {
			drafts++
		}
	}
	if drafts != 2 {
		t.Fatalf("%d manifests are still drafts, want 2", drafts)
	}
}

func TestTheStubRegulatorTurnsTheFirstAttemptAway(t *testing.T) {
	registry := NewRegistry()
	m := Manifests()[0]

	_, err := registry.Send(context.Background(), m)
	if err == nil {
		t.Fatalf("the first attempt was taken")
	}
	if got := errs.CodeOf(err); got != errs.CodeUnavailable {
		t.Fatalf("the refusal is %q, want %q", got, errs.CodeUnavailable)
	}
	if registry.Seen(m.ID) != 1 {
		t.Fatalf("the stub has seen %d attempts, want 1", registry.Seen(m.ID))
	}

	receipt, err := registry.Send(context.Background(), m)
	if err != nil {
		t.Fatalf("the second attempt was turned away too: %v", err)
	}
	if receipt.ID != "rcpt-"+m.ID {
		t.Fatalf("receipt = %+v", receipt)
	}
	// Each manifest is counted on its own.
	other := Manifests()[1]
	if _, err := registry.Send(context.Background(), other); err == nil {
		t.Fatalf("the first attempt at another manifest was taken")
	}
}

func TestTheStubRegulatorLooksAtTheContextFirst(t *testing.T) {
	registry := NewRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := registry.Send(ctx, Manifests()[0]); err == nil {
		t.Fatalf("a context that was already over was not noticed")
	}
}

func TestDataCarriesEverything(t *testing.T) {
	data := Data()
	if len(data.Parties) != 5 || len(data.Packs) != 7 || len(data.Manifests) != 3 {
		t.Fatalf("data = %d parties, %d packs, %d manifests",
			len(data.Parties), len(data.Packs), len(data.Manifests))
	}
	if len(data.Custody) != 10 {
		t.Fatalf("data carries %d handovers, want 10", len(data.Custody))
	}
	if len(Readings()) != 0 {
		t.Fatalf("the dataset ships with %d bench readings, want none", len(Readings()))
	}
}
