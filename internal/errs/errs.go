// Package errs is the one kind of failure this service reports.
//
// A failure carries a code. The code decides the HTTP status the API answers with, so
// every layer below the API reports failures in these terms and nothing below the API
// knows about HTTP.
package errs

import (
	"errors"
	"fmt"
)

// Code says what kind of failure this is.
type Code string

// The codes the service knows.
const (
	// CodeNotFound is something the caller named that is not there.
	CodeNotFound Code = "NOT_FOUND"
	// CodeBadRequest is a request the service cannot make sense of.
	CodeBadRequest Code = "BAD_REQUEST"
	// CodeConflict is a request that contradicts the state it arrived in.
	CodeConflict Code = "CONFLICT"
	// CodeUnprocessable is a well formed request the service cannot carry out on the
	// data it holds.
	CodeUnprocessable Code = "UNPROCESSABLE"
	// CodeUnavailable is a request the service cannot take right now, but could later:
	// a full intake queue, a regulator that is not answering.
	CodeUnavailable Code = "UNAVAILABLE"
	// CodeInternal is a failure with no better code.
	CodeInternal Code = "INTERNAL"
)

// codes is every code, in the order the boards list them.
var codes = []Code{
	CodeNotFound, CodeBadRequest, CodeConflict,
	CodeUnprocessable, CodeUnavailable, CodeInternal,
}

// Codes hands back every code the service knows.
func Codes() []Code {
	out := make([]Code, len(codes))
	copy(out, codes)
	return out
}

// Known reports whether the code is one the service knows.
func Known(code Code) bool {
	for _, one := range codes {
		if one == code {
			return true
		}
	}
	return false
}

// The value that stands for each kind, created once at package level so that the
// standard matching can answer questions about a failure's kind across calls.
var (
	ErrNotFound      = errors.New("not found")
	ErrBadRequest    = errors.New("bad request")
	ErrConflict      = errors.New("conflict")
	ErrUnprocessable = errors.New("unprocessable")
	ErrUnavailable   = errors.New("unavailable")
	ErrInternal      = errors.New("internal")
)

// sentinels ties each code to the one value that stands for it.
var sentinels = map[Code]error{
	CodeNotFound:      ErrNotFound,
	CodeBadRequest:    ErrBadRequest,
	CodeConflict:      ErrConflict,
	CodeUnprocessable: ErrUnprocessable,
	CodeUnavailable:   ErrUnavailable,
	CodeInternal:      ErrInternal,
}

// Sentinel hands back the value that stands for a kind.
func Sentinel(code Code) error {
	if one, ok := sentinels[code]; ok {
		return one
	}
	return ErrInternal
}

// Fault is one failure: a code, what happened, and possibly the failure underneath.
//
// Only the pointer carries the behaviour, which is what callers hold.
type Fault struct {
	Code  Code
	What  string
	Cause error
}

// Error prints the code, the sentence, and the failure underneath.
func (f *Fault) Error() string {
	if f == nil {
		return ""
	}
	if f.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", f.Code, f.What, f.Cause)
	}
	return fmt.Sprintf("%s: %s", f.Code, f.What)
}

// Unwrap hands back the failure this one grew out of.
func (f *Fault) Unwrap() error {
	if f == nil {
		return nil
	}
	return f.Cause
}

// Is answers whether this fault counts as the target.
func (f *Fault) Is(target error) bool {
	if f == nil || target == nil {
		return false
	}
	var other *Fault
	if errors.As(target, &other) {
		return other != nil && f.Code == other.Code
	}
	return target == Sentinel(f.Code)
}

// New builds a failure with a code.
func New(code Code, format string, args ...any) error {
	if !Known(code) {
		code = CodeInternal
	}
	return &Fault{Code: code, What: fmt.Sprintf(format, args...)}
}

// Wrap builds a failure that carries the failure underneath it.
func Wrap(code Code, cause error, format string, args ...any) error {
	if cause == nil {
		return New(code, format, args...)
	}
	if !Known(code) {
		code = CodeInternal
	}
	return &Fault{Code: code, What: fmt.Sprintf(format, args...), Cause: cause}
}

// CodeOf reads the code off a failure.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	var f *Fault
	if errors.As(err, &f) && f != nil {
		return f.Code
	}
	for _, code := range codes {
		if errors.Is(err, Sentinel(code)) {
			return code
		}
	}
	return CodeInternal
}

// NotFound reports whether a failure says something was not there.
func NotFound(err error) bool {
	return CodeOf(err) == CodeNotFound
}
