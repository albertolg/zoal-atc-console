package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// When this controller's memory of an aircraft stops being about that aircraft.
//
// A flight ID comes from the plugin installation, so the same simulator
// reconnecting for another journey loads the earlier one's state. Reconnecting
// after a crash must still resume, so a disconnect alone does not end a
// session. It ends when the pilot says so, the callsign changes, a different
// plan is filed, or nothing has been decided for long enough.

// Why a session was retired, recorded so an operator can see which rule
// applied.
const (
	endedPilotSaidSo     = "pilot_ended"
	endedCallsignChanged = "callsign_changed"
	endedPlanChanged     = "flight_plan_changed"
	endedGoneQuiet       = "gone_quiet"
)

// retire decides whether the state loaded for this flight is still about the
// flight in front of us, and returns the state the turn should be decided
// against. The second return is the reason, empty when nothing was retired. A
// state that has decided nothing is never retired.
func retire(state State, input contract.Input, filed contract.FlightPlan, hasPlan bool) (State, string) {
	if state.decidedNothing() {
		return state, ""
	}
	switch {
	case pilotSaidSo(input):
		return freshSession(state), endedPilotSaidSo
	case callsignChanged(state, input):
		return freshSession(state), endedCallsignChanged
	case hasPlan && planChanged(state, filed):
		return freshSession(state), endedPlanChanged
	case goneQuiet(state, input):
		return freshSession(state), endedGoneQuiet
	}
	return state, ""
}

// decidedNothing reports whether this controller has anything worth retiring.
func (s *State) decidedNothing() bool {
	return s.Clearance == nil && s.Requested == nil && !s.ContactEstablished
}

// pilotSaidSo is the pilot ending the flight. It is checked first because it is
// stated rather than inferred, and it needs no frequency check because it is
// not addressed to Delivery.
func pilotSaidSo(input contract.Input) bool {
	return input.Kind == contract.InputWorldChanged &&
		input.WorldEvent != nil &&
		input.WorldEvent.Kind == contract.WorldSessionEnded
}

// callsignChanged is the pilot being called something else. Only a change
// between two known names counts: a callsign appearing or going missing is a
// telemetry gap, and must not discard a live clearance.
func callsignChanged(state State, input contract.Input) bool {
	was := strings.TrimSpace(state.Callsign)
	now := strings.TrimSpace(input.Flight.Callsign)
	if was == "" || now == "" {
		return false
	}
	return !strings.EqualFold(was, now)
}

// planChanged is the pilot having filed something else since. A plan appearing
// where this session had none counts too.
//
// It is only called with a plan in hand. A missing plan is not a change,
// because the lookup can fail and that must not discard a live clearance.
func planChanged(state State, filed contract.FlightPlan) bool {
	return strings.TrimSpace(state.PlanFingerprint) != planFingerprint(filed)
}

// goneQuiet is nothing having been decided for longer than sessionWindow. It
// counts from the last decision rather than the last input, because a parked
// aircraft still produces frequent world changes.
//
// An airborne aircraft with a clearance is never retired this way. Delivery
// normally hears nothing from it for the whole flight, and later positions
// still need its strip.
func goneQuiet(state State, input contract.Input) bool {
	if state.LastDecidedAt.IsZero() {
		return false
	}
	if state.Clearance != nil && airborne(input) {
		return false
	}
	return input.Since().Sub(state.LastDecidedAt) > sessionWindow
}

// freshSession is what Delivery knows about an aircraft it has never worked.
// The schema version is kept because it describes the record, not the flight.
func freshSession(state State) State {
	next := initialState()
	next.SchemaVersion = state.SchemaVersion
	return next
}

// planFingerprint is a hash of the parts of a filed plan that would make it a
// different flight. A plan refetched unchanged has the same fingerprint, so it
// does not retire a live clearance.
func planFingerprint(plan contract.FlightPlan) string {
	if plan.IsZero() {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%.0f\x00%s\x00%s",
		strings.ToUpper(strings.TrimSpace(plan.Callsign)),
		strings.ToUpper(strings.TrimSpace(plan.Origin)),
		strings.ToUpper(strings.TrimSpace(plan.Destination)),
		plan.CruiseAltitudeFt,
		strings.ToUpper(strings.TrimSpace(plan.AircraftICAO)),
		strings.ToUpper(strings.TrimSpace(plan.Route)),
	)))
	return hex.EncodeToString(sum[:8])
}
