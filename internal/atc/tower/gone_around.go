package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// arrivalOnFinal is an arrival seen lined up to land on this runway, or with no
// runway one that has begun another approach and is not on its final yet.
type arrivalOnFinal struct {
	Runway string `json:"runway"`
}

// noteOnFinal records the first sight of an arrival on its final, so that seen
// later beyond the runway and high it is known to have gone around.
func noteOnFinal(rec *recorder, state State, on pavement, input contract.Input) {
	if state.OnFinal != on.spoken && onTheFinal(on, input.World.Ownship) {
		rec.Add(eventArrivalOnFinal, arrivalOnFinal{Runway: on.spoken})
	}
}

// seenGoingAround is an arrival this position was landing, or had told to
// continue, flying over its threshold too high to be landing: going around
// without a word. It is told what to fly and who to talk to whether or not it
// called.
//
// The test is past the landing threshold, airborne, and more than
// goneAroundAboveFieldFt up; a landing aircraft crosses the threshold at about
// fifty feet. One that was seen on the final has gone around wherever it is by
// then: the next report can be minutes later and miles away. Any other counts
// only near the runway. A touch-and-go or the option climbs away past the
// threshold on purpose, so only a full stop, or an arrival continuing for one,
// is tested.
//
// An arrival this position sent around is told the same way, if it has not
// answered.
func (m *Module) seenGoingAround(ctx context.Context, state State, input contract.Input) (contract.Outcome, bool, error) {
	runway, pavementName, sentAround := "", "", false
	switch {
	case state.HandedTo != "" || input.World.Ownship.OnGround:
		return contract.Outcome{}, false, nil
	case state.Continuing != nil && (state.Continuing.Kind == "" || state.Continuing.Kind == ClearanceLanding):
		runway, pavementName = state.Continuing.Runway, state.Continuing.Pavement
	case state.Clearance != nil && state.Clearance.Kind == ClearanceLanding:
		runway, pavementName = state.Clearance.Runway, state.Clearance.Pavement
	case state.GoAroundIssued && !state.GoAroundAcknowledged && state.WentAroundFrom != "":
		runway, pavementName, sentAround = state.WentAroundFrom, state.WentAroundFrom, true
	default:
		return contract.Outcome{}, false, nil
	}
	elevation, known := m.fieldElevation(ctx, input)
	if !known {
		return contract.Outcome{}, false, nil
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: pavementName}, runway, "")
	if !resolved {
		return contract.Outcome{}, false, nil
	}
	threshold, far, ends := thresholdAndEnd(on)
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	wasOnFinal := sentAround || state.OnFinal == on.spoken
	if !ends || !measurable || (!wasOnFinal && meters > goneAroundWithinMeters) {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	height := ownship.AltitudeFtMSL - elevation
	thresholdPosition := threshold.Position()
	course := thresholdPosition.BearingTo(far.Position())
	if height <= goneAroundAboveFieldFt || alongFrom(threshold, course, ownship.Position()) <= 0 {
		return contract.Outcome{}, false, nil
	}
	rec := &recorder{}
	rec.Add(eventGoAroundSeen, goAroundSeen{Runway: runway, HeightFt: int(height)})
	if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: "went_around"})
	}
	var timers []contract.TimerChange
	if state.Clearance != nil {
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{ID: state.Clearance.ID, Reason: "went_around"})
		timers = append(timers, readbacks.Cancel(state.Clearance.ID))
	}
	if !input.OnFrequency() {
		out, err := rec.Silent("aircraft_not_addressable_on_tower_frequency", timers...)
		return out, true, err
	}
	out, err := m.missedApproach(ctx, rec, state, input, false, timers)
	return out, true, err
}

const (
	// goneAroundAboveFieldFt is how high over the threshold an arrival is
	// not landing. One landing crosses it at fifty feet.
	goneAroundAboveFieldFt = 300
	// goneAroundWithinMeters is how near the runway an aircraft never seen on
	// the final is still going around from it rather than somewhere else.
	goneAroundWithinMeters = 1852
)
