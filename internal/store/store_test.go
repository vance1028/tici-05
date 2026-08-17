package store

import (
	"sync"
	"testing"
	"time"

	"tici/internal/errs"
	"tici/internal/model"
)

// The dataset in internal/seed is built on top of this package, so the tests here build
// their own instead of importing it.
const (
	partyCollector  = "pty-collect"
	partyGrader     = "pty-grade"
	partyRepurposer = "pty-repurpose"
	partyDismantler = "pty-dismantle"
	partyGrey       = "pty-grey"

	packA = "pack-a"
	packB = "pack-b"

	manifestDraft = "man-1"
)

func cellsOf(prefix string, caps []int64) []model.Cell {
	out := make([]model.Cell, 0, len(caps))
	for i, c := range caps {
		out = append(out, model.Cell{
			ID: prefix + "-c" + string(rune('1'+i)), CapacityMAh: c,
			ResistanceUOhm: 1200 + (5000-c)/10,
		})
	}
	return out
}

func testSeed() Seed {
	retired := time.Date(2026, time.June, 2, 0, 0, 0, 0, time.UTC)
	return Seed{
		Parties: []model.Party{
			{ID: partyCollector, Name: "collector", Kind: model.KindCollector, Whitelisted: true},
			{ID: partyGrader, Name: "grader", Kind: model.KindGrader, Whitelisted: true},
			{ID: partyRepurposer, Name: "repurposer", Kind: model.KindRepurposer, Whitelisted: true},
			{ID: partyDismantler, Name: "dismantler", Kind: model.KindDismantler,
				Licence: "HW-1", Whitelisted: true},
			{ID: partyGrey, Name: "grey", Kind: model.KindDismantler, Whitelisted: false},
		},
		Packs: []model.Pack{
			{
				ID: packA, VIN: "VIN-A", Chemistry: model.ChemistryNMC, RatedMAh: 30000,
				MassG: 48000, RetiredOn: retired, CycleCount: 1800, HolderID: partyRepurposer,
				Cells: cellsOf(packA, []int64{4180, 4190, 4200}),
			},
			{
				ID: packB, VIN: "VIN-B", Chemistry: model.ChemistryLFP, RatedMAh: 30000,
				MassG: 51000, RetiredOn: retired, CycleCount: 4100, HolderID: partyGrader,
				Cells: cellsOf(packB, []int64{600, 700, 800}),
			},
		},
		Custody: []model.CustodyEvent{
			{Seq: 1, PackID: packA, FromID: partyCollector, ToID: partyGrader,
				Purpose: "grading", Day: 3, MassG: 48000},
			{Seq: 2, PackID: packA, FromID: partyGrader, ToID: partyRepurposer,
				Purpose: "second-life", Day: 12, MassG: 48000},
			{Seq: 1, PackID: packB, FromID: partyCollector, ToID: partyGrader,
				Purpose: "grading", Day: 1, MassG: 51000},
		},
		Manifests: []model.Manifest{
			{ID: manifestDraft, PackID: packB, FromID: partyGrader, ToID: partyDismantler,
				MassG: 51000, State: model.ManifestDraft},
		},
	}
}

func newStore() *Store {
	return New(testSeed())
}

func TestPacksComeBackInTheOrderTheyWereSeeded(t *testing.T) {
	got := newStore().Packs()
	want := []string{packA, packB}
	if len(got) != len(want) {
		t.Fatalf("packs = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Fatalf("pack %d = %q, want %q", i, got[i].ID, want[i])
		}
	}
}

func TestPartiesComeBackInIDOrder(t *testing.T) {
	got := newStore().Parties()
	if len(got) != 5 {
		t.Fatalf("parties = %d, want 5", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatalf("parties are out of order: %q then %q", got[i-1].ID, got[i].ID)
		}
	}
}

func TestLookingUpSomethingThatIsNotThere(t *testing.T) {
	st := newStore()
	if _, err := st.Pack("pack-nope"); !errs.NotFound(err) {
		t.Fatalf("looking up a missing pack reported %v", err)
	}
	if _, err := st.Party("pty-nope"); !errs.NotFound(err) {
		t.Fatalf("looking up a missing party reported %v", err)
	}
	if _, err := st.Manifest("man-nope"); !errs.NotFound(err) {
		t.Fatalf("looking up a missing manifest reported %v", err)
	}
	if got := st.Custody("pack-nope"); len(got) != 0 {
		t.Fatalf("a missing pack has %d handovers", len(got))
	}
	if got := st.Readings("pack-nope"); len(got) != 0 {
		t.Fatalf("a missing pack has %d readings", len(got))
	}
}

func TestPackHandsBackACopy(t *testing.T) {
	st := newStore()
	first, err := st.Pack(packA)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	first.Cells[0].CapacityMAh = 1
	first.HolderID = "somewhere-else"
	second, _ := st.Pack(packA)
	if second.Cells[0].CapacityMAh == 1 || second.HolderID == "somewhere-else" {
		t.Fatalf("changing the copy reached the store: %+v", second)
	}
}

func TestCustodyHandsBackACopyInOrder(t *testing.T) {
	st := newStore()
	first := st.Custody(packA)
	if len(first) != 2 {
		t.Fatalf("handovers = %d, want 2", len(first))
	}
	for i, e := range first {
		if e.Seq != i+1 {
			t.Fatalf("handover %d is numbered %d", i, e.Seq)
		}
	}
	first[0].ToID = "somewhere-else"
	if st.Custody(packA)[0].ToID == "somewhere-else" {
		t.Fatalf("changing the copy reached the store")
	}
}

func TestTransferRecordsAHandoverAndMovesTheHolder(t *testing.T) {
	st := newStore()
	before, _ := st.Pack(packB)
	generation := st.Generation()

	event, err := st.Transfer(packB, partyDismantler, "dismantling", 20)
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if event.Seq != 2 {
		t.Fatalf("the handover is numbered %d, want 2", event.Seq)
	}
	if event.FromID != before.HolderID {
		t.Fatalf("the handover comes from %q, want %q", event.FromID, before.HolderID)
	}
	if event.MassG != before.MassG {
		t.Fatalf("the handover moved %d g of a %d g pack", event.MassG, before.MassG)
	}
	after, _ := st.Pack(packB)
	if after.HolderID != partyDismantler {
		t.Fatalf("the pack is still held by %q", after.HolderID)
	}
	if after.Version != before.Version+1 {
		t.Fatalf("version went from %d to %d", before.Version, after.Version)
	}
	if st.Generation() != generation+1 {
		t.Fatalf("generation = %d, want %d", st.Generation(), generation+1)
	}
}

func TestTransferRefusesWhatItMayNotRecord(t *testing.T) {
	cases := []struct {
		what string
		pack string
		to   string
		day  int
		code errs.Code
	}{
		{"unknown pack", "pack-nope", partyRepurposer, 20, errs.CodeNotFound},
		{"unknown party", packB, "pty-nope", 20, errs.CodeNotFound},
		{"the party already holding it", packB, partyGrader, 20, errs.CodeConflict},
		{"day zero", packB, partyRepurposer, 0, errs.CodeBadRequest},
		{"a party the regulator does not accept", packB, partyGrey, 20, errs.CodeUnprocessable},
		{"a day before the last handover", packA, partyDismantler, 1, errs.CodeUnprocessable},
	}
	for _, one := range cases {
		st := newStore()
		before := st.Generation()
		_, err := st.Transfer(one.pack, one.to, "x", one.day)
		if err == nil {
			t.Fatalf("%s: no failure reported", one.what)
		}
		if got := errs.CodeOf(err); got != one.code {
			t.Fatalf("%s: code = %q, want %q (%v)", one.what, got, one.code, err)
		}
		if st.Generation() != before {
			t.Fatalf("%s: a refused handover still moved the generation", one.what)
		}
		if one.pack == "pack-nope" {
			continue
		}
		pack, _ := st.Pack(one.pack)
		if pack.Version != 0 {
			t.Fatalf("%s: a refused handover still bumped the pack", one.what)
		}
	}
}

func TestTransferToAnUnlicensedDismantlerIsRefused(t *testing.T) {
	// The grey dismantler is refused for two reasons at once, so take the licence
	// question on its own by putting it on the accepted list.
	data := testSeed()
	for i := range data.Parties {
		if data.Parties[i].ID == partyGrey {
			data.Parties[i].Whitelisted = true
		}
	}
	st := New(data)
	_, err := st.Transfer(packB, partyGrey, "dismantling", 20)
	if err == nil {
		t.Fatalf("an unlicensed dismantler was allowed to take the pack")
	}
	if got := errs.CodeOf(err); got != errs.CodeUnprocessable {
		t.Fatalf("code = %q, want %q", got, errs.CodeUnprocessable)
	}
}

func TestReadingsAreKeptPerPackAndHandedBackAsCopies(t *testing.T) {
	st := newStore()
	st.AddReadings([]model.Reading{
		{PackID: packA, CellID: "c2", CapacityMAh: 4190},
		{PackID: packA, CellID: "c1", CapacityMAh: 4180},
		{PackID: packB, CellID: "c1", CapacityMAh: 600},
	})
	mine := st.Readings(packA)
	if len(mine) != 2 {
		t.Fatalf("readings = %d, want 2", len(mine))
	}
	if mine[0].CellID != "c1" || mine[1].CellID != "c2" {
		t.Fatalf("readings are not in cell order: %+v", mine)
	}
	mine[0].CapacityMAh = 1
	if st.Readings(packA)[0].CapacityMAh == 1 {
		t.Fatalf("changing the copy reached the store")
	}
	st.ClearReadings(packA)
	if len(st.Readings(packA)) != 0 {
		t.Fatalf("clearing left readings behind")
	}
	if len(st.Readings(packB)) != 1 {
		t.Fatalf("clearing one pack took another pack's readings")
	}
}

func TestAddingNoReadingsChangesNothing(t *testing.T) {
	st := newStore()
	before := st.Generation()
	st.AddReadings(nil)
	if st.Generation() != before {
		t.Fatalf("adding nothing moved the generation")
	}
}

func TestUpdateManifest(t *testing.T) {
	st := newStore()
	got, err := st.UpdateManifest(manifestDraft, model.ManifestSubmitted, "rcpt-x", 2, "")
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if got.State != model.ManifestSubmitted || got.ReceiptID != "rcpt-x" || got.Attempts != 2 {
		t.Fatalf("manifest = %+v", got)
	}
	back, err := st.Manifest(manifestDraft)
	if err != nil || back.ReceiptID != "rcpt-x" {
		t.Fatalf("manifest = %+v (err %v)", back, err)
	}
	if _, err := st.UpdateManifest("man-nope", model.ManifestRejected, "", 1, "x"); !errs.NotFound(err) {
		t.Fatalf("updating a missing manifest reported %v", err)
	}
}

func TestConcurrentReadsAndWritesDoNotRace(t *testing.T) {
	st := newStore()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 30; k++ {
				st.AddReadings([]model.Reading{{
					PackID: packA, CellID: "c1", CapacityMAh: int64(4000 + k),
				}})
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 30; k++ {
				_ = st.Packs()
				_, _ = st.Pack(packA)
				_ = st.Custody(packA)
				_ = st.Parties()
				_ = st.Manifests()
				_ = st.Readings(packA)
				_ = st.Generation()
			}
		}()
	}
	wg.Wait()
	if got := len(st.Readings(packA)); got != 8*30 {
		t.Fatalf("readings = %d, want %d", got, 8*30)
	}
}
