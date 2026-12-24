package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The missed approach.
//
// An approach clearance already authorises the published missed approach, and
// "once an aircraft commences a missed approach, it may be radar vectored"
// (FAA JO 7110.65 4-8-9). Into Chicago "declare missed approach" and "missed
// approach, request vectors for runway two seven right" were each answered
// with the approach clearance the aircraft had just missed, and "go around"
// with "stand by" and then "Approach has no information on that" (A28). A
// controller acknowledges the missed approach and sequences the aircraft for
// another: a heading back toward the downwind, the altitude it climbs to — the
// one the missed approach publishes, never below the altitude the approach is
// joined at — and what the vectors are for, so the pilot can brief it again.

// missedApproach answers a pilot reporting a missed approach.
func (m *Module) missedApproach(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	runway := judged.Slot("runway")
	if runway == "" {
		runway = state.Runway
	}
	timers := cancelOutstanding(state)
	missed := missedApproach{Runway: runway}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, runway)
	if expecting && curvedFinal(procedure) {
		missed.Climbing = true
		rec.Add(eventMissedApproach, missed)
		return m.publishedMissed(ctx, rec, state, input, procedure, runway, timers)
	}
	if !expecting {
		rec.Add(eventMissedApproach, missed)
		return rec.speak(input, contract.CategoryAdvisory,
			address(callsign, line("roger_intentions")), timers...)
	}
	final, drawn := m.finalFor(ctx, input, runway, procedure)
	if !drawn {
		rec.Add(eventMissedApproach, missed)
		return rec.speak(input, contract.CategoryAdvisory,
			address(callsign, line("roger_intentions")), timers...)
	}
	ownship := input.World.Ownship
	altitude := max(missedAltitude(procedure), final.joinAltitude(ownship))
	heading := final.downwindHeading(ownship)
	ground := m.over(ctx, input, final.untilDue(ownship, ownship.Vectored(heading), heading), heading, altitude)
	missed.Climbing = ground.refused || final.walledIn
	rec.Add(eventMissedApproach, missed)
	if missed.Climbing {
		// Low, and the turn is into rising ground: the missed approach the
		// clearance was also for, until it is high enough to be turned (A91).
		return m.publishedMissed(ctx, rec, state, input, procedure, runway, timers)
	}
	altitude = m.raisedOver(ctx, input, altitude, ground.needFt)
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: altitude, HeadingDeg: final.assignedHeading(heading),
		At: input.Since(), HeadingTrueDeg: heading,
	}
	assignment.Phrase = contract.PhraseOf(missedWords(callsign, turnWord(ownship.HeadingDeg, heading), assignment.HeadingDeg,
		altitude, float64(altitude) > ownship.AltitudeFtMSL+100, procedure, runway, m.airportFor(ctx, input)))
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	rec.Add(eventVectorsStarted, vectorsStarted{Vectoring: Vectoring{
		Runway: runway, Ident: procedure.Ident, AltitudeFt: final.joinAltitude(ownship),
	}})
	timers = append(timers, readbacks.Arm(assignment.ID, input.Since()))
	return rec.instruct(input, contract.CategoryInstruction, assignment.Words(), m.assignmentElements(ctx, input, assignment, state.Assigned), timers...)
}

// missedWords is the missed approach acknowledged and the aircraft sequenced
// again: "roger, turn right heading zero niner zero, climb and maintain four
// thousand, vectors ILS runway two seven right approach."
func missedWords(callsign, turn string, heading, altitudeFt int, climbing bool, procedure contract.Procedure, runway string, field contract.Airport) contract.Words {
	verb := verbMaintain
	if climbing {
		verb = verbClimb
	}
	return address(callsign, then(joined(", ", line("roger_clause"), headingClause(turn, heading),
		assignWords(verb, altitudeFt, field),
		line("vectors_approach", "approach", approachRunway(approachName(procedure), runway))), "."))
}

// missedAltitude is the altitude an approach's missed approach climbs to: the
// highest published on the missed approach procedure. A source that does not
// mark the missed approach leaves it read from the legs after the runway, where
// the missed approach point is. Zero where none is published.
func missedAltitude(procedure contract.Procedure) int {
	highest := 0
	if missed := procedure.MissedApproach(); len(missed) > 0 {
		for _, leg := range missed {
			highest = max(highest, leg.AltitudeFt)
		}
		return highest
	}
	for _, segment := range procedure.Segments {
		if segment.Kind != contract.SegmentFinal {
			continue
		}
		past := false
		for _, leg := range segment.Legs {
			if strings.HasPrefix(strings.ToUpper(leg.Fix), "RW") {
				past = true
				continue
			}
			if past && leg.AltitudeFt > highest {
				highest = leg.AltitudeFt
			}
		}
	}
	return highest
}

// cancelOutstanding is every readback this position was still waiting for,
// given up: a clearance for an approach that is over, and an instruction a
// new one replaces.
func cancelOutstanding(state State) []contract.TimerChange {
	var timers []contract.TimerChange
	if state.Approach != nil && !state.Approach.ReadBack {
		timers = append(timers, readbacks.Cancel(state.Approach.ID))
	}
	if state.Assigned != nil && !state.Assigned.ReadBack {
		timers = append(timers, readbacks.Cancel(state.Assigned.ID))
	}
	return timers
}
