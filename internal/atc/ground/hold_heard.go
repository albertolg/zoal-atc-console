package ground

import (
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A taxiing aircraft told to hold behind traffic, and whether it has heard so.
//
// On a jammed channel the words can wait for minutes, and the reason for them
// can clear, come back and clear again before they are said. A "continue taxi"
// decided each time would wait behind them, and the pilot would hear stop and
// go for traffic long gone. So nothing more is said about a hold until word of
// it comes, and then one "continue taxi" where the way is clear.

// holdUnknownAfter is how long a hold nobody has reported on is waited for: it
// may still be in line for the channel, and nothing here can tell that from a
// result that was lost. It is as long as for a "contact Tower"
// (handoffUnknownAfter). A "continue taxi" said after it keeps its place behind
// the hold, so being wrong costs two calls and nothing else.
const holdUnknownAfter = 4 * time.Minute

// holdWaiting reports a hold that may still be waiting to be said.
func holdWaiting(state State, input contract.Input) bool {
	return state.HoldID != "" && input.Since().Sub(state.HoldAt) < holdUnknownAfter
}

// holdUnheard reports a hold the pilot may never have heard: reported so, or
// not reported on for too long.
func holdUnheard(state State, input contract.Input) bool {
	return state.HoldUnheard || state.HoldID != "" && !holdWaiting(state, input)
}

// sayHold is "hold position" for the aircraft ahead.
func sayHold(rec *recorder, input contract.Input, ahead contract.Track, meters float64, ramp bool) (contract.Outcome, error) {
	return holdForTrack(rec, input, ahead, meters, ramp, nil)
}

func holdForTrack(rec *recorder, input contract.Input, ahead contract.Track, meters float64, ramp bool, merge *mergeHold) (contract.Outcome, error) {
	rec.Add(eventSpacingHeld, spacingHeld{
		Merge: merge, TrackID: ahead.ID, Meters: meters, At: input.Since(), Ramp: ramp, ID: input.TransmissionID(),
	})
	words := line("hold_position_traffic_ahead")
	if described := strings.TrimSpace(ahead.AircraftType); described != "" {
		words = line("hold_position_ahead", "traffic", described)
	}
	if merge != nil {
		words = line("hold_position_traffic")
	}
	return rec.instruct(input, contract.CategoryInstruction, address(input.Flight.Callsign, words),
		[]contract.Element{contract.Actionless(contract.ElementHoldPosition)})
}

// sayContinue ends the hold. Where the way cleared while the hold was still
// waiting to be said, the words keep the place in line they have been owed
// since, so an aircraft that has just stopped is not sent to the back of it.
func sayContinue(rec *recorder, state State, input contract.Input, meters float64) (contract.Outcome, error) {
	rec.Add(eventSpacingResumed, spacingResumed{Meters: meters, ID: input.TransmissionID()})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, goOnWords(input.Flight.Callsign, state.Taxi),
		[]contract.Element{contract.Actionless(contract.ElementContinueTaxi)})
	if outcome.Transmission != nil {
		outcome.Transmission.OwedSince = state.ClearSince
	}
	return outcome, err
}

// afterWhatWasSaid moves the place a "continue taxi" is owed to behind anything
// said to an aircraft while it is held with the way clear. A hold repeated to a
// pilot who read it back wrong, played after the "continue taxi", would leave
// them holding for good.
func afterWhatWasSaid(state State, input contract.Input, outcome contract.Outcome) (contract.Outcome, error) {
	if state.SpacingHeld == "" || state.ClearSince.IsZero() || outcome.Transmission == nil ||
		slices.ContainsFunc(outcome.Events, func(event contract.DomainEvent) bool { return event.Kind == eventSpacingResumed }) {
		return outcome, nil
	}
	// A moment later, because two of the same moment have no order in the line.
	event, err := contract.Event(eventWayClear, wayClear{Since: input.Since().Add(time.Millisecond)})
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append(slices.Clone(outcome.Events), event)
	return outcome, nil
}
