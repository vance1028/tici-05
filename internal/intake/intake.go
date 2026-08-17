// Package intake takes cell-level readings off a grading bench and turns them into a
// consistency report.
//
// The queue between the two is bounded, because a bench that runs faster than the
// analysis must not be allowed to grow the queue without limit. A bounded queue can be
// full, and what happens then is the whole design decision of this package: the caller
// waits until there is room, or is told the reading was not taken. It is never told the
// reading was taken when it was not. A dropped reading is a cell that silently vanishes
// from the consistency report, and a report that quietly covers fewer cells than the
// bench measured is worse than a bench that has to wait - the spread of a subset can look
// perfectly healthy while the pack it came from is not.
package intake

import (
	"context"
	"sort"

	"tici/internal/errs"
	"tici/internal/model"
	"tici/internal/units"
)

// Queue is the bounded hand-off between a bench and the analysis.
type Queue struct {
	ch chan model.Reading
}

// NewQueue builds a queue that holds at most capacity readings.
func NewQueue(capacity int) *Queue {
	if capacity <= 0 {
		capacity = 1
	}
	return &Queue{ch: make(chan model.Reading, capacity)}
}

// Cap is how many readings the queue holds when it is full.
func (q *Queue) Cap() int {
	return cap(q.ch)
}

// Len is how many readings are waiting.
func (q *Queue) Len() int {
	return len(q.ch)
}

// Offer hands one reading to the queue.
//
// It returns only once the reading is in the queue, or once the context is done - and in
// the second case it reports a failure, because the reading was not taken. A caller that
// is told nothing went wrong may rely on the reading being there.
func (q *Queue) Offer(ctx context.Context, r model.Reading) error {
	select {
	case q.ch <- r:
		return nil
	case <-ctx.Done():
		return errs.Wrap(errs.CodeUnavailable, ctx.Err(),
			"intake queue is full at %d readings, so the reading for cell %s was not taken",
			cap(q.ch), r.CellID)
	}
}

// Drain takes everything waiting, in the order it arrived, and leaves the queue empty.
func (q *Queue) Drain() []model.Reading {
	out := make([]model.Reading, 0, len(q.ch))
	for {
		select {
		case r := <-q.ch:
			out = append(out, r)
		default:
			return out
		}
	}
}

// MaxSpreadMAh is how far a pack's cells may be apart for the pack to be called
// consistent.
const MaxSpreadMAh = 600

// MaxResistanceSpreadUOhm is how far a pack's cell resistances may be apart for the pack
// to be called consistent.
const MaxResistanceSpreadUOhm = 400

// Report is what the analysis says about one pack's cells.
type Report struct {
	PackID string `json:"pack_id"`
	// CellCount is how many readings the report covers. It must equal how many
	// readings the benches were told had been taken.
	CellCount int `json:"cell_count"`
	// MeanCapacityMAh and the spreads below are all whole units.
	MeanCapacityMAh    int64 `json:"mean_capacity_mah"`
	SpreadMAh          int64 `json:"spread_mah"`
	MaxDeviationMAh    int64 `json:"max_deviation_mah"`
	MeanResistanceUOhm int64 `json:"mean_resistance_uohm"`
	SpreadUOhm         int64 `json:"spread_uohm"`
	// SpreadPer10k is the capacity spread as a share of the mean capacity.
	SpreadPer10k int64  `json:"spread_per_10k"`
	SpreadText   string `json:"spread_text"`
	// Consistent reports cells close enough together to be put back into service.
	Consistent bool `json:"consistent"`
	// Reasons say why not, in the order they are checked.
	Reasons []string `json:"reasons"`
	// Benches lists the benches the readings came from, in name order.
	Benches []string `json:"benches"`
	// Weakest and Strongest name the cells at the two ends.
	Weakest   string `json:"weakest_cell,omitempty"`
	Strongest string `json:"strongest_cell,omitempty"`
}

// Analyse works out the consistency report for one pack from the readings taken.
func Analyse(packID string, readings []model.Reading) Report {
	out := Report{PackID: packID, Reasons: []string{}, Benches: []string{}}
	mine := make([]model.Reading, 0, len(readings))
	for _, r := range readings {
		if r.PackID == packID {
			mine = append(mine, r)
		}
	}
	out.CellCount = len(mine)
	if len(mine) == 0 {
		out.Reasons = append(out.Reasons, "no readings have been taken for this pack")
		return out
	}

	caps := make([]int64, 0, len(mine))
	res := make([]int64, 0, len(mine))
	benches := map[string]bool{}
	weakest, strongest := mine[0], mine[0]
	for _, r := range mine {
		caps = append(caps, r.CapacityMAh)
		res = append(res, r.ResistanceUOhm)
		if r.Bench != "" {
			benches[r.Bench] = true
		}
		if r.CapacityMAh < weakest.CapacityMAh {
			weakest = r
		}
		if r.CapacityMAh > strongest.CapacityMAh {
			strongest = r
		}
	}
	out.MeanCapacityMAh = units.Mean(caps)
	out.SpreadMAh = units.Spread(caps)
	out.MaxDeviationMAh = units.MaxDeviation(caps)
	out.MeanResistanceUOhm = units.Mean(res)
	out.SpreadUOhm = units.Spread(res)
	out.SpreadPer10k = units.Ratio(out.SpreadMAh, out.MeanCapacityMAh)
	out.SpreadText = units.Percent(out.SpreadPer10k)
	out.Weakest = weakest.CellID
	out.Strongest = strongest.CellID

	for name := range benches {
		out.Benches = append(out.Benches, name)
	}
	sort.Strings(out.Benches)

	if out.SpreadMAh > MaxSpreadMAh {
		out.Reasons = append(out.Reasons, "capacity spread is wider than allowed")
	}
	if out.SpreadUOhm > MaxResistanceSpreadUOhm {
		out.Reasons = append(out.Reasons, "resistance spread is wider than allowed")
	}
	out.Consistent = len(out.Reasons) == 0
	return out
}
