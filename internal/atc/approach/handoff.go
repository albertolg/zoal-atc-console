package approach

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// contactAhead is how far up the line "contact Tower" goes: past the headings,
// levels and answers of the last minute and a half. It is decided ten miles out,
// three and a half minutes from the runway, and nobody else can clear the aircraft
// to land. It is less than turnOnAhead, so a turn onto final already waiting is
// said first, as is any instruction for separation (contract.Separating).
const contactAhead = 90 * time.Second

// contactPlace is when "contact Tower" takes its place in line. It is behind
// whatever this aircraft was told and has not heard: once on Tower's frequency it
// would never hear it.
func contactPlace(state State, input contract.Input) time.Time {
	place := input.Since().Add(-contactAhead)
	behind := func(told radarDecision) {
		if told.Instructs && !told.Since.Before(place) {
			place = told.Since.Add(time.Millisecond)
		}
	}
	for _, told := range state.Unheard {
		behind(told)
	}
	if state.Answered != nil {
		behind(*state.Answered)
	}
	return place
}

// handoff sends the arrival to Tower once its approach clearance is read back
// and it is on its approach within towerHandoffNM. Before that it is still
// being worked by this position and has nothing to say to Tower.
func (m *Module) handoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedTo != "" || state.Approach == nil || !state.Approach.ReadBack {
		// Not before the clearance is read back, or the pilot is sent away
		// before answering it.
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
		// Measured along the approach, because a curved one can be near the
		// field with many miles still to fly.
		if !on || miles > towerHandoffNM {
			return contract.Outcome{}, false, nil
		}
	} else if final, drawn := m.clearedFinal(ctx, state, input); drawn {
		// An instrument approach is handed over once the aircraft is on it.
		if !final.established(ownship) {
			return contract.Outcome{}, false, nil
		}
	} else if near := fieldPosition.DistanceNM(ownship.Position()); near > towerHandoffNM {
		return contract.Outcome{}, false, nil
	} else if final, drawn := m.visualFinal(ctx, state, input); drawn && near > visualHandoffAnywhereNM &&
		!final.joining(ownship) {
		// A visual is handed over on its final or turning onto it. Being within
		// ten miles of the field on the way there is not enough.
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
		// No Tower at this field, so the arrival stays with this position.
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
	if err != nil {
		return contract.Outcome{}, true, err
	}
	outcome.Transmission.OwedSince = contactPlace(state, input)
	return outcome, true, nil
}

// channelFor is the frequency this console answers on for a role at this field,
// and how many positions the field publishes for it.
//
// Where a field publishes several and nothing says which one works the
// aircraft, it is the first. Routing resolves an inbound call to the first
// position published for a role, so that is the one this console staffs. The
// pilot must be given that number: told only "contact Tower", they may pick a
// frequency nobody is listening on.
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
	if station, found := contract.WorkingPosition(ctx, m.sectors, contract.SectorQuery{Flight: input.Flight.ID, Facility: input.Station.Facility, Role: role, At: input.World.Ownship}); found {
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
