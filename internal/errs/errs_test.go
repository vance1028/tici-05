package errs

import (
	"errors"
	"fmt"
	"testing"
)

func TestCodesAreEveryKindTheServiceKnows(t *testing.T) {
	got := Codes()
	want := []Code{
		CodeNotFound, CodeBadRequest, CodeConflict,
		CodeUnprocessable, CodeUnavailable, CodeInternal,
	}
	if len(got) != len(want) {
		t.Fatalf("codes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("code %d = %q, want %q", i, got[i], want[i])
		}
	}
	for _, c := range want {
		if !Known(c) {
			t.Fatalf("%q is not known", c)
		}
	}
	if Known("NOPE") {
		t.Fatalf("an invented code is known")
	}
}

func TestCodesHandsBackACopy(t *testing.T) {
	first := Codes()
	first[0] = "TAMPERED"
	if Codes()[0] == "TAMPERED" {
		t.Fatalf("changing the codes that were handed back reached the real ones")
	}
}

func TestCodeOfReadsTheCodeOffAFailure(t *testing.T) {
	for _, c := range Codes() {
		err := New(c, "something about %d", 7)
		if got := CodeOf(err); got != c {
			t.Fatalf("CodeOf = %q, want %q", got, c)
		}
	}
	if got := CodeOf(nil); got != "" {
		t.Fatalf("CodeOf(nil) = %q, want the empty code", got)
	}
	if got := CodeOf(errors.New("plain")); got != CodeInternal {
		t.Fatalf("CodeOf of a plain failure = %q, want %q", got, CodeInternal)
	}
}

func TestAnUnknownCodeBecomesInternal(t *testing.T) {
	if got := CodeOf(New("NOPE", "x")); got != CodeInternal {
		t.Fatalf("CodeOf = %q, want %q", got, CodeInternal)
	}
	if got := Sentinel("NOPE"); got != ErrInternal {
		t.Fatalf("Sentinel of an unknown code = %v, want %v", got, ErrInternal)
	}
}

func TestCodeSurvivesWrapping(t *testing.T) {
	inner := New(CodeUnavailable, "the intake is busy")
	outer := Wrap(CodeUnavailable, inner, "gave up on manifest %s", "man-1")
	if got := CodeOf(outer); got != CodeUnavailable {
		t.Fatalf("CodeOf = %q, want %q", got, CodeUnavailable)
	}
	if !errors.Is(outer, ErrUnavailable) {
		t.Fatalf("the wrapped failure does not count as unavailable")
	}
	if !errors.Is(outer, inner) {
		t.Fatalf("the wrapped failure does not carry the one underneath it")
	}
	// And through a wrap that knows nothing about this package.
	wrapped := fmt.Errorf("while filing: %w", outer)
	if got := CodeOf(wrapped); got != CodeUnavailable {
		t.Fatalf("CodeOf through a plain wrap = %q, want %q", got, CodeUnavailable)
	}
}

func TestWrapWithNothingUnderneathIsJustNew(t *testing.T) {
	err := Wrap(CodeNotFound, nil, "no pack %q", "pack-z")
	if got := CodeOf(err); got != CodeNotFound {
		t.Fatalf("CodeOf = %q, want %q", got, CodeNotFound)
	}
	if errors.Unwrap(err) != nil {
		t.Fatalf("there is something underneath a failure built from nothing")
	}
}

func TestErrorTextCarriesTheCodeAndTheCause(t *testing.T) {
	if got := New(CodeNotFound, "no pack %q", "pack-z").Error(); got != `NOT_FOUND: no pack "pack-z"` {
		t.Fatalf("Error() = %q", got)
	}
	inner := errors.New("underneath")
	if got := Wrap(CodeConflict, inner, "already held").Error(); got != "CONFLICT: already held: underneath" {
		t.Fatalf("Error() = %q", got)
	}
	var nilFault *Fault
	if got := nilFault.Error(); got != "" {
		t.Fatalf("a nil fault prints %q", got)
	}
	if nilFault.Unwrap() != nil {
		t.Fatalf("a nil fault has something underneath it")
	}
	if nilFault.Is(ErrConflict) {
		t.Fatalf("a nil fault counts as a conflict")
	}
}

func TestNotFound(t *testing.T) {
	if !NotFound(New(CodeNotFound, "x")) {
		t.Fatalf("a not-found failure is not reported as one")
	}
	if NotFound(New(CodeConflict, "x")) {
		t.Fatalf("a conflict is reported as a not-found")
	}
	if NotFound(nil) {
		t.Fatalf("nothing is reported as a not-found")
	}
}

func TestOneKindDoesNotCountAsAnother(t *testing.T) {
	for _, mine := range Codes() {
		err := New(mine, "x")
		for _, other := range Codes() {
			is := errors.Is(err, Sentinel(other))
			if is != (mine == other) {
				t.Fatalf("a %q failure counts as %q: %v", mine, other, is)
			}
		}
	}
}
