package ground

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// holdShortReport is the pilot saying they have stopped where they were told
// to. What happens next depends on why they were stopped there.
func (m *Module) holdShortReport(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	runway := slot(judged, "runway", "hold_short")
	rec.Add(eventHoldShortAcknowledged, holdShortAcknowledged{Runway: runway})

	// Two runways can be the one they were sent to, and this used to know about
	// only one of them.
	//
	// A taxi to a runway across another runway carries both: destination 05,
	// hold short of 15R. Comparing the report against the hold short alone made
	// "holding short of runway zero five" — the pilot reporting they had
	// arrived where Ground sent them — into a report about pavement Ground knew
	// nothing about, answered "roger" and decided nothing. The branch below
	// that hands the aircraft to Tower was unreachable for every taxi that had
	// a runway in the way of it.
	//
	// A live aircraft sat at the threshold of 05 because of it. It had missed
	// the reissued hold short, crossed 15R, taxied to its departure runway,
	// reported holding short of it, and been told "roger" — so Ground never
	// offered it to Tower, and the pilot eventually tuned Tower themselves and
	// put the aeroplane somewhere Ground could not transmit to at all.
	sentThere := state.Taxi != nil &&
		(samePavement(nil, runway, state.Taxi.HoldShort) ||
			(state.Taxi.DestinationRunway && sameRunway(state.Taxi.Destination, runway)))
	if !sentThere {
		// They are holding short of something Ground did not send them to.
		// Acknowledged, and nothing is decided from it.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	instruction := *state.Taxi

	// An aircraft stopped at the hold line Ground sent it to has received the
	// instruction and complied with it, which is better evidence than reading
	// it back. Going on asking for the readback is a controller occupying the
	// frequency to ask about something already done — and on the flight that
	// found this, the pilot was asked twice while sitting at the line.
	//
	// It is recorded as heard rather than read back, because it is not a
	// readback: Ground knows the words arrived, and does not claim the pilot
	// repeated them.
	confirming := []contract.TimerChange{cancelReadbackTimer(instruction.ID)}
	if !instruction.Heard {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: instruction.ID})
	}

	if instruction.DestinationRunway && sameRunway(instruction.Destination, runway) {
		// They are where Ground sent them, and the runway is not Ground's.
		return m.handOffToTower(ctx, rec, input, runway,
			handoffForDeparture, instruction.Destination, instruction.Intersection, true, confirming...)
	}
	// A runway in the way of somewhere else. The aircraft goes to Tower for
	// that too, and comes back with the taxi unfinished.
	return m.requestCrossing(ctx, rec, state, input, instruction.HoldShort, confirming...)
}

// crossingRequest is a pilot asking to cross a runway. Ground answers by asking
// somebody else.
func (m *Module) crossingRequest(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	field, issue := m.field(ctx, input)
	if field == nil {
		return rec.noDiagram(input, issue)
	}
	runway := slot(judged, "runway", "hold_short")
	resolved, known := field.surface.FindRunway(runway)
	if !known {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	// Said back the way the diagram names it, not the way it was transcribed.
	return m.requestCrossing(ctx, rec, state, input, spokenName(resolved, runway))
}

// requestCrossing gives the aircraft to Tower for a runway in its way.
//
// This is the only path in this package from a hold short to a crossing, and it
// leaves the package on purpose. Ground has no authority over a runway and
// cannot give away what it does not own, and it no longer asks on the pilot's
// behalf either: the aircraft goes to the position that owns the pavement, and
// that position says the words itself.
func (m *Module) requestCrossing(ctx context.Context, rec *recorder, state State, input contract.Input, runway string, also ...contract.TimerChange) (contract.Outcome, error) {
	if state.AwayAtTower != "" && sameRunway(state.AwayAtTower, runway) {
		// Already sent. A pilot asking again while the handoff is in flight is
		// told the same thing, and this position does not offer them twice.
		tower := m.offeredTower(ctx, state, input)
		return rec.instruct(input, contract.CategoryInstruction,
			contactTowerWords(input.Flight.Callsign, tower, input.Station.FrequencyHz, m.standard(ctx, input)),
			contract.ContactElements("tower", tower, input.Station.FrequencyHz), also...)
	}
	destination, intersection := "", ""
	if state.Taxi != nil {
		destination, intersection = state.Taxi.Destination, state.Taxi.Intersection
	}
	return m.handOffToTower(ctx, rec, input, runway, handoffForCrossing, destination, intersection, true, also...)
}

// handOffToTower ends Ground's part of the movement.
//
// The departure runway is Tower's, so an aircraft that has reached it has run
// out of things Ground can do for it. It is one function because it happens two
// ways — the pilot reports holding short, or Ground watches them arrive — and a
// controller that said something different depending on which came first would
// be two controllers.
//
// ready is the pilot at the hold line asking for the runway now. On a channel
// Tower shares — a field publishing no Ground, where the tower controller works
// both — Tower is told so, and answers the request itself.
func (m *Module) handOffToTower(ctx context.Context, rec *recorder, input contract.Input, runway, purpose, destination, intersection string, ready bool, also ...contract.TimerChange) (contract.Outcome, error) {
	// The offer is for the position the pilot will be sent to. At KLAX on 8
	// December it named none: FFT3303 had landed with Tower North, so its
	// crossing of 25R was agreed with Tower North, and the pilot was then sent
	// to Tower South, which had never heard of it and took it for a departure
	// (G90).
	tower := m.channelFor(ctx, input, contract.RoleTower)
	sameFrequency := tower != 0 && tower == input.Station.FrequencyHz
	// Offered, not handed over. A transfer of communications belongs after the
	// receiving controller has the aircraft (FAA JO 7110.65 2-1-14), and until
	// this existed Ground told the pilot to change frequency and found out
	// afterwards whether anybody had agreed to work them.
	//
	// Nothing is said yet. The wait is one hop across Redis, and it is bounded
	// so a facility hosting no Tower sends the aircraft rather than parking it
	// at the hold short forever.
	rec.Add(eventHandoffOffered, handoffOffered{Runway: runway, Purpose: purpose, Channel: tower})
	rec.coordinateAt(coordinationHandoff, contract.RoleTower, contract.StationOn(ctx, m.stations, input.Station.Facility, contract.RoleTower, tower),
		crossingCoordination{
			Runway: runway, Callsign: input.Flight.Callsign,
			Purpose: purpose, Destination: destination, Intersection: intersection,
			SameFrequency: sameFrequency, Ready: ready && sameFrequency,
		})
	return rec.Silent("ground_handoff_offered",
		append(also, handoffTimer(runway, input.Since()))...)
}

// sendToTower is the transfer itself, once somebody has agreed to take the
// aircraft or the wait for that has run out.
func (m *Module) sendToTower(ctx context.Context, rec *recorder, state State, input contract.Input, runway string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	rec.Add(eventHandedToTower, handedToTower{Runway: runway, Purpose: state.OfferedPurpose})
	tower := m.offeredTower(ctx, state, input)
	if tower != 0 && tower == input.Station.FrequencyHz {
		// One controller works both: there is nothing to transfer, and a pilot
		// told "remain this frequency" by the voice they are already talking to
		// is being told about the console's bookkeeping. Out of Queenstown the
		// taxi was given, and before it was read back "remain this frequency"
		// followed it (G69).
		return rec.Silent("ground_handed_to_tower_on_this_frequency", cancelHandoffTimer(runway))
	}
	return rec.instruct(input, contract.CategoryInstruction,
		contactTowerWords(callsign, tower, input.Station.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements("tower", tower, input.Station.FrequencyHz), cancelHandoffTimer(runway))
}
