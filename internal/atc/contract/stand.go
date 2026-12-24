package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// StandHold is one flight's claim on one gate or stand.
//
// A stand is shared the way a runway is: whether it is free is a question
// about every other aircraft, and an aircraft taxiing to it does not appear on
// it until it arrives. Two pilots landing a minute apart and asking for a gate
// would both be sent to the same one if the answer came from surveillance
// alone. So the stand is held from the moment Ground names it until the
// aircraft is parked on it or the hold expires.
type StandHold struct {
	// Facility is the airport the stand is at.
	Facility string `json:"facility"`
	// Stand is the stand's published name ("Gate 12", "W5"): stable across
	// dataset rebuilds, where a node identifier is not.
	Stand    string    `json:"stand"`
	FlightID string    `json:"flight_id"`
	Until    time.Time `json:"until"`
}

// Key is the identity of the stand this hold is on.
func (h *StandHold) Key() string {
	return strings.ToUpper(strings.TrimSpace(h.Facility)) + ":" + strings.ToUpper(strings.TrimSpace(h.Stand))
}

func (h *StandHold) Validate() error {
	switch {
	case strings.TrimSpace(h.Facility) == "":
		return fmt.Errorf("atc contract: stand hold needs a facility")
	case strings.TrimSpace(h.Stand) == "":
		return fmt.Errorf("atc contract: stand hold needs a stand")
	case strings.TrimSpace(h.FlightID) == "":
		return fmt.Errorf("atc contract: stand hold needs a flight")
	case h.Until.IsZero():
		// A hold with no expiry is a gate nothing can give back once the
		// console that took it dies.
		return fmt.Errorf("atc contract: stand hold needs an expiry")
	}
	return nil
}

// Stands is the stand-authority port: who a stand is held for, so it is not
// given to two aircraft at once.
type Stands interface {
	// Hold gives the stand to one flight until the stated time. It reports the
	// hold that stands afterwards and whether this caller has it. The holder
	// re-taking its own stand extends it rather than being refused.
	Hold(ctx context.Context, hold StandHold) (StandHold, bool, error)
	// Release gives the stand back. Only the flight holding it may.
	Release(ctx context.Context, facility, stand, flightID string) error
}
