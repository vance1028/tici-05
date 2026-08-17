// Package seed is the dataset the service ships with.
//
// Seven retired packs, five parties and a handful of chains of custody, all pinned to
// fixed days and fixed measurements so that every board prints the same digits on every
// machine. The numbers are chosen so that each of the service's decisions has a case that
// exercises it:
//
//   - pack-a1 measures 83.60 per cent with cells 30 mAh apart and 1800 cycles behind it,
//     so it may go straight back into a vehicle.
//   - pack-a2 measures 72.00 per cent, which is second-life storage.
//   - pack-a3 measures the same 83.60 per cent as pack-a1 but its cells are 720 mAh
//     apart, so it is stepped down twice - past storage, which allows 600 - and comes out
//     as low-power standby duty.
//   - pack-a4 measures 28.00 per cent: material recovery.
//   - pack-a5 measures 12.00 per cent: scrap, and it may not be reused at all.
//   - pack-a6 measures the same 83.60 per cent as pack-a1 with equally matched cells, but
//     it has done 3200 cycles, and a vehicle is allowed 2500.
//   - pack-a7 measures 52.00 per cent: low-power standby duty on its capacity alone.
//
// pack-a3 is the case worth knowing about: it is the one pack whose answer is the same
// whether the grading table is read correctly or not, which is what makes a table read
// wrongly so hard to spot.
package seed

import (
	"context"
	"sync"
	"time"

	"tici/internal/errs"
	"tici/internal/model"
	"tici/internal/store"
	"tici/internal/submit"
)

// The party ids the dataset uses.
const (
	PartyCollector  = "pty-collect"
	PartyGrader     = "pty-grade"
	PartyRepurposer = "pty-repurpose"
	PartyDismantler = "pty-dismantle"
	PartyGrey       = "pty-grey"
)

// The pack ids the dataset uses.
const (
	PackVehicle    = "pack-a1"
	PackStorage    = "pack-a2"
	PackWideSpread = "pack-a3"
	PackMaterial   = "pack-a4"
	PackScrap      = "pack-a5"
	PackHighCycles = "pack-a6"
	PackLowPower   = "pack-a7"
)

// The manifest ids the dataset uses.
const (
	ManifestMaterial = "man-1"
	ManifestScrap    = "man-2"
	ManifestFiled    = "man-3"
)

// CellsPerPack is how many cells each pack in the dataset has.
const CellsPerPack = 6

// RatedMAh is the capacity every pack in the dataset left the factory with.
const RatedMAh = 30000

// day builds a date without dragging a location through every call site.
func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Parties is every party the dataset defines.
func Parties() []model.Party {
	return []model.Party{
		{ID: PartyCollector, Name: "城东回收网点", Kind: model.KindCollector,
			Whitelisted: true},
		{ID: PartyGrader, Name: "省级动力电池检测中心", Kind: model.KindGrader,
			Whitelisted: true},
		{ID: PartyRepurposer, Name: "梯次储能集成厂", Kind: model.KindRepurposer,
			Whitelisted: true},
		{ID: PartyDismantler, Name: "持证拆解厂", Kind: model.KindDismantler,
			Licence: "HW-2026-0431", Whitelisted: true},
		// A dismantler with neither a licence nor a place on the regulator's list. It
		// is in the dataset so that a handover to it can be refused.
		{ID: PartyGrey, Name: "无证拆解点", Kind: model.KindDismantler,
			Licence: "", Whitelisted: false},
	}
}

// cells builds a pack's cells from their measured capacities. Resistance rises as
// capacity falls, and self-discharge with it, which is what a worn cell looks like.
func cells(prefix string, caps []int64) []model.Cell {
	out := make([]model.Cell, 0, len(caps))
	for i, c := range caps {
		out = append(out, model.Cell{
			ID:                    prefix + "-c" + string(rune('1'+i)),
			CapacityMAh:           c,
			ResistanceUOhm:        1200 + (5000-c)/10,
			SelfDischargeUVPerDay: 40 + (5000-c)/100,
		})
	}
	return out
}

// Packs is every pack the dataset defines.
func Packs() []model.Pack {
	return []model.Pack{
		{
			ID: PackVehicle, VIN: "LSV0000000000A001", Chemistry: model.ChemistryNMC,
			RatedMAh: RatedMAh, MassG: 48000, RetiredOn: day(2026, time.June, 2),
			CycleCount: 1800, HolderID: PartyRepurposer,
			Cells: cells(PackVehicle, []int64{4180, 4190, 4200, 4200, 4205, 4210}),
		},
		{
			ID: PackStorage, VIN: "LSV0000000000A002", Chemistry: model.ChemistryLFP,
			RatedMAh: RatedMAh, MassG: 52000, RetiredOn: day(2026, time.June, 5),
			CycleCount: 2100, HolderID: PartyRepurposer,
			Cells: cells(PackStorage, []int64{3600, 3630, 3650, 3660, 3690, 3700}),
		},
		{
			ID: PackWideSpread, VIN: "LSV0000000000A003", Chemistry: model.ChemistryNMC,
			RatedMAh: RatedMAh, MassG: 47000, RetiredOn: day(2026, time.June, 9),
			CycleCount: 1900, HolderID: PartyGrader,
			Cells: cells(PackWideSpread, []int64{4180, 4300, 4500, 4700, 4850, 4900}),
		},
		{
			ID: PackMaterial, VIN: "LSV0000000000A004", Chemistry: model.ChemistryNMC,
			RatedMAh: RatedMAh, MassG: 49000, RetiredOn: day(2026, time.May, 18),
			CycleCount: 3400, HolderID: PartyDismantler,
			Cells: cells(PackMaterial, []int64{1400, 1500, 1700, 1900, 2100, 2300}),
		},
		{
			ID: PackScrap, VIN: "LSV0000000000A005", Chemistry: model.ChemistryLFP,
			RatedMAh: RatedMAh, MassG: 51000, RetiredOn: day(2026, time.May, 11),
			CycleCount: 4100, HolderID: PartyGrader,
			Cells: cells(PackScrap, []int64{600, 700, 800, 900, 1000, 1100}),
		},
		{
			ID: PackHighCycles, VIN: "LSV0000000000A006", Chemistry: model.ChemistryNMC,
			RatedMAh: RatedMAh, MassG: 48000, RetiredOn: day(2026, time.June, 14),
			CycleCount: 3200, HolderID: PartyGrader,
			Cells: cells(PackHighCycles, []int64{4180, 4190, 4200, 4200, 4205, 4210}),
		},
		{
			ID: PackLowPower, VIN: "LSV0000000000A007", Chemistry: model.ChemistryLFP,
			RatedMAh: RatedMAh, MassG: 50000, RetiredOn: day(2026, time.June, 20),
			CycleCount: 2800, HolderID: PartyGrader,
			Cells: cells(PackLowPower, []int64{2600, 2620, 2640, 2650, 2670, 2680}),
		},
	}
}

// handover describes one step of a chain of custody.
type handover struct {
	pack    string
	from    string
	to      string
	purpose string
	day     int
	massG   int64
}

// Custody is every handover the dataset defines.
func Custody() []model.CustodyEvent {
	steps := []handover{
		{PackVehicle, PartyCollector, PartyGrader, "检测分级", 3, 48000},
		{PackVehicle, PartyGrader, PartyRepurposer, "梯次利用", 12, 48000},
		{PackStorage, PartyCollector, PartyGrader, "检测分级", 2, 52000},
		{PackStorage, PartyGrader, PartyRepurposer, "梯次利用", 9, 52000},
		{PackWideSpread, PartyCollector, PartyGrader, "检测分级", 4, 47000},
		{PackMaterial, PartyCollector, PartyGrader, "检测分级", 5, 49000},
		{PackMaterial, PartyGrader, PartyDismantler, "拆解回收", 15, 49000},
		{PackScrap, PartyCollector, PartyGrader, "检测分级", 1, 51000},
		{PackHighCycles, PartyCollector, PartyGrader, "检测分级", 6, 48000},
		{PackLowPower, PartyCollector, PartyGrader, "检测分级", 7, 50000},
	}
	seq := map[string]int{}
	out := make([]model.CustodyEvent, 0, len(steps))
	for _, s := range steps {
		seq[s.pack]++
		out = append(out, model.CustodyEvent{
			Seq: seq[s.pack], PackID: s.pack, FromID: s.from, ToID: s.to,
			Purpose: s.purpose, Day: s.day, MassG: s.massG,
		})
	}
	return out
}

// Manifests is every transfer manifest the dataset defines.
func Manifests() []model.Manifest {
	return []model.Manifest{
		{ID: ManifestMaterial, PackID: PackMaterial, FromID: PartyGrader,
			ToID: PartyDismantler, MassG: 49000, State: model.ManifestDraft},
		{ID: ManifestScrap, PackID: PackScrap, FromID: PartyGrader,
			ToID: PartyDismantler, MassG: 51000, State: model.ManifestDraft},
		// One that is already on file, so a board has something settled to show.
		{ID: ManifestFiled, PackID: PackHighCycles, FromID: PartyCollector,
			ToID: PartyGrader, MassG: 48000, State: model.ManifestSubmitted,
			ReceiptID: "rcpt-man-3", Attempts: 1},
	}
}

// Readings is the bench readings the dataset ships with: none. Readings arrive from a
// grading bench while the service is running, which is what the intake queue is for.
func Readings() []model.Reading {
	return nil
}

// Data is the whole dataset.
func Data() store.Seed {
	return store.Seed{
		Parties:   Parties(),
		Packs:     Packs(),
		Custody:   Custody(),
		Manifests: Manifests(),
	}
}

// FailFirst is how many times the stub regulator turns a manifest away before taking it.
// One is enough to tell a submitter that retries from one that does not.
const FailFirst = 1

// Registry is a stand-in for the regulator's intake.
//
// It refuses the first FailFirst attempts at each manifest with a "not right now" failure
// and takes it after that, so a submitter that retries succeeds and one that does not
// fails. It checks the context it was handed before doing anything, exactly as a real
// client would: a caller that arrives with a context that is already over is not going to
// be sent anywhere.
type Registry struct {
	mu   sync.Mutex
	seen map[string]int
}

// NewRegistry builds the stub regulator.
func NewRegistry() *Registry {
	return &Registry{seen: map[string]int{}}
}

// Send files one manifest.
func (r *Registry) Send(ctx context.Context, m model.Manifest) (submit.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return submit.Receipt{}, err
	}
	r.mu.Lock()
	r.seen[m.ID]++
	seen := r.seen[m.ID]
	r.mu.Unlock()

	if seen <= FailFirst {
		return submit.Receipt{}, errs.New(errs.CodeUnavailable,
			"the regulator's intake is busy, attempt %d at manifest %s was turned away", seen, m.ID)
	}
	return submit.Receipt{ID: "rcpt-" + m.ID, ManifestID: m.ID}, nil
}

// Seen is how many attempts the stub has been shown for one manifest.
func (r *Registry) Seen(manifestID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[manifestID]
}
