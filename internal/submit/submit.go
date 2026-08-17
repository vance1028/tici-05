// Package submit files hazardous-waste transfer manifests with the regulator.
//
// The regulator's intake is not always there, so a failure that says "not right now" is
// retried a few times with a pause in between. Each attempt is a separate piece of work
// and gets its own budget and its own cancellation: a budget shared across attempts is
// spent by the first one, and a cancellation shared across attempts is triggered by the
// first one, which turns every later attempt into an instant failure that blames the
// caller for going away. A cancelled context is the one failure this package will not
// retry, precisely because it is supposed to mean the caller is gone.
package submit

import (
	"context"
	"errors"
	"time"

	"tici/internal/errs"
	"tici/internal/model"
)

// Receipt is what the regulator hands back once a manifest is on file.
type Receipt struct {
	ID         string `json:"id"`
	ManifestID string `json:"manifest_id"`
	// Attempt is which attempt succeeded, counting from 1.
	Attempt int `json:"attempt"`
}

// Registry is the regulator's intake, as this service sees it.
type Registry interface {
	Send(ctx context.Context, m model.Manifest) (Receipt, error)
}

// Submitter files manifests, retrying the failures that are worth retrying.
type Submitter struct {
	sink     Registry
	attempts int
	// perAttempt is how long one attempt may take.
	perAttempt time.Duration
	// backoff is how long to wait between attempts.
	backoff time.Duration
}

// New builds a submitter. An attempt count below one is taken as one.
func New(sink Registry, attempts int, perAttempt, backoff time.Duration) *Submitter {
	if attempts < 1 {
		attempts = 1
	}
	if perAttempt <= 0 {
		perAttempt = 2 * time.Second
	}
	if backoff < 0 {
		backoff = 0
	}
	return &Submitter{sink: sink, attempts: attempts, perAttempt: perAttempt, backoff: backoff}
}

// Attempts is how many tries a submission gets.
func (s *Submitter) Attempts() int {
	return s.attempts
}

// Retryable reports whether a failure is the kind that is worth trying again.
//
// "Not right now" is worth retrying, and so is an attempt that ran out of its own budget.
// A cancelled context is not: it means whoever asked for this has gone.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return errs.CodeOf(err) == errs.CodeUnavailable
}

// Submit files one manifest, trying up to the configured number of times.
//
// It hands back the receipt, how many attempts were used, and the failure if there was
// one. The count is reported either way, because "it took three tries" and "it gave up
// after one" are different things to the party waiting for the manifest.
func (s *Submitter) Submit(ctx context.Context, m model.Manifest) (Receipt, int, error) {
	var last error
	for n := 1; n <= s.attempts; n++ {
		// One budget and one cancellation per attempt, released as soon as the attempt
		// is over.
		attemptCtx, cancel := context.WithTimeout(ctx, s.perAttempt)
		receipt, err := s.sink.Send(attemptCtx, m)
		cancel()

		if err == nil {
			receipt.Attempt = n
			receipt.ManifestID = m.ID
			return receipt, n, nil
		}
		last = err
		if !Retryable(err) {
			return Receipt{}, n, err
		}
		if n < s.attempts {
			if err := wait(ctx, s.backoff); err != nil {
				return Receipt{}, n, errs.Wrap(errs.CodeUnavailable, err,
					"gave up filing manifest %s after %d attempts", m.ID, n)
			}
		}
	}
	return Receipt{}, s.attempts, errs.Wrap(errs.CodeUnavailable, last,
		"the regulator did not take manifest %s in %d attempts", m.ID, s.attempts)
}

// wait pauses for d, or stops early if the caller's context is done.
func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
