// Package grade says what a retired pack is still good for.
//
// The answer comes out of a table of bands. The table is ordered by ascending floor and
// covers the whole range with no gap and no overlap, so the band wanted is the last one
// whose floor is not above the reading. That phrasing matters: "is this band's floor
// above the reading" is false for every band below the answer and true for every band
// above it, and a question shaped like that - false, then true, and never false again -
// is the only kind a binary search is allowed to be asked. Ask it "does this band
// contain the reading" instead and the answer is true at exactly one index and false on
// both sides of it, which is not that shape at all; a binary search over it lands
// wherever the halving happens to leave it, quietly, with no failure reported.
package grade

import (
	"sort"

	"tici/internal/model"
	"tici/internal/units"
)

// Grade is what a pack may be used for next.
type Grade string

const (
	// GradeVehicle is a pack still fit to go back into a vehicle.
	GradeVehicle Grade = "vehicle"
	// GradeStorage is a pack fit for second-life grid storage.
	GradeStorage Grade = "storage"
	// GradeLowPower is a pack fit only for low-power standby duty.
	GradeLowPower Grade = "low_power"
	// GradeMaterial is a pack to be dismantled for the materials in it.
	GradeMaterial Grade = "material"
	// GradeScrap is a pack that may not be reused at all.
	GradeScrap Grade = "scrap"
)

// Band is one row of the grading table.
type Band struct {
	// Floor is the lowest state of health that falls in this band, in ten-thousandths.
	Floor int64 `json:"floor_per_10k"`
	// Ceil is the first state of health above this band, in ten-thousandths. It is
	// there so a board can print the interval; it is not what the band is found by.
	Ceil  int64  `json:"ceil_per_10k"`
	Grade Grade  `json:"grade"`
	Name  string `json:"name"`
	// MaxCellSpreadMAh is how far the cells in a pack may be apart for the pack to be
	// allowed into this band. A band that puts packs back into service demands cells
	// that still match each other.
	MaxCellSpreadMAh int64 `json:"max_cell_spread_mah"`
}

// bands is the grading table, in ascending order of Floor. The first band starts at
// zero and the last one reaches past the top of the scale, so every reading in
// [0, units.Scale] falls in exactly one band.
var bands = []Band{
	{Floor: 0, Ceil: 2000, Grade: GradeScrap, Name: "报废拆解", MaxCellSpreadMAh: 1 << 40},
	{Floor: 2000, Ceil: 4000, Grade: GradeMaterial, Name: "材料回收", MaxCellSpreadMAh: 1 << 40},
	{Floor: 4000, Ceil: 6000, Grade: GradeLowPower, Name: "低功率备电", MaxCellSpreadMAh: 900},
	{Floor: 6000, Ceil: 8000, Grade: GradeStorage, Name: "梯次储能", MaxCellSpreadMAh: 600},
	{Floor: 8000, Ceil: units.Scale + 1, Grade: GradeVehicle, Name: "整包车用", MaxCellSpreadMAh: 300},
}

// Bands hands back a copy of the grading table.
func Bands() []Band {
	out := make([]Band, len(bands))
	copy(out, bands)
	return out
}

// Of picks the band a state-of-health reading falls in.
//
// A reading is clamped to [0, units.Scale] first: a pack that measures above its rated
// capacity is graded as if it were at rated, and a negative reading is not a reading.
// The search then asks each band the only question a binary search may be asked - "is
// your floor above this reading" - and takes the band before the first one that says
// yes. Since the first band's floor is zero and the reading is not negative, that band
// is never the first one.
func Of(sohPer10k int64) Band {
	if sohPer10k < 0 {
		sohPer10k = 0
	}
	if sohPer10k > units.Scale {
		sohPer10k = units.Scale
	}
	at := sort.Search(len(bands), func(i int) bool { return bands[i].Floor > sohPer10k })
	return bands[at-1]
}

// Verdict is what a pack is judged to be, and why.
type Verdict struct {
	PackID string `json:"pack_id"`
	// SOHPer10k is the measured capacity as a share of the rated capacity.
	SOHPer10k int64  `json:"soh_per_10k"`
	SOHText   string `json:"soh_text"`
	// Band is the row of the table the reading fell in.
	Band Band `json:"band"`
	// Grade is what the pack may be used for, after the consistency check.
	Grade Grade `json:"grade"`
	// CellSpreadMAh is how far the pack's cells are apart.
	CellSpreadMAh int64 `json:"cell_spread_mah"`
	// Downgraded reports a pack that its state of health would have allowed into a
	// higher band, but whose cells are too far apart to be put back into service.
	Downgraded bool `json:"downgraded"`
	// Reasons say what stood in the way, in the order they are checked.
	Reasons []string `json:"reasons"`
}

// MaxCycles is how many cycles a pack may have done and still be allowed back into a
// vehicle, whatever its measured capacity says.
const MaxCycles = 2500

// Judge works out what a pack is good for.
//
// The band comes from the state of health. A pack whose cells are too far apart for that
// band is stepped down one band at a time until it reaches one it is consistent enough
// for, and a pack that has done more cycles than a vehicle is allowed may not go back
// into a vehicle however well it measures.
func Judge(p model.Pack) Verdict {
	soh := units.SOH(p.MeasuredMAh(), p.RatedMAh)
	band := Of(soh)
	out := Verdict{
		PackID:        p.ID,
		SOHPer10k:     soh,
		SOHText:       units.Percent(soh),
		Band:          band,
		Grade:         band.Grade,
		CellSpreadMAh: units.Spread(p.Capacities()),
		Reasons:       []string{},
	}

	at := indexOf(band.Grade)
	for at > 0 && out.CellSpreadMAh > bands[at].MaxCellSpreadMAh {
		at--
		out.Downgraded = true
	}
	if out.Downgraded {
		out.Grade = bands[at].Grade
		out.Reasons = append(out.Reasons, "cells are too far apart for the band the capacity allows")
	}
	if out.Grade == GradeVehicle && p.CycleCount > MaxCycles {
		out.Grade = GradeStorage
		out.Downgraded = true
		out.Reasons = append(out.Reasons, "pack has done more cycles than a vehicle is allowed")
	}
	return out
}

// indexOf finds a grade's row in the table.
func indexOf(g Grade) int {
	for i := range bands {
		if bands[i].Grade == g {
			return i
		}
	}
	return 0
}

// Reusable reports whether a grade puts the pack back into service rather than into a
// shredder.
func Reusable(g Grade) bool {
	switch g {
	case GradeVehicle, GradeStorage, GradeLowPower:
		return true
	default:
		return false
	}
}

// The emissions a disposition avoids, in grams of CO2 equivalent per kilogram of pack.
// Putting a pack back into service avoids building a new one; dismantling it avoids
// mining and refining the materials in it again. Both figures are whole grams, because a
// figure that is reported to a regulator has to add up the same way twice.
const (
	AvoidedPerKgReuseG   = 6100
	AvoidedPerKgRecoverG = 2300
)

// AvoidedCO2eG is how much this disposition avoids, in grams of CO2 equivalent.
func AvoidedCO2eG(massG int64, g Grade) int64 {
	perKg := int64(AvoidedPerKgRecoverG)
	if Reusable(g) {
		perKg = AvoidedPerKgReuseG
	}
	return units.Div(massG*perKg, 1000)
}
