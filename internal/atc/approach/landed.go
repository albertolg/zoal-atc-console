package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival that has landed (A93).
//
// Into Tuxtla on 16 December N508SB touched down on 32 with the visual never
// cleared, because the pilot had never reported the field, and the vectors for
// it were still on record. It was given headings all the way to its stand, and
// "request taxi to gate 5" was answered "negative. turn right heading one four
// five". A vector is for an aircraft in the air, and moving on the surface is
// the tower's and Ground's (FAA JO 7110.65 3-1-1, 3-7-1), so on the ground this
// position has nothing left to say of its own accord, and a pilot who calls it
// is told who does.

const (
	// taxiSpeedKts is slow enough that the aircraft is staying down. Faster, it
	// may be touching and going, and is still this position's arrival.
	taxiSpeedKts = 30.0
	// onTheFieldNM is how far from its reference point an aircraft on the ground
	// is still on this position's field, rather than on a satellite of it.
	onTheFieldNM = 3.0
)

const eventLanded = "approach.landed"

// coordinationCallForGround is a call Ground answers, where Ground is worked on
// this position's own channel (A94, #1460).
const coordinationCallForGround = "approach.call_for_ground"

// groundCall is the transmission Ground answers: the words as Approach heard
// them, on the aircraft's own count of transmissions.
type groundCall struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence,omitempty"`
	TurnID     string  `json:"turnId,omitempty"`
	Ordinal    uint64  `json:"ordinal,omitempty"`
}

// landedHere is the arrival over: nothing cleared, assigned or owed for it
// stands.
type landedHere struct{}

// landed reports an aircraft on the ground and staying there.
func landed(input contract.Input) bool {
	ownship := input.World.Ownship
	return ownship.OnGround && ownship.GroundspeedKts <= taxiSpeedKts
}

// groundHere is the position that works an aircraft on the ground at this
// position's field. There is none at a field with no tower.
func (m *Module) groundHere(ctx context.Context, input contract.Input) (contract.StationView, bool) {
	field, issue := m.field(ctx, input)
	ownship := input.World.Ownship
	fieldPosition := field.Position()
	ownshipPosition := ownship.Position()
	if issue != "" || !fieldPosition.Usable() || !ownshipPosition.Usable() ||
		fieldPosition.DistanceNM(ownship.Position()) > onTheFieldNM {
		return contract.StationView{}, false
	}
	ground, published := m.positionFor(ctx, input, contract.RoleGround)
	return ground, published > 0
}

// onTheGround ends the arrival once the aircraft has slowed to a taxi, and says
// nothing.
//
// Where Ground is worked on this channel too, as at Tuxtla where one controller
// is every position on 118.6, the aircraft is passed to it here, so the pilot's
// next call reaches the seat that can answer it. On a channel of its own Ground
// is named when the pilot calls: most have been told by Tower, or know.
func (m *Module) onTheGround(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.HandedTo != "" || !landed(input) {
		return rec.Silent("approach_aircraft_on_the_ground")
	}
	rec.Add(eventLanded, landedHere{})
	if ground, found := m.groundHere(ctx, input); found && ground.FrequencyHz == input.Station.FrequencyHz {
		m.passToGround(rec, state, input, ground)
	}
	return rec.Silent("approach_arrival_landed", cancelOutstanding(state)...)
}

// passToGround tells Ground the aircraft is theirs.
func (m *Module) passToGround(rec *recorder, state State, input contract.Input, ground contract.StationView) {
	rec.Add(eventHandedOff, handedOff{To: contract.RoleGround, FrequencyHz: ground.FrequencyHz})
	rec.coordinate(coordinationHandoff, contract.RoleGround, ground.ID, handoff{
		Callsign: input.Flight.Callsign, Runway: state.Runway,
		Emergency: handedEmergency(state.Emergency), Problem: emergencyProblem(state.Emergency),
	})
}

// calledFromTheGround answers a pilot who calls this position after landing,
// whatever they ask for: it is Ground's. An emergency, a radio check and an
// acknowledgement are answered as they are anywhere, and are not taken here.
func (m *Module) calledFromTheGround(ctx context.Context, rec *recorder, state State, input contract.Input, said hearing) (contract.Outcome, bool, error) {
	if !landed(input) {
		return contract.Outcome{}, false, nil
	}
	heard := said.primary().Intent
	switch heard {
	case intentDistress, intentUrgency, intentRadioCheck, intentAcknowledgement:
		return contract.Outcome{}, false, nil
	}
	timers := cancelOutstanding(state)
	rec.Add(eventLanded, landedHere{})
	ground, found := m.groundHere(ctx, input)
	if !found {
		// Nobody works the surface here. A question is still looked into; a
		// request for a level or an approach is not granted to a parked aircraft.
		if heard == intentOffProcedure || heard == intentUnknown {
			outcome, err := m.unplaced(ctx, rec, State{Facility: state.Facility}, input)
			if err != nil {
				return contract.Outcome{}, false, err
			}
			outcome.Timers = append(timers, outcome.Timers...)
			return outcome, true, err
		}
		outcome, err := rec.speak(input, contract.CategoryAdvisory, rogerWords(input.Flight.Callsign), timers...)
		return outcome, true, err
	}
	m.passToGround(rec, state, input, ground)
	if ground.FrequencyHz == input.Station.FrequencyHz {
		if heard == intentReadback && !said.asksMore() {
			// Of an instruction that is over. Silence ends the wait for it, and
			// the next call is Ground's.
			outcome, err := rec.Silent("approach_read_back_after_landing", timers...)
			return outcome, true, err
		}
		// The pilot has asked, and one controller does not ask them to ask
		// again. Ground answers the words they said, and taking them here in
		// silence is what sends their next call straight to Ground.
		rec.Tell(contract.CoordinationEffect{
			Kind: coordinationCallForGround, From: contract.RoleApproach, To: contract.RoleGround,
		}, groundCall{
			Text: input.Transcript.Text, Confidence: input.Transcript.Confidence,
			TurnID: input.Transcript.TurnID, Ordinal: input.Transcript.Ordinal,
		})
		outcome, err := rec.Silent("approach_call_given_to_ground", timers...)
		return outcome, true, err
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction,
		contactWords(input.Flight.Callsign, line("position_ground"), ground.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements(string(contract.RoleGround), ground.FrequencyHz, input.Station.FrequencyHz), timers...)
	return outcome, true, err
}

// asksMore is a readback with a request behind it: "heading one four five, and
// request taxi to gate five".
func (h *hearing) asksMore() bool {
	for _, other := range h.Others {
		if other.Intent == intentOffProcedure || other.Intent == intentUnknown {
			return true
		}
	}
	return false
}

// groundAnswersHere reports an aircraft that has landed where Ground is worked
// on this channel, so what it says is Ground's to read.
func (m *Module) groundAnswersHere(ctx context.Context, input contract.Input) bool {
	if !landed(input) {
		return false
	}
	ground, found := m.groundHere(ctx, input)
	return found && ground.FrequencyHz == input.Station.FrequencyHz
}

// offersTaxi is the one call to make here after landing: where Ground is on a
// channel of its own and the pilot has not been sent there. On this channel
// Ground offers its own.
func (m *Module) offersTaxi(ctx context.Context, state State, input contract.Input) bool {
	if state.HandedTo == string(contract.RoleGround) {
		return false
	}
	ground, found := m.groundHere(ctx, input)
	return found && ground.FrequencyHz != input.Station.FrequencyHz
}
