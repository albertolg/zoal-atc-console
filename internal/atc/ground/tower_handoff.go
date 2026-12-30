package ground

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// holdShortReport is the pilot saying they have stopped where they were told
// to. What happens next depends on why they were stopped there.
func (m *Module) holdShortReport(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	runway := slot(judged, "runway", "hold_short")
	rec.Add(eventHoldShortAcknowledged, holdShortAcknowledged{Runway: runway})

	// A taxi across a runway has two runways the pilot may report: the hold
	// short in the way and the destination. The destination counts even while
	// the hold short is still in force, because an aircraft that crossed
	// without Tower would otherwise be answered "roger" at its departure runway
	// and never handed over.
	sentThere := state.Taxi != nil &&
		(samePavement(nil, runway, state.Taxi.HoldShort) ||
			(state.Taxi.DestinationRunway && sameRunway(state.Taxi.Destination, runway)))
	if !sentThere {
		// Holding short of something Ground did not send them to. It is
		// acknowledged and nothing is decided from it.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	instruction := *state.Taxi

	// An aircraft stopped at the hold line Ground sent it to has complied with
	// the instruction, so the readback is not chased. The instruction is
	// recorded as heard and not as read back, because the pilot did not repeat
	// it.
	confirming := []contract.TimerChange{cancelReadbackTimer(instruction.ID)}
	if !instruction.Heard {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: instruction.ID})
	}

	// One that goes over that runway first is at the line where it does, unless it is
	// at the end of its route.
	field, _ := m.field(ctx, input)
	crossing := instruction.atItsOwnCrossing(field)
	if crossing {
		end := field.nodes[instruction.DestinationNode]
		here := input.World.Ownship.Position()
		crossing = !here.Usable() || here.SurfaceMeters(end.Position()) > arrivedMeters
	}
	if instruction.DestinationRunway && sameRunway(instruction.Destination, runway) && !crossing {
		// They are where Ground sent them, and the runway is not Ground's.
		return m.handOffToTower(ctx, rec, input, runway,
			handoffForDeparture, beyondTheRunway(nil, instruction, runway, handoffForDeparture), true, nil, confirming...)
	}
	// A runway in the way of somewhere else. The aircraft goes to Tower for
	// that too, and comes back with the taxi unfinished.
	return m.requestCrossing(ctx, rec, state, input, instruction.HoldShort, confirming...)
}

// crossingRequest is a pilot asking to cross a runway, which Ground answers by
// offering the aircraft to Tower.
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

// requestCrossing gives the aircraft to Tower for a runway in its way. It is
// the only path in this package from a hold short to a crossing: Ground has no
// authority over a runway, so the position that owns it says the clearance
// itself.
func (m *Module) requestCrossing(ctx context.Context, rec *recorder, state State, input contract.Input, runway string, also ...contract.TimerChange) (contract.Outcome, error) {
	if state.AwayAtTower != "" && sameRunway(state.AwayAtTower, runway) {
		// Already sent. A pilot asking again is told the same thing, and the
		// aircraft is not offered twice.
		tower := m.offeredTower(ctx, state, input)
		return rec.instruct(input, contract.CategoryInstruction,
			contactTowerWords(input.Flight.Callsign, tower, input.Station.FrequencyHz, m.standard(ctx, input)),
			contract.ContactElements("tower", tower, input.Station.FrequencyHz), also...)
	}
	var beyond beyondRunway
	var reservedTo *string
	if state.Taxi != nil {
		if state.Taxi.owesHoldShorts() {
			return m.askAgain(rec, state, input, also...)
		}
		field, _ := m.field(ctx, input)
		clear := false
		if reservedTo, clear = m.takeOnward(ctx, input, field, *state.Taxi, runway); !clear {
			return rec.speak(input, contract.CategoryInstruction, holdShortWords(input.Flight.Callsign, runway), also...)
		}
		beyond = beyondTheRunway(field, *state.Taxi, runway, handoffForCrossing)
	}
	return m.handOffToTower(ctx, rec, input, runway, handoffForCrossing, beyond, true, reservedTo, also...)
}

// beyondRunway is what Tower is told of the taxi an aircraft is on when it is
// offered at a runway (crossingCoordination).
type beyondRunway struct {
	destination, intersection string
	anotherCrossing           *bool
	passing                   *linePlace
}

// beyondTheRunway is that for one taxi and runway. Only this position knows the
// route, so only it can say whether another crossing follows. The route's hold
// shorts say so: the next one is the runway it departs from, or it is another
// crossing.
func beyondTheRunway(field *diagram, taxi TaxiInstruction, runway, purpose string) beyondRunway {
	beyond := beyondRunway{destination: taxi.Destination, intersection: taxi.Intersection}
	if purpose != handoffForCrossing {
		return beyond
	}
	beyond.passing = field.onlyPasses(taxi, runway)
	if !taxi.DestinationRunway {
		return beyond
	}
	if left := holdsAfter(field, &taxi, runway); len(left) > 0 {
		rest := taxi
		rest.setHolds(left)
		another := !samePavement(field, left[0].Runway, taxi.Destination) || rest.atItsOwnCrossing(field)
		beyond.anotherCrossing = &another
	}
	return beyond
}

// handOffToTower offers the aircraft to Tower at a runway. Both ways of getting
// there use it, the pilot reporting and Ground watching them arrive, so both
// get the same answer.
//
// ready is the pilot at the hold line asking for the runway now. On a channel
// Tower shares, where one controller works both, Tower is told so and answers
// the request itself. reservedTo is where the route is reserved to once the
// pavement past the runway has been taken (takeOnward).
func (m *Module) handOffToTower(ctx context.Context, rec *recorder, input contract.Input, runway, purpose string, beyond beyondRunway, ready bool, reservedTo *string, also ...contract.TimerChange) (contract.Outcome, error) {
	// The offer names the position the pilot will be sent to. A field may have
	// several Tower positions, and one that agreed to take the aircraft must be
	// the one it calls.
	tower := m.channelFor(ctx, input, contract.RoleTower)
	sameFrequency := tower != 0 && tower == input.Station.FrequencyHz
	// Offered, not handed over: a transfer of communications belongs after the
	// receiving controller has the aircraft (FAA JO 7110.65 2-1-14). Nothing is
	// said until Tower answers or handoffTimer runs out.
	rec.Add(eventHandoffOffered, handoffOffered{Runway: runway, Purpose: purpose, Channel: tower, ReservedTo: reservedTo})
	rec.coordinateAt(coordinationHandoff, contract.RoleTower, contract.StationOn(ctx, m.stations, input.Station.Facility, contract.RoleTower, tower),
		crossingCoordination{
			Runway: runway, Callsign: input.Flight.Callsign,
			Purpose: purpose, Destination: beyond.destination, Intersection: beyond.intersection,
			AnotherCrossing: beyond.anotherCrossing, Passing: beyond.passing,
			SameFrequency: sameFrequency, Ready: ready && sameFrequency,
		})
	return rec.Silent("ground_handoff_offered",
		append(also, handoffTimer(runway, input.Since()))...)
}

// sendToTower is the transfer itself, once somebody has agreed to take the
// aircraft or the wait for that has run out.
func (m *Module) sendToTower(ctx context.Context, rec *recorder, state State, input contract.Input, runway string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	rec.Add(eventHandedToTower, handedToTower{Runway: runway, Purpose: state.OfferedPurpose, At: input.Since(), ID: input.TransmissionID()})
	tower := m.offeredTower(ctx, state, input)
	if tower != 0 && tower == input.Station.FrequencyHz {
		// One controller works both, so there is nothing to transfer and
		// nothing worth saying.
		return rec.Silent("ground_handed_to_tower_on_this_frequency", cancelHandoffTimer(runway))
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction,
		contactTowerWords(callsign, tower, input.Station.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements("tower", tower, input.Station.FrequencyHz), cancelHandoffTimer(runway))
	if said := outcome.Transmission; said != nil && state.OfferedPurpose != handoffForCrossing {
		said.RunwayWaits = m.standsEmpty(ctx, input, runway)
	}
	return outcome, err
}

const (
	// handoffRepeatAfter is how long a pilot sent to Tower may stay on this
	// frequency before being told again.
	handoffRepeatAfter = time.Minute
	// handoffRepeats is how many times it is said again before this position
	// stops.
	handoffRepeats = 2
	// handoffUnknownAfter is how long a call nobody has reported on stops
	// another: on a busy channel it can still be waiting to be said, and one
	// behind it would send the pilot back to Tower after they had returned.
	handoffUnknownAfter = 4 * time.Minute
	// handoffRepeatStands is how long a repeat stays true while it waits for the
	// channel. After that it is not said.
	handoffRepeatStands = 30 * time.Second
)

// reachedTower is a pilot sent to Tower seen on the channel they were sent to,
// for the first time since. The transfer of communications is complete, and
// whatever brings them back here, it is not that they never heard it.
func (m *Module) reachedTower(ctx context.Context, state State, input contract.Input) bool {
	return state.HandedRunway != "" && input.Flight.ActiveFrequencyHz != 0 &&
		input.Flight.ActiveFrequencyHz == m.offeredTower(ctx, state, input)
}

// repeatHandoff tells an aircraft sent to Tower and still on this frequency a
// minute after it heard so to contact Tower again. The transfer is not complete until the
// pilot is on the new frequency (FAA JO 7110.65 2-1-17). A call that was never
// heard left one standing at the runway with every departure behind it.
func (m *Module) repeatHandoff(ctx context.Context, state State, input contract.Input) (contract.Outcome, bool, error) {
	runway := state.HandedRunway
	if runway == "" || !state.HandedToTower && state.AwayAtTower == "" || !input.World.Ownship.OnGround ||
		state.HandoffRepeats >= handoffRepeats || input.Since().Sub(state.HandedAt) < handoffRepeatAfter {
		return contract.Outcome{}, false, nil
	}
	if state.HandedID != "" && input.Since().Sub(state.HandedAt) < handoffUnknownAfter {
		return contract.Outcome{}, false, nil
	}
	tower := m.offeredTower(ctx, state, input)
	if tower == input.Station.FrequencyHz {
		// One controller works both.
		return contract.Outcome{}, false, nil
	}
	rec := &recorder{}
	rec.Add(eventHandoffRepeated, handoffRepeated{At: input.Since(), ID: input.TransmissionID()})
	outcome, err := rec.instruct(input, contract.CategoryInstruction,
		contactTowerWords(input.Flight.Callsign, tower, input.Station.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements("tower", tower, input.Station.FrequencyHz))
	if outcome.Transmission != nil {
		outcome.Transmission.StaleAt = input.Since().Add(handoffRepeatStands)
	}
	return outcome, true, err
}
