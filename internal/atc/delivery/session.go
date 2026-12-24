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
// reconnecting tomorrow is the same aggregate as far as the runtime is
// concerned. Delivery would then load yesterday's clearance: a request answered
// as a repeat of a clearance to a field this pilot is no longer going to, a
// transponder checked against a code from another journey, a handoff already
// believed to have happened. Reconnecting after a crash must still resume, so
// the answer cannot be "forget everything on every disconnect".
//
// Three things say this is not the same flight any more, and Delivery can see
// all three without anybody else's help. The pilot is called something else.
// They have filed a different plan. Or nobody has said anything for long enough
// that whatever was outstanding no longer is.
//
// What this cannot do is retire anything shared — a facility-wide code
// reservation, a public strip, another role's belief about the same aircraft.
// None of those exist yet, which is why this is sufficient today and will not
// be once DEL-SQUAWK-002 and DEL-STRIP-001 land.

// endedBecause is why a session was retired, recorded rather than inferred so
// an operator reading the journal sees which of the three fired.
const (
	endedPilotSaidSo     = "pilot_ended"
	endedCallsignChanged = "callsign_changed"
	endedPlanChanged     = "flight_plan_changed"
	endedGoneQuiet       = "gone_quiet"
)

// retire decides whether the state loaded for this flight is still about the
// flight in front of us, and returns the state the turn should be decided
// against.
//
// The second return is the reason, empty when nothing was retired. Nothing is
// retired from an empty state: a controller that has decided nothing has
// nothing to be wrong about.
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

// pilotSaidSo is the person in the cockpit saying the journey is over.
//
// It is first because it is the only one of the four that is not an inference.
// The other three are this controller working out from evidence that the flight
// changed; this is being told. It needs no frequency check and no clearance in
// force: a pilot who has finished flying is not addressing Delivery, they are
// closing the aeroplane.
func pilotSaidSo(input contract.Input) bool {
	return input.Kind == contract.InputWorldChanged &&
		input.WorldEvent != nil &&
		input.WorldEvent.Kind == contract.WorldSessionEnded
}

// callsignChanged is the pilot being called something else.
//
// Only a change between two known names counts. A callsign arriving where there
// was none is the simulator finally reporting one, and a callsign going missing
// is a fact this controller lost rather than a different aircraft — treating
// either as a new flight would throw away a live clearance over a telemetry
// gap. Which of those two is which is D34's problem, not this one's.
func callsignChanged(state State, input contract.Input) bool {
	was := strings.TrimSpace(state.Callsign)
	now := strings.TrimSpace(input.Flight.Callsign)
	if was == "" || now == "" {
		return false
	}
	return !strings.EqualFold(was, now)
}

// planChanged is the pilot having filed something else since.
//
// A pilot who loads a new plan has told the console where they are going next,
// in writing, which is a clearer statement that the last journey is over than
// anything they could say on the radio.
// A plan appearing where this session had none counts. Filing is a statement
// about the journey ahead, and a pilot who makes one after being worked without
// it has said the last one is over.
//
// Only ever called with a plan actually in hand. A plan that has gone missing is
// deliberately not a change: the fetch can fail, and losing a live clearance
// because a web service was slow would be worse than carrying a stale
// fingerprint until the plan comes back.
func planChanged(state State, filed contract.FlightPlan) bool {
	return strings.TrimSpace(state.PlanFingerprint) != planFingerprint(filed)
}

// goneQuiet is nobody having said anything for long enough that whatever was
// outstanding is not outstanding any more.
//
// Measured from the last turn that decided something rather than from any
// input, because an aircraft parked at a gate produces a world change every
// couple of seconds and none of them is somebody talking. That also keeps this
// from making a declining turn take a state version.
//
// Silence is not evidence while the aircraft is flying the clearance. Delivery
// hears nothing from a departure after handing it to Ground, and a long flight
// is quiet on this frequency for its whole length: AC21, cleared at Toronto for
// Los Angeles, was retired four hours later at FL400 over Nevada, and its strip
// went with it, so Los Angeles Center had no arrival to clear it down on. A
// flight plan stays active until the aircraft lands or the pilot ends the
// flight. On the ground the silence counts again, which is where a pilot
// reconnecting tomorrow will be.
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
// The schema is kept because it is a fact about the record rather than about
// the flight.
func freshSession(state State) State {
	next := initialState()
	next.SchemaVersion = state.SchemaVersion
	return next
}

// planFingerprint is the filed plan reduced to the parts that would make it a
// different flight.
//
// Every field a clearance is composed from is in it, plus the two that identify
// whose plan it is. A plan refetched unchanged fingerprints the same, so a
// SimBrief refresh that changed nothing does not retire a live clearance.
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
