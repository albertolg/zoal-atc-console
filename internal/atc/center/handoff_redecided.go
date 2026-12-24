package center

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// sayHandoffAgain tells a pilot this position already handed on where to go,
// decided again from where the aircraft is now and how high.
//
// A handoff is said for the sky the aircraft was in when it was given. Off
// Vancouver, Center sent ACA252 to Boundary Bay Departure at 5,000 feet and,
// called again at 16,000, said it a second time: a terminal controller for an
// aircraft climbing to FL360. Where the position that works the aircraft now is
// on another channel, the old handoff is withdrawn and the aircraft handed to
// that one. Otherwise the handoff already given is said again, and repeated
// records it as one of C65's repeats.
func (m *Module) sayHandoffAgain(ctx context.Context, rec *recorder, state State, input contract.Input, repeated bool) (contract.Outcome, error) {
	if outcome, handed, err := m.handOnFromHere(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	if repeated {
		rec.Add(eventHandoffRepeated, handoffRepeated{At: input.Since()})
	}
	return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid),
		contract.ContactElements(state.HandedTo, state.HandoffHz, input.Station.FrequencyHz))
}

// handOnFromHere withdraws a handoff that no longer names who works the
// aircraft where it is, and hands it to whoever does. handled is false where
// the handoff given still stands.
func (m *Module) handOnFromHere(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	fresh, elsewhere := m.worksElsewhere(ctx, state, input)
	if !elsewhere {
		return contract.Outcome{}, false, nil
	}
	before := rec.Mark()
	rec.Add(eventHandoffWithdrawn, handoffWithdrawn{At: input.Since()})
	outcome, handled, err := m.handoff(ctx, rec, fresh, input)
	if err != nil || handled {
		return outcome, true, err
	}
	rec.Rewind(before)
	return contract.Outcome{}, false, nil
}

// worksElsewhere reports that the position the aircraft belongs with now is on
// neither the channel it was handed to nor this one, with the record as it is
// without that handoff.
func (m *Module) worksElsewhere(ctx context.Context, state State, input contract.Input) (State, bool) {
	if state.HandoffHz == 0 || diverting(state) {
		// An emergency was sent to the field it is landing at, and stays sent.
		return state, false
	}
	fresh := state
	fresh.withdrawHandoff()
	next, known := m.nextOwner(ctx, fresh, input)
	return fresh, known && next.ElsewhereThan(state.HandoffHz, input.Station.FrequencyHz)
}

// handoffOverHere reports a handoff that no longer applies: the aircraft is in
// this position's own sky, and the channel it was handed to owns no sky where
// it is or along its track for the next few minutes, at the level it is at or
// the one it is going to.
//
// Off Vancouver, Center handed ACA252 to Boundary Bay Departure at 5,000 feet.
// Thirty-five minutes later, at FL344 three hundred miles north-west, the
// pilot called Center and was told "contact Boundary Bay Departure" again: a
// handoff a controller who handed an aircraft on keeps repeating (C65), long
// after the sky it was given for was behind the aircraft. An arrival handed to
// its approach just short of the boundary keeps its handoff, because that sky
// is ahead of it.
func (m *Module) handoffOverHere(ctx context.Context, state State, input contract.Input) bool {
	if state.HandoffHz == 0 || enroute(contract.Role(state.HandedTo)) || diverting(state) {
		return false
	}
	ownship := input.World.Ownship
	if owner, known := m.owner(ctx, input, ownship.AltitudeFtMSL); !known || !mine(owner, input) {
		return false
	}
	if m.destinationWorks(ctx, input, state.HandoffHz) {
		// The arrival's own approach, which many fields publish with no sky
		// drawn for it: handed over by name, and still where it is going.
		return false
	}
	for _, lead := range handoffStillAhead {
		latitude, longitude := ownship.LatitudeDeg, ownship.LongitudeDeg
		if lead > 0 && ownship.GroundspeedKts > 0 {
			there := ownship.Ahead(lead)
			latitude, longitude = there.LatitudeDeg, there.LongitudeDeg
		}
		for _, level := range []float64{ownship.AltitudeFtMSL, m.levelAfter(ctx, state, input, lead)} {
			if m.channelOwnsSky(ctx, input, state.HandoffHz, latitude, longitude, level) {
				return false
			}
		}
	}
	return true
}

// handoffStillAhead is how far along its track an aircraft is looked at for
// the sky it was handed to.
var handoffStillAhead = []time.Duration{0, time.Minute, 2 * time.Minute, 3 * time.Minute, 4 * time.Minute, 5 * time.Minute}

// channelOwnsSky reports a position on a channel among those whose airspace
// contains a point.
func (m *Module) channelOwnsSky(ctx context.Context, input contract.Input, channel contract.FrequencyHz, latitude, longitude, altitudeFt float64) bool {
	if m.covering != nil {
		positions, err := m.covering.Covering(ctx, latitude, longitude, altitudeFt)
		if err != nil {
			return true
		}
		for _, position := range positions {
			if position.FrequencyHz == channel {
				return true
			}
		}
	}
	owner, known := m.ownerAt(ctx, input, latitude, longitude, altitudeFt)
	return known && owner.FrequencyHz == channel
}

// destinationWorks reports a position published at the aircraft's destination
// on a channel.
func (m *Module) destinationWorks(ctx context.Context, input contract.Input, channel contract.FrequencyHz) bool {
	if m.strips == nil || m.stations == nil {
		return false
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil {
		return true
	}
	if !onTheBoard || strip.DestinationICAO == "" {
		return false
	}
	positions, err := m.stations.At(ctx, strip.DestinationICAO)
	if err != nil {
		return true
	}
	for _, position := range positions {
		if position.FrequencyHz == channel {
			return true
		}
	}
	return false
}
