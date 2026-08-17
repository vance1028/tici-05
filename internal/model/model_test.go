package model

import (
	"testing"
	"time"
)

func packFor(caps []int64) Pack {
	cells := make([]Cell, 0, len(caps))
	for i, c := range caps {
		cells = append(cells, Cell{
			ID: "c" + string(rune('1'+i)), CapacityMAh: c,
			ResistanceUOhm: 1200 + (5000-c)/10,
		})
	}
	return Pack{
		ID: "pack-x", VIN: "VIN", Chemistry: ChemistryNMC, RatedMAh: 30000,
		MassG: 48000, RetiredOn: time.Date(2026, time.June, 2, 0, 0, 0, 0, time.UTC),
		CycleCount: 1800, HolderID: "pty-grade", Cells: cells,
	}
}

func TestMeasuredCapacityIsDecidedByTheWeakestCell(t *testing.T) {
	p := packFor([]int64{4180, 4190, 4200, 4200, 4205, 4210})
	if got := p.MeasuredMAh(); got != 4180*6 {
		t.Fatalf("MeasuredMAh = %d, want %d", got, 4180*6)
	}
	// Moving the weakest cell around changes nothing.
	q := packFor([]int64{4210, 4205, 4200, 4200, 4190, 4180})
	if q.MeasuredMAh() != p.MeasuredMAh() {
		t.Fatalf("the order of the cells changed the answer: %d against %d",
			q.MeasuredMAh(), p.MeasuredMAh())
	}
}

func TestMeasuredCapacityOfAPackWithNoCellsIsZero(t *testing.T) {
	p := packFor(nil)
	if got := p.MeasuredMAh(); got != 0 {
		t.Fatalf("MeasuredMAh = %d, want 0", got)
	}
	if len(p.Capacities()) != 0 || len(p.Resistances()) != 0 {
		t.Fatalf("a pack with no cells listed some")
	}
}

func TestCapacitiesAndResistancesKeepTheCellOrder(t *testing.T) {
	caps := []int64{4180, 4300, 4500}
	p := packFor(caps)
	got := p.Capacities()
	if len(got) != len(caps) {
		t.Fatalf("Capacities = %v", got)
	}
	for i := range caps {
		if got[i] != caps[i] {
			t.Fatalf("capacity %d = %d, want %d", i, got[i], caps[i])
		}
	}
	res := p.Resistances()
	for i := range res {
		if res[i] != p.Cells[i].ResistanceUOhm {
			t.Fatalf("resistance %d = %d, want %d", i, res[i], p.Cells[i].ResistanceUOhm)
		}
	}
}

func TestRetiredOnText(t *testing.T) {
	p := packFor([]int64{4180})
	if got := p.RetiredOnText(); got != "2026-06-02" {
		t.Fatalf("RetiredOnText = %q", got)
	}
}

func TestCloneDoesNotShareTheCells(t *testing.T) {
	p := packFor([]int64{4180, 4190})
	c := p.Clone()
	c.Cells[0].CapacityMAh = 1
	c.HolderID = "somewhere-else"
	if p.Cells[0].CapacityMAh == 1 {
		t.Fatalf("changing the copy's cells reached the original")
	}
	if p.HolderID == "somewhere-else" {
		t.Fatalf("changing the copy's holder reached the original")
	}
}

func TestSortCustodyPutsAChainInOrder(t *testing.T) {
	events := []CustodyEvent{{Seq: 3}, {Seq: 1}, {Seq: 2}}
	SortCustody(events)
	for i := range events {
		if events[i].Seq != i+1 {
			t.Fatalf("event %d is numbered %d", i, events[i].Seq)
		}
	}
}

func TestSortReadingsPutsThemInBoardOrder(t *testing.T) {
	readings := []Reading{
		{PackID: "pack-b", CellID: "c2"},
		{PackID: "pack-a", CellID: "c2"},
		{PackID: "pack-b", CellID: "c1"},
		{PackID: "pack-a", CellID: "c1"},
	}
	SortReadings(readings)
	want := []string{"pack-a/c1", "pack-a/c2", "pack-b/c1", "pack-b/c2"}
	for i, r := range readings {
		if got := r.PackID + "/" + r.CellID; got != want[i] {
			t.Fatalf("reading %d = %q, want %q", i, got, want[i])
		}
	}
}

func TestPartyKindsAndManifestStatesAreSpelledOnce(t *testing.T) {
	kinds := map[PartyKind]bool{
		KindCollector: true, KindGrader: true,
		KindRepurposer: true, KindDismantler: true,
	}
	if len(kinds) != 4 {
		t.Fatalf("two party kinds share a spelling: %v", kinds)
	}
	states := map[ManifestState]bool{
		ManifestDraft: true, ManifestSubmitted: true, ManifestRejected: true,
	}
	if len(states) != 3 {
		t.Fatalf("two manifest states share a spelling: %v", states)
	}
}
