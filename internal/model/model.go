// Package model is what a retired traction battery is, on paper.
//
// Nothing here reads a clock. A pack is pinned to the day it was retired and every
// window is counted in days from there, so a run over the same numbers produces the same
// answer on every machine.
package model

import (
	"sort"
	"time"
)

// PartyKind says what a party in the chain does.
type PartyKind string

const (
	// KindCollector takes packs out of vehicles.
	KindCollector PartyKind = "collector"
	// KindGrader measures them and says what they are still good for.
	KindGrader PartyKind = "grader"
	// KindRepurposer builds second-life storage out of the packs that are still good.
	KindRepurposer PartyKind = "repurposer"
	// KindDismantler shreds the rest and recovers the materials.
	KindDismantler PartyKind = "dismantler"
)

// Party is one licensed participant in the chain of custody.
type Party struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Kind PartyKind `json:"kind"`
	// Licence is the hazardous-waste licence number. Only a party that holds one may
	// take a pack for dismantling.
	Licence string `json:"licence"`
	// Whitelisted marks a party the regulator accepts as a destination.
	Whitelisted bool `json:"whitelisted"`
}

// Chemistry is what the cells are made of.
type Chemistry string

const (
	ChemistryLFP Chemistry = "LFP"
	ChemistryNMC Chemistry = "NMC"
)

// Cell is one cell's measurements.
type Cell struct {
	ID string `json:"id"`
	// CapacityMAh is the capacity measured at this grading, in milliamp-hours.
	CapacityMAh int64 `json:"capacity_mah"`
	// ResistanceUOhm is the internal resistance measured at this grading, in
	// micro-ohms.
	ResistanceUOhm int64 `json:"resistance_uohm"`
	// SelfDischargeUVPerDay is the self-discharge rate, in microvolts per day.
	SelfDischargeUVPerDay int64 `json:"self_discharge_uv_per_day"`
}

// Pack is one retired traction battery pack.
type Pack struct {
	ID string `json:"id"`
	// VIN is the vehicle the pack came out of.
	VIN       string    `json:"vin"`
	Chemistry Chemistry `json:"chemistry"`
	// RatedMAh is the capacity the pack left the factory with.
	RatedMAh int64 `json:"rated_mah"`
	// MassG is the pack's mass in grams, which is what the recovery figures are
	// worked out from.
	MassG int64 `json:"mass_g"`
	// RetiredOn is the day the pack came out of the vehicle; every day offset counts
	// from it.
	RetiredOn time.Time `json:"retired_on"`
	// CycleCount is how many full cycles the pack had done when it was retired.
	CycleCount int64  `json:"cycle_count"`
	Cells      []Cell `json:"cells"`
	// HolderID is the party currently holding the pack.
	HolderID string `json:"holder_id"`
	// Version rises with every change.
	Version int `json:"version"`
}

// MeasuredMAh is the pack's capacity as measured: the weakest cell decides, because a
// series string can only give up what its worst member has.
func (p Pack) MeasuredMAh() int64 {
	if len(p.Cells) == 0 {
		return 0
	}
	worst := p.Cells[0].CapacityMAh
	for _, c := range p.Cells {
		if c.CapacityMAh < worst {
			worst = c.CapacityMAh
		}
	}
	return worst * int64(len(p.Cells))
}

// Capacities lists the cells' measured capacities, in the order the cells are recorded.
func (p Pack) Capacities() []int64 {
	out := make([]int64, 0, len(p.Cells))
	for _, c := range p.Cells {
		out = append(out, c.CapacityMAh)
	}
	return out
}

// Resistances lists the cells' measured internal resistances.
func (p Pack) Resistances() []int64 {
	out := make([]int64, 0, len(p.Cells))
	for _, c := range p.Cells {
		out = append(out, c.ResistanceUOhm)
	}
	return out
}

// RetiredOnText writes the retirement day the way the boards print it.
func (p Pack) RetiredOnText() string {
	return p.RetiredOn.Format("2006-01-02")
}

// Clone copies the pack and the slice hanging off it.
func (p Pack) Clone() Pack {
	out := p
	out.Cells = append([]Cell(nil), p.Cells...)
	return out
}

// CustodyEvent is one handover in a pack's chain of custody.
type CustodyEvent struct {
	// Seq counts from 1 and is the position of this event in the pack's chain.
	Seq     int    `json:"seq"`
	PackID  string `json:"pack_id"`
	FromID  string `json:"from_id"`
	ToID    string `json:"to_id"`
	Purpose string `json:"purpose"`
	// Day is the day offset from the pack's retirement.
	Day int `json:"day"`
	// MassG is the mass handed over, which must match the pack's mass: a chain that
	// loses grams is a chain that lost material to somewhere unlicensed.
	MassG int64 `json:"mass_g"`
}

// ManifestState is where a hazardous-waste transfer manifest stands.
type ManifestState string

const (
	ManifestDraft     ManifestState = "draft"
	ManifestSubmitted ManifestState = "submitted"
	ManifestRejected  ManifestState = "rejected"
)

// Manifest is the hazardous-waste transfer manifest that has to be filed with the
// regulator before a pack may be dismantled.
type Manifest struct {
	ID     string `json:"id"`
	PackID string `json:"pack_id"`
	FromID string `json:"from_id"`
	ToID   string `json:"to_id"`
	// MassG is the mass being transferred.
	MassG int64         `json:"mass_g"`
	State ManifestState `json:"state"`
	// ReceiptID is what the regulator handed back, once it did.
	ReceiptID string `json:"receipt_id,omitempty"`
	// Attempts is how many times the service tried to file it.
	Attempts int `json:"attempts"`
	// Note carries the last failure, when there was one.
	Note string `json:"note,omitempty"`
}

// Reading is one cell-level measurement handed in by a grading bench.
type Reading struct {
	PackID string `json:"pack_id"`
	CellID string `json:"cell_id"`
	// CapacityMAh is what the bench measured.
	CapacityMAh int64 `json:"capacity_mah"`
	// ResistanceUOhm is what the bench measured.
	ResistanceUOhm int64 `json:"resistance_uohm"`
	// Bench names the bench, so a systematic offset can be traced back to it.
	Bench string `json:"bench"`
}

// SortCustody puts a chain in the order it happened.
func SortCustody(all []CustodyEvent) {
	sort.SliceStable(all, func(i, j int) bool { return all[i].Seq < all[j].Seq })
}

// SortReadings puts readings in the order the boards list them: by pack, then by cell.
func SortReadings(all []Reading) {
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].PackID != all[j].PackID {
			return all[i].PackID < all[j].PackID
		}
		return all[i].CellID < all[j].CellID
	})
}
