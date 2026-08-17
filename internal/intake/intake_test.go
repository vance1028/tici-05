package intake

import (
	"testing"

	"tici/internal/model"
)

func readings(caps []int64, res []int64, bench string) []model.Reading {
	out := make([]model.Reading, 0, len(caps))
	for i := range caps {
		out = append(out, model.Reading{
			PackID: "pack-x", CellID: "c" + string(rune('1'+i)),
			CapacityMAh: caps[i], ResistanceUOhm: res[i], Bench: bench,
		})
	}
	return out
}

func TestAnalyseAWellMatchedPack(t *testing.T) {
	got := Analyse("pack-x", readings(
		[]int64{4180, 4190, 4200, 4200, 4205, 4210},
		[]int64{1282, 1281, 1280, 1280, 1279, 1279},
		"bench-1"))
	if got.CellCount != 6 {
		t.Fatalf("CellCount = %d, want 6", got.CellCount)
	}
	if got.MeanCapacityMAh != 4198 {
		t.Fatalf("mean capacity = %d, want 4198", got.MeanCapacityMAh)
	}
	if got.SpreadMAh != 30 {
		t.Fatalf("capacity spread = %d, want 30", got.SpreadMAh)
	}
	if got.MaxDeviationMAh != 18 {
		t.Fatalf("worst deviation = %d, want 18", got.MaxDeviationMAh)
	}
	if got.SpreadUOhm != 3 {
		t.Fatalf("resistance spread = %d, want 3", got.SpreadUOhm)
	}
	if !got.Consistent {
		t.Fatalf("a pack 30 mAh apart is consistent: %+v", got)
	}
	if len(got.Reasons) != 0 {
		t.Fatalf("reasons = %v, want none", got.Reasons)
	}
	if got.Weakest != "c1" || got.Strongest != "c6" {
		t.Fatalf("weakest/strongest = %q/%q, want c1/c6", got.Weakest, got.Strongest)
	}
	if len(got.Benches) != 1 || got.Benches[0] != "bench-1" {
		t.Fatalf("benches = %v", got.Benches)
	}
}

func TestAnalyseAPackWhoseCellsHaveDriftedApart(t *testing.T) {
	got := Analyse("pack-x", readings(
		[]int64{4180, 4300, 4500, 4700, 4850, 4900},
		[]int64{1282, 1270, 1250, 1230, 1215, 1210},
		"bench-1"))
	if got.SpreadMAh != 720 {
		t.Fatalf("capacity spread = %d, want 720", got.SpreadMAh)
	}
	if got.Consistent {
		t.Fatalf("a pack 720 mAh apart is not consistent: %+v", got)
	}
	if len(got.Reasons) == 0 || got.Reasons[0] != "capacity spread is wider than allowed" {
		t.Fatalf("reasons = %v", got.Reasons)
	}
}

func TestAnalyseNoticesAResistanceSpreadOnItsOwn(t *testing.T) {
	// Capacities are close together but the resistances are not, which is what a cell
	// with a bad weld looks like.
	got := Analyse("pack-x", readings(
		[]int64{4180, 4190, 4200, 4200, 4205, 4210},
		[]int64{1280, 1290, 1300, 1300, 1310, 1900},
		"bench-1"))
	if got.SpreadMAh > MaxSpreadMAh {
		t.Fatalf("this case needs a narrow capacity spread, got %d", got.SpreadMAh)
	}
	if got.SpreadUOhm != 620 {
		t.Fatalf("resistance spread = %d, want 620", got.SpreadUOhm)
	}
	if got.Consistent {
		t.Fatalf("a pack 620 micro-ohms apart is not consistent: %+v", got)
	}
	if len(got.Reasons) != 1 || got.Reasons[0] != "resistance spread is wider than allowed" {
		t.Fatalf("reasons = %v", got.Reasons)
	}
}

func TestAnalyseCountsBothSpreadsWhenBothAreTooWide(t *testing.T) {
	got := Analyse("pack-x", readings(
		[]int64{4180, 4300, 4500, 4700, 4850, 4900},
		[]int64{1280, 1290, 1300, 1400, 1600, 1900},
		"bench-1"))
	if len(got.Reasons) != 2 {
		t.Fatalf("reasons = %v, want both spreads", got.Reasons)
	}
}

func TestAnalyseIgnoresReadingsFromOtherPacks(t *testing.T) {
	mine := readings([]int64{4180, 4190}, []int64{1280, 1281}, "bench-1")
	theirs := readings([]int64{100, 200}, []int64{9000, 9001}, "bench-2")
	for i := range theirs {
		theirs[i].PackID = "pack-y"
	}
	got := Analyse("pack-x", append(mine, theirs...))
	if got.CellCount != 2 {
		t.Fatalf("CellCount = %d, want 2", got.CellCount)
	}
	if len(got.Benches) != 1 || got.Benches[0] != "bench-1" {
		t.Fatalf("benches = %v, want just bench-1", got.Benches)
	}
}

func TestAnalyseOfAPackWithNoReadings(t *testing.T) {
	got := Analyse("pack-x", nil)
	if got.CellCount != 0 {
		t.Fatalf("CellCount = %d, want 0", got.CellCount)
	}
	if got.Consistent {
		t.Fatalf("a pack nobody measured is not consistent")
	}
	if len(got.Reasons) != 1 || got.Reasons[0] != "no readings have been taken for this pack" {
		t.Fatalf("reasons = %v", got.Reasons)
	}
	if got.MeanCapacityMAh != 0 || got.SpreadMAh != 0 {
		t.Fatalf("report = %+v", got)
	}
}

func TestAnalyseListsTheBenchesInNameOrder(t *testing.T) {
	all := readings([]int64{4180, 4190, 4200}, []int64{1280, 1281, 1282}, "bench-z")
	all[1].Bench = "bench-a"
	all[2].Bench = ""
	got := Analyse("pack-x", all)
	if len(got.Benches) != 2 {
		t.Fatalf("benches = %v, want two named ones", got.Benches)
	}
	if got.Benches[0] != "bench-a" || got.Benches[1] != "bench-z" {
		t.Fatalf("benches = %v, want them in name order", got.Benches)
	}
}

func TestAnalyseSpreadAsAShareOfTheMean(t *testing.T) {
	got := Analyse("pack-x", readings(
		[]int64{4000, 4000, 4000, 4000, 4000, 4400},
		[]int64{1280, 1280, 1280, 1280, 1280, 1280},
		"bench-1"))
	// Mean is 4067, spread 400, so the share is 400/4067 = 984 ten-thousandths.
	if got.MeanCapacityMAh != 4067 {
		t.Fatalf("mean = %d, want 4067", got.MeanCapacityMAh)
	}
	if got.SpreadPer10k != 984 {
		t.Fatalf("spread share = %d, want 984", got.SpreadPer10k)
	}
	if got.SpreadText != "9.84%" {
		t.Fatalf("spread text = %q, want 9.84%%", got.SpreadText)
	}
}

func TestNewQueueRefusesAMeaninglessCapacity(t *testing.T) {
	for _, capacity := range []int{0, -1, -100} {
		q := NewQueue(capacity)
		if q.Cap() != 1 {
			t.Fatalf("a queue asked for capacity %d holds %d", capacity, q.Cap())
		}
	}
}
