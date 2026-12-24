package approach

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handoff sends the arrival to Tower.
//
// It waits for two things: the approach clearance, because an aircraft still
// being worked by this position has nothing to say to Tower yet, and the
// distance, because the runway is Tower's to sequence and ten miles is where
// that starts mattering.
func (m *Module) handoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedTo != "" || state.Approach == nil || !state.Approach.ReadBack {
		// Not before the clearance is read back. Into Miami "cleared ILS
		// runway zero niner approach" was followed two seconds later by
		// "contact Tower", before the pilot had said a word of it (A53).
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if !ownshipPosition.Usable() ||
		!fieldPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	if miles, on, curved := m.onCurvedApproach(ctx, state, input); curved {
		// Measured along the approach: at UGPED an arrival to Queenstown is
		// seven miles from the field and thirty from the runway (A89).
		if !on || miles > towerHandoffNM {
			return contract.Outcome{}, false, nil
		}
	} else if final, drawn := m.clearedFinal(ctx, state, input); drawn {
		// An instrument approach is handed over once the aircraft is on it.
		// Into Vancouver Tower was named in the same second as the ILS
		// clearance, to an aircraft ten miles northeast and pointing away.
		if !final.established(ownship) {
			return contract.Outcome{}, false, nil
		}
	} else if near := fieldPosition.DistanceNM(ownship.Position()); near > towerHandoffNM {
		return contract.Outcome{}, false, nil
	} else if final, drawn := m.visualFinal(ctx, state, input); drawn && near > visualHandoffAnywhereNM &&
		!final.joining(ownship) {
		// A visual is handed over on its final or turning onto it, not
		// because it came within ten miles of the field on the way there.
		// Into Santa Ana SKW3911 was handed to Tower ten miles west of the
		// field, heading 061 for a join point north of it, and Tower
		// cleared it to land from nine (A68).
		return contract.Outcome{}, false, nil
	}
	return m.towerHandoff(ctx, rec, state, input)
}

// towerHandoff sends the arrival to Tower now, with what it was cleared for
// and any emergency it declared, so Tower knows both before the pilot calls.
func (m *Module) towerHandoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	tower, published := m.positionFor(ctx, input, contract.RoleTower)
	channel := tower.FrequencyHz
	if published == 0 {
		// No Tower at this field. The arrival stays with this position, which
		// is what an uncontrolled field means.
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventHandedOff, handedOff{To: contract.RoleTower, FrequencyHz: channel})
	rec.coordinate(coordinationHandoff, contract.RoleTower, tower.ID, handoff{
		Callsign: input.Flight.Callsign, Runway: state.Approach.Runway,
		AltitudeFt: state.ReportedAltitudeFt, Approach: state.Approach.Kind,
		Emergency: handedEmergency(state.Emergency), Problem: emergencyProblem(state.Emergency),
	})
	outcome, err := rec.instruct(input, contract.CategoryInstruction,
		contactWords(input.Flight.Callsign, line("position_tower"), channel, m.standard(ctx, input)),
		contract.ContactElements(string(contract.RoleTower), channel, input.Station.FrequencyHz))
	return outcome, true, err
}

// channelFor is the frequency this console will actually answer on for a role
// at this field.
//
// The first published position and not "the only one", which is the rule this
// replaced. A field publishing several used to get no frequency at all, on the
// argument that naming the wrong one is worse than naming none — and that is
// true where a facility really works several sectors and this console might
// pick the wrong one. It does not. Routing resolves an inbound call to the
// first position published for a role, so the console staffs exactly one
// frequency per role per field and every other one is silence.
//
// Toronto publishes two Tower positions and three Ground. A pilot told "contact
// Tower" with no number at a field like that picks one, and has a fifty-fifty
// chance of picking the one nothing is listening on — which is what happened,
// and what this is for. Sending a pilot to the frequency this console answers
// on is the only answer that is true about this console.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) (contract.FrequencyHz, int) {
	station, count := m.positionFor(ctx, input, role)
	return station.FrequencyHz, count
}

// positionFor is the position channelFor names, which a handoff carries so the
// next controller is told as the position the pilot was sent to.
func (m *Module) positionFor(ctx context.Context, input contract.Input, role contract.Role) (contract.StationView, int) {
	if m.stations == nil || input.Station.Facility == "" {
		return contract.StationView{}, 0
	}
	// The field's own answer first, where it publishes several positions for
	// this role and its names say which part of the aerodrome each one works.
	// A pilot sent to the sector that has them is the only answer that is both
	// a real frequency and the right one; everything below is what to say when
	// nothing published distinguishes them.
	if station, found := contract.WorkingPosition(ctx, m.sectors, input.Station.Facility, role, input.World.Ownship); found {
		return station, 1
	}
	positions := contract.PositionsFor(ctx, m.stations, input.Station.Facility, role)
	if len(positions) == 0 {
		return contract.StationView{}, 0
	}
	// The first, because routing answers the first.
	return positions[0], len(positions)
}

// establishedReport answers a pilot reporting on the approach they are cleared
// for: the tower again where they have been sent there, the handoff now where
// they are established, and a roger otherwise.
func (m *Module) establishedReport(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.HandedTo == string(contract.RoleTower) && state.HandedFrequencyHz != 0 {
		return m.towerAgain(ctx, rec, state, input)
	}
	if outcome, handed, err := m.handoff(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
}

// towerAgain says again the tower an aircraft has already been handed to.
func (m *Module) towerAgain(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	return rec.instruct(input, contract.CategoryInstruction,
		contactWords(input.Flight.Callsign, line("position_tower"), state.HandedFrequencyHz, m.standard(ctx, input)),
		contract.ContactElements(string(contract.RoleTower), state.HandedFrequencyHz, input.Station.FrequencyHz))
}

// readsBackFrequency reports a transmission that says the channel this
// position handed the aircraft to, written as the transcriber writes it:
// "118.3", "118.30" or "118 decimal 3".
func readsBackFrequency(input contract.Input, channel contract.FrequencyHz) bool {
	if channel == 0 || input.Transcript == nil {
		return false
	}
	var digits strings.Builder
	for _, r := range input.Transcript.Text {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	khz := strconv.FormatInt(int64(channel)/1000, 10)
	want := strings.TrimRight(khz, "0")
	if len(want) < 4 {
		want = khz[:4]
	}
	return strings.Contains(digits.String(), want)
}

// frequencyChange answers a pilot asking for the tower: the handoff where the
// approach is cleared and read back, the same handoff again where it has been
// given, and "remain this frequency" while this position is still working
// them onto final.
func (m *Module) frequencyChange(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.HandedTo == string(contract.RoleTower) && state.HandedFrequencyHz != 0 {
		return m.towerAgain(ctx, rec, state, input)
	}
	if state.Approach != nil && state.Approach.ReadBack {
		if outcome, handed, err := m.towerHandoff(ctx, rec, state, input); handed || err != nil {
			return outcome, err
		}
	}
	return rec.speak(input, contract.CategoryAdvisory, address(callsign, line("remain_this_frequency")))
}
