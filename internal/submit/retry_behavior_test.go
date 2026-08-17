package submit

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"tici/internal/errs"
	"tici/internal/model"
)

// A retry loop only retries if the attempts after the first are really made. Each attempt is
// its own piece of work and needs its own budget and its own cancellation: share one across
// the attempts and the first attempt spends it, so every attempt after it fails before it
// starts - and it fails with the one failure this package refuses to retry, because a
// cancelled context is supposed to mean the caller has gone away. The loop then reports that
// the caller went away, which is the last place anybody will look.

// recorder is a stand-in regulator that remembers the state of the context it was handed at
// the start of every attempt.
type recorder struct {
	mu sync.Mutex
	// seen counts attempts.
	seen int
	// ctxErrs is what ctx.Err() was at the start of each attempt.
	ctxErrs []error
	// failFirst is how many attempts are turned away with a transient failure.
	failFirst int
	// fatal, when set, is returned instead of a transient failure.
	fatal error
}

func (r *recorder) Send(ctx context.Context, m model.Manifest) (Receipt, error) {
	r.mu.Lock()
	r.seen++
	seen := r.seen
	r.ctxErrs = append(r.ctxErrs, ctx.Err())
	r.mu.Unlock()

	// A real client looks at the context before it does anything.
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if r.fatal != nil {
		return Receipt{}, r.fatal
	}
	if seen <= r.failFirst {
		return Receipt{}, errs.New(errs.CodeUnavailable,
			"the intake is busy, attempt %d was turned away", seen)
	}
	return Receipt{ID: "rcpt-" + m.ID}, nil
}

func (r *recorder) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen
}

func (r *recorder) contexts() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]error(nil), r.ctxErrs...)
}

func manifest() model.Manifest {
	return model.Manifest{
		ID: "man-x", PackID: "pack-x", FromID: "a", ToID: "b",
		MassG: 48000, State: model.ManifestDraft,
	}
}

func submitterFor(sink Registry) *Submitter {
	return New(sink, 3, 500*time.Millisecond, 5*time.Millisecond)
}

func TestRetryTriesAgainAfterATransientRefusal(t *testing.T) {
	sink := &recorder{failFirst: 1}
	receipt, attempts, err := submitterFor(sink).Submit(context.Background(), manifest())
	if err != nil {
		t.Fatalf("a submission the regulator took on the second attempt reported %v", err)
	}
	if attempts != 2 {
		t.Fatalf("it took %d attempts, want 2", attempts)
	}
	if sink.calls() != 2 {
		t.Fatalf("the regulator was asked %d times, want 2", sink.calls())
	}
	if receipt.ID != "rcpt-man-x" || receipt.Attempt != 2 {
		t.Fatalf("receipt = %+v", receipt)
	}
}

func TestRetryUsesEveryAttemptItIsAllowed(t *testing.T) {
	sink := &recorder{failFirst: 99}
	sub := submitterFor(sink)
	_, attempts, err := sub.Submit(context.Background(), manifest())
	if err == nil {
		t.Fatalf("a regulator that never takes the manifest reported nothing wrong")
	}
	if attempts != sub.Attempts() {
		t.Fatalf("it gave up after %d attempts out of %d", attempts, sub.Attempts())
	}
	if sink.calls() != sub.Attempts() {
		t.Fatalf("the regulator was asked %d times, want %d", sink.calls(), sub.Attempts())
	}
	if got := errs.CodeOf(err); got != errs.CodeUnavailable {
		t.Fatalf("the failure is %q, want %q: %v", got, errs.CodeUnavailable, err)
	}
}

func TestRetryGivesEveryAttemptALiveContext(t *testing.T) {
	sink := &recorder{failFirst: 99}
	sub := submitterFor(sink)
	if _, _, err := sub.Submit(context.Background(), manifest()); err == nil {
		t.Fatalf("expected the submission to fail")
	}
	seen := sink.contexts()
	if len(seen) != sub.Attempts() {
		t.Fatalf("%d attempts reached the regulator, want %d", len(seen), sub.Attempts())
	}
	for i, err := range seen {
		if err != nil {
			t.Fatalf("attempt %d arrived with a context that was already over: %v", i+1, err)
		}
	}
}

func TestRetryDoesNotBlameTheCallerForItsOwnGivingUp(t *testing.T) {
	sink := &recorder{failFirst: 99}
	_, _, err := submitterFor(sink).Submit(context.Background(), manifest())
	if err == nil {
		t.Fatalf("expected the submission to fail")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("the caller cancelled nothing, but the failure says it did: %v", err)
	}
}

func TestRetryStopsAtAFailureThatIsNotWorthRepeating(t *testing.T) {
	sink := &recorder{fatal: errs.New(errs.CodeUnprocessable, "the mass on the manifest does not match the pack")}
	_, attempts, err := submitterFor(sink).Submit(context.Background(), manifest())
	if err == nil {
		t.Fatalf("expected the submission to fail")
	}
	if attempts != 1 {
		t.Fatalf("a failure worth no retry was tried %d times", attempts)
	}
	if sink.calls() != 1 {
		t.Fatalf("the regulator was asked %d times, want 1", sink.calls())
	}
	if got := errs.CodeOf(err); got != errs.CodeUnprocessable {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeUnprocessable)
	}
}

// A submission the regulator takes straight away needs no retry at all: this passes either
// way and is the control.
func TestRetryOnAFirstTimeSuccessIsTheControl(t *testing.T) {
	sink := &recorder{}
	receipt, attempts, err := submitterFor(sink).Submit(context.Background(), manifest())
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if attempts != 1 || sink.calls() != 1 {
		t.Fatalf("attempts = %d, regulator asked %d times, want 1 and 1", attempts, sink.calls())
	}
	if receipt.ManifestID != "man-x" {
		t.Fatalf("receipt = %+v", receipt)
	}
}

// A caller that really has gone away is not retried for. Also a control.
func TestRetryHonoursACallerThatHasGoneAwayIsTheControl(t *testing.T) {
	sink := &recorder{failFirst: 99}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, attempts, err := submitterFor(sink).Submit(ctx, manifest())
	if err == nil {
		t.Fatalf("expected the submission to fail")
	}
	if attempts != 1 {
		t.Fatalf("a cancelled caller was retried for %d attempts", attempts)
	}
	if !Retryable(errs.New(errs.CodeUnavailable, "busy")) {
		t.Fatalf("a busy regulator is worth retrying")
	}
	if Retryable(context.Canceled) {
		t.Fatalf("a cancelled context is not worth retrying")
	}
}
