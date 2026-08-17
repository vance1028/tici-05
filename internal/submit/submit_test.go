package submit

import (
	"context"
	"testing"
	"time"

	"tici/internal/errs"
)

func TestNewFillsInSensibleDefaults(t *testing.T) {
	for _, attempts := range []int{0, -1, -9} {
		if got := New(&recorder{}, attempts, time.Second, 0).Attempts(); got != 1 {
			t.Fatalf("a submitter asked for %d attempts allows %d", attempts, got)
		}
	}
	if got := New(&recorder{}, 5, 0, -1).Attempts(); got != 5 {
		t.Fatalf("Attempts = %d, want 5", got)
	}
}

func TestRetryableSortsTheFailuresWorthRepeating(t *testing.T) {
	if Retryable(nil) {
		t.Fatalf("nothing is not worth retrying")
	}
	if !Retryable(errs.New(errs.CodeUnavailable, "busy")) {
		t.Fatalf("a busy regulator is worth retrying")
	}
	if !Retryable(context.DeadlineExceeded) {
		t.Fatalf("an attempt that ran out of its own budget is worth retrying")
	}
	if Retryable(context.Canceled) {
		t.Fatalf("a caller that has gone away is not worth retrying")
	}
	for _, code := range []errs.Code{
		errs.CodeNotFound, errs.CodeBadRequest, errs.CodeConflict,
		errs.CodeUnprocessable, errs.CodeInternal,
	} {
		if Retryable(errs.New(code, "x")) {
			t.Fatalf("a %q failure is not worth retrying", code)
		}
	}
}

func TestSubmitReportsTheAttemptCountWhicheverWayItWent(t *testing.T) {
	// Success on the second attempt.
	sink := &recorder{failFirst: 1}
	_, attempts, err := submitterFor(sink).Submit(context.Background(), manifest())
	if err != nil || attempts != 2 {
		t.Fatalf("attempts = %d, err = %v", attempts, err)
	}
	// Failure after every attempt allowed.
	sink = &recorder{failFirst: 99}
	sub := submitterFor(sink)
	_, attempts, err = sub.Submit(context.Background(), manifest())
	if err == nil {
		t.Fatalf("expected a failure")
	}
	if attempts != sub.Attempts() {
		t.Fatalf("attempts = %d, want %d", attempts, sub.Attempts())
	}
}

func TestSubmitCarriesTheManifestIDOnTheReceipt(t *testing.T) {
	receipt, _, err := submitterFor(&recorder{}).Submit(context.Background(), manifest())
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if receipt.ManifestID != "man-x" {
		t.Fatalf("ManifestID = %q, want man-x", receipt.ManifestID)
	}
	if receipt.Attempt != 1 {
		t.Fatalf("Attempt = %d, want 1", receipt.Attempt)
	}
}

func TestSubmitKeepsTheFailureUnderneathItsOwn(t *testing.T) {
	sink := &recorder{failFirst: 99}
	_, _, err := submitterFor(sink).Submit(context.Background(), manifest())
	if err == nil {
		t.Fatalf("expected a failure")
	}
	if got := errs.CodeOf(err); got != errs.CodeUnavailable {
		t.Fatalf("the failure is %q, want %q", got, errs.CodeUnavailable)
	}
	if !contains(err.Error(), "man-x") {
		t.Fatalf("the failure does not name the manifest: %v", err)
	}
	if !contains(err.Error(), "turned away") {
		t.Fatalf("the failure does not carry the one underneath it: %v", err)
	}
}

func TestSubmitWithASingleAttemptDoesNotWait(t *testing.T) {
	sink := &recorder{failFirst: 99}
	sub := New(sink, 1, time.Second, time.Hour)
	started := time.Now()
	_, attempts, err := sub.Submit(context.Background(), manifest())
	if err == nil {
		t.Fatalf("expected a failure")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
	// There is no attempt after the last one, so there is nothing to back off for.
	if time.Since(started) > 5*time.Second {
		t.Fatalf("a single attempt waited %v before giving up", time.Since(started))
	}
}

func TestSubmitStopsWaitingWhenTheCallerGoesAway(t *testing.T) {
	sink := &recorder{failFirst: 99}
	sub := New(sink, 3, time.Second, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	started := time.Now()
	_, attempts, err := sub.Submit(ctx, manifest())
	cancel()
	if err == nil {
		t.Fatalf("expected a failure")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1: the caller went away during the first backoff", attempts)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("the backoff was not interrupted: it took %v", time.Since(started))
	}
}

// contains is a small helper so the tests can look inside a failure's text without
// dragging strings into every case.
func contains(haystack, needle string) bool {
	if len(needle) == 0 {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
