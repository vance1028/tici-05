package grade

import (
	"testing"

	"tici/internal/units"
)

// The grading table is read by binary search, and a binary search may only be asked a
// question whose answer is false for a while and then true for ever after. "Is this band's
// floor above the reading" is such a question. "Does this band contain the reading" is not:
// it is true at exactly one row and false on both sides of it, and a search over an answer
// shaped like that lands wherever the halving happens to leave it - silently, with no
// failure reported and a perfectly plausible grade coming back.
//
// What follows pins down the only thing that matters about the lookup: the band handed
// back has to be the band the reading is actually in.

// bandIndex finds a band's row in the table, so the tests can talk about order.
func bandIndex(t *testing.T, b Band) int {
	t.Helper()
	for i := range bands {
		if bands[i].Grade == b.Grade {
			return i
		}
	}
	t.Fatalf("band %+v is not in the table", b)
	return -1
}

func TestBandContainsTheReadingItWasAskedAbout(t *testing.T) {
	for soh := int64(0); soh <= units.Scale; soh += 7 {
		got := Of(soh)
		if soh < got.Floor || soh >= got.Ceil {
			t.Fatalf("a reading of %d came back as the band [%d, %d) named %q",
				soh, got.Floor, got.Ceil, got.Grade)
		}
	}
}

func TestBandAtEveryFloorIsThatBand(t *testing.T) {
	for _, want := range Bands() {
		got := Of(want.Floor)
		if got.Grade != want.Grade {
			t.Fatalf("a reading of exactly %d came back as %q, want %q",
				want.Floor, got.Grade, want.Grade)
		}
	}
}

func TestBandJustBelowAFloorIsTheBandBelow(t *testing.T) {
	table := Bands()
	for i := 1; i < len(table); i++ {
		soh := table[i].Floor - 1
		got := Of(soh)
		if got.Grade != table[i-1].Grade {
			t.Fatalf("a reading of %d came back as %q, want %q (the band below %d)",
				soh, got.Grade, table[i-1].Grade, table[i].Floor)
		}
	}
}

func TestBandRisesWithTheReading(t *testing.T) {
	last := -1
	for soh := int64(0); soh <= units.Scale; soh += 13 {
		at := bandIndex(t, Of(soh))
		if at < last {
			t.Fatalf("a reading of %d came back one band lower than the reading before it", soh)
		}
		last = at
	}
}

func TestBandOfTheReadingsTheDatasetDocuments(t *testing.T) {
	// The seven packs the service ships with, by the state of health each of them
	// measures. These are the numbers the README prints.
	for _, one := range []struct {
		soh  int64
		want Grade
	}{
		{8360, GradeVehicle},
		{7200, GradeStorage},
		{5200, GradeLowPower},
		{2800, GradeMaterial},
		{1200, GradeScrap},
		{0, GradeScrap},
		{units.Scale, GradeVehicle},
	} {
		if got := Of(one.soh).Grade; got != one.want {
			t.Fatalf("a reading of %d came back as %q, want %q", one.soh, got, one.want)
		}
	}
}

func TestBandClampsReadingsOutsideTheScale(t *testing.T) {
	table := Bands()
	lowest, highest := table[0], table[len(table)-1]
	for _, soh := range []int64{-1, -5000, -1 << 40} {
		if got := Of(soh).Grade; got != lowest.Grade {
			t.Fatalf("a reading of %d came back as %q, want %q", soh, got, lowest.Grade)
		}
	}
	for _, soh := range []int64{units.Scale + 1, 99999, 1 << 40} {
		if got := Of(soh).Grade; got != highest.Grade {
			t.Fatalf("a reading of %d came back as %q, want %q", soh, got, highest.Grade)
		}
	}
}

// The table itself is well formed: this is about the data rather than about how it is
// searched, so it passes either way and is the control.
func TestBandTableIsWellFormed(t *testing.T) {
	table := Bands()
	if len(table) == 0 {
		t.Fatalf("the grading table is empty")
	}
	if table[0].Floor != 0 {
		t.Fatalf("the lowest band starts at %d, want 0", table[0].Floor)
	}
	if table[len(table)-1].Ceil <= units.Scale {
		t.Fatalf("the highest band stops at %d, which does not reach the top of the scale (%d)",
			table[len(table)-1].Ceil, units.Scale)
	}
	for i := range table {
		if table[i].Ceil <= table[i].Floor {
			t.Fatalf("band %d spans [%d, %d)", i, table[i].Floor, table[i].Ceil)
		}
		if i > 0 && table[i].Floor != table[i-1].Ceil {
			t.Fatalf("band %d starts at %d but band %d stops at %d: the table has a gap or an overlap",
				i, table[i].Floor, i-1, table[i-1].Ceil)
		}
	}
}

// Bands hands back a copy, so a caller cannot reach the table. Also a control.
func TestBandsHandsBackACopy(t *testing.T) {
	first := Bands()
	first[0].Grade = "tampered"
	first[0].Floor = 9999
	second := Bands()
	if second[0].Grade == "tampered" || second[0].Floor == 9999 {
		t.Fatalf("changing the table that was handed back reached the real one: %+v", second[0])
	}
}
