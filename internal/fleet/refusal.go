package fleet

import (
	"errors"
)

// ErrBoardIncomplete is a request missing what every aircraft needs.
var ErrBoardIncomplete = errors.New("callsign, airport and destination are required")

// Failure is why the fleet did not do what was asked.
type Failure int

const (
	// Unavailable is shared state, or the cockpit, not answering.
	Unavailable Failure = iota
	// Unplaceable is an aircraft that cannot be placed where it was
	// asked to be: no such airport, stand or frequency.
	Unplaceable
	// Conflict is a flight another console already owns.
	Conflict
	// NotFlown is a flight the fleet does not fly.
	NotFlown
)

// Refusal carries why the fleet refused, beside what went wrong. Its text
// is the cause's alone.
type Refusal struct {
	Failure Failure
	Err     error
}

func (e *Refusal) Error() string { return e.Err.Error() }

func (e *Refusal) Unwrap() error { return e.Err }

// Refuse wraps err with why the fleet refused.
func Refuse(failure Failure, err error) error {
	if err == nil {
		return nil
	}
	return &Refusal{Failure: failure, Err: err}
}

// FailureOf is why the fleet refused err: Unavailable for anything it did
// not classify.
func FailureOf(err error) Failure {
	if refused, ok := errors.AsType[*Refusal](err); ok {
		return refused.Failure
	}
	return Unavailable
}
