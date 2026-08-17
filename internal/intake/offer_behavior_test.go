package intake

import (
	"context"
	"strconv"
	"testing"
	"time"

	"tici/internal/errs"
	"tici/internal/model"
)

// The queue is bounded, so it can be full, and what happens then is the contract of this
// package. Offer has exactly two outcomes: the reading is in the queue and nothing is
// reported, or the reading was not taken and that is reported. There is no third outcome in
// which the bench is told all is well and the reading is gone - a bench that has been told
// its reading was taken will not measure that cell again, and the consistency report will
// go on describing a pack it has only partly seen.

func readingFor(cell string, capacity int64) model.Reading {
	return model.Reading{
		PackID: "pack-x", CellID: cell, CapacityMAh: capacity,
		ResistanceUOhm: 1300, Bench: "bench-1",
	}
}

func fill(t *testing.T, q *Queue, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := q.Offer(ctx, readingFor("c"+strconv.Itoa(i), 4000+int64(i)))
		cancel()
		if err != nil {
			t.Fatalf("offering reading %d into a queue with room reported %v", i, err)
		}
	}
}

func TestOfferReportsWhatItCouldNotTake(t *testing.T) {
	q := NewQueue(4)
	fill(t, q, 4)
	if q.Len() != 4 {
		t.Fatalf("queue holds %d readings, want 4", q.Len())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	err := q.Offer(ctx, readingFor("c-overflow", 4444))
	if err == nil {
		t.Fatalf("offering a fifth reading into a queue that holds four reported nothing wrong")
	}
	if got := errs.CodeOf(err); got != errs.CodeUnavailable {
		t.Fatalf("the refusal is %q, want %q", got, errs.CodeUnavailable)
	}
	if q.Len() != 4 {
		t.Fatalf("queue holds %d readings after the refusal, want 4", q.Len())
	}
}

func TestOfferNeverClaimsAReadingItDidNotTake(t *testing.T) {
	q := NewQueue(4)
	accepted := 0
	for i := 0; i < 10; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		err := q.Offer(ctx, readingFor("c"+strconv.Itoa(i), 4000+int64(i)))
		cancel()
		if err == nil {
			accepted++
		}
	}
	drained := q.Drain()
	if len(drained) != accepted {
		t.Fatalf("Offer reported %d readings taken but the queue held %d", accepted, len(drained))
	}
	if accepted != 4 {
		t.Fatalf("a queue that holds four took %d readings", accepted)
	}
}

func TestOfferedReadingsAllReachTheReport(t *testing.T) {
	q := NewQueue(4)
	accepted := 0
	for i := 0; i < 9; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		err := q.Offer(ctx, readingFor("c"+strconv.Itoa(i), 4000+int64(i)*10))
		cancel()
		if err == nil {
			accepted++
		}
	}
	report := Analyse("pack-x", q.Drain())
	if report.CellCount != accepted {
		t.Fatalf("the report covers %d cells but %d readings were reported as taken",
			report.CellCount, accepted)
	}
}

func TestOfferWaitsForRoomRatherThanGivingUpOnTheReading(t *testing.T) {
	q := NewQueue(2)
	fill(t, q, 2)

	// Room appears shortly. The offer has to still be waiting for it.
	go func() {
		time.Sleep(30 * time.Millisecond)
		select {
		case <-q.ch:
		default:
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := q.Offer(ctx, readingFor("c-waited", 4321)); err != nil {
		t.Fatalf("the offer gave up while room was about to appear: %v", err)
	}
	found := false
	for _, r := range q.Drain() {
		if r.CellID == "c-waited" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the offer reported success but the reading is not in the queue")
	}
}

func TestOfferKeepsTheReadingsItTook(t *testing.T) {
	q := NewQueue(8)
	fill(t, q, 3)
	drained := q.Drain()
	if len(drained) != 3 {
		t.Fatalf("drained %d readings, want 3", len(drained))
	}
	for i, r := range drained {
		want := "c" + strconv.Itoa(i)
		if r.CellID != want {
			t.Fatalf("reading %d is for cell %q, want %q (the order they arrived in)",
				i, r.CellID, want)
		}
		if r.CapacityMAh != 4000+int64(i) {
			t.Fatalf("reading %d carries %d mAh, want %d", i, r.CapacityMAh, 4000+int64(i))
		}
	}
}

// A queue with room takes what it is given: this passes either way and is the control.
func TestOfferIntoAQueueWithRoomIsTheControl(t *testing.T) {
	q := NewQueue(8)
	fill(t, q, 5)
	if q.Len() != 5 {
		t.Fatalf("queue holds %d readings, want 5", q.Len())
	}
	if q.Cap() != 8 {
		t.Fatalf("queue capacity is %d, want 8", q.Cap())
	}
}

// Draining empties the queue and draining again finds nothing. Also a control.
func TestDrainLeavesTheQueueEmptyIsTheControl(t *testing.T) {
	q := NewQueue(4)
	fill(t, q, 2)
	if len(q.Drain()) != 2 {
		t.Fatalf("the first drain did not hand back both readings")
	}
	if q.Len() != 0 {
		t.Fatalf("queue still holds %d readings after being drained", q.Len())
	}
	if len(q.Drain()) != 0 {
		t.Fatalf("draining an empty queue handed something back")
	}
}
