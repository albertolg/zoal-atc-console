package activation

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

func (f *facts) resolve(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	// Who has the aircraft, before where the aircraft is.
	//
	// A role that has worked this flight worked it from one position, and that
	// position keeps it until it hands it on: that is custody, and it is how
	// the job is done (FAA JO 7110.65 5-4-5). Every question below answers
	// with a place instead, and the place has been wrong over and over — the
	// nearest airport is a satellite on the climb out, a field underneath
	// enroute, and a small field short of the destination. Into Incheon it was
	// Wonju, and Seoul Approach's handoff and everything after it went to
	// Wonju's approach.
	if station, found, err := f.custody(ctx, record, role); err != nil || found {
		return station, found, err
	}
	// The position this role works that the aircraft is actually listening to.
	//
	// It is asked before anything else because the three questions below all
	// answer with a place, and a place can be wrong in a way that silences the
	// role completely: a controller may address a flight only where the radio
	// fact matches its staffed frequency, so a station at the wrong facility is
	// a role that decides correctly and then cannot speak.
	//
	// That is not hypothetical. An aircraft twenty-five miles east of Toronto
	// at twenty-six thousand feet has Oshawa as its nearest airport, and Oshawa
	// publishes a Departure position — on 133.400, which nobody was on. So
	// Toronto Departure's own aircraft was stationed at a field it was merely
	// overflying, `OnFrequency` was false on every activation, and the handoff
	// to the centre it was owed could not be spoken. It stayed on Departure's
	// frequency for the rest of the flight.
	if station, found, err := f.tunedTo(ctx, record, role); err != nil || found {
		return station, found, err
	}
	if enroute(role) {
		// A centre's or an oceanic position's airspace is what makes it this
		// aircraft's controller, and the nearest airport is somewhere the
		// aircraft happens to be passing over. Asked first, that airport wins
		// with whichever centre position it lists: near Sault Ste. Marie,
		// CYAM publishes "Toronto Center" on 132.650, an aircraft working
		// Toronto Center on 124.025 was stationed there, and every position
		// report for the next hour was "not addressable" — including the ones
		// that should have handed it to Minneapolis before the boundary.
		station, found, err := f.station.Controller(ctx,
			record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg, record.Ownship.AltitudeFtMSL)
		if err != nil {
			return contract.StationView{}, false, err
		}
		if found && station.Role == role {
			return f.onItsChannel(ctx, record, station), true, nil
		}
	}
	if onField(record) {
		station, found, err := f.station.Resolve(ctx, record.AirportID, role, record.ActiveFrequencyHz)
		if err != nil {
			return contract.StationView{}, false, err
		}
		if found {
			return station, true, nil
		}
	}
	station, found, err := f.station.Controller(ctx,
		record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg, record.Ownship.AltitudeFtMSL)
	if err != nil {
		return contract.StationView{}, false, err
	}
	if found && station.Role == role {
		return station, true, nil
	}
	return f.working(ctx, record, role)
}

// custody is the position this role last worked the flight from, where that
// position is still published: a role's own record of who it is, rather than
// a guess from the map.
func (f *facts) custody(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	if f.interest == nil {
		return contract.StationView{}, false, nil
	}
	if enroute(role) {
		if station, found, err := f.handedEnroute(ctx, record, role); err != nil || found {
			return station, found, err
		}
	}
	stationID, known, err := f.interest.Station(ctx, record.ID, role)
	if err != nil || !known {
		return contract.StationView{}, false, err
	}
	if enroute(role) {
		// A centre's custody is decided by its airspace: the sky the
		// aircraft is in names the sector, and the record says whether this
		// one is it.
		station, found, err := f.station.Controller(ctx,
			record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg, record.Ownship.AltitudeFtMSL)
		if err != nil {
			return contract.StationView{}, false, err
		}
		if found && station.ID == stationID {
			return f.onItsChannel(ctx, record, station), true, nil
		}
		// Still its own sky, under somebody else's smaller volume: a terminal
		// area is delegated out of the centre's, and an arrival descending
		// into it is the centre's until the centre hands it on. Into Chengdu,
		// Kunming Center heard nothing of AC21 after it went below Chengdu's
		// terminal ceiling, still short of the ring it hands arrivals to
		// Approach at, so it never did.
		positions, err := f.station.Covering(ctx,
			record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg, record.Ownship.AltitudeFtMSL)
		if err != nil {
			return contract.StationView{}, false, err
		}
		for _, position := range positions {
			if position.ID == stationID {
				return f.onItsChannel(ctx, record, position), true, nil
			}
		}
		// Another sector of the same centre now works the sky here, and the
		// pilot is still on this sector's channel: it keeps the aircraft until
		// it hands it on, as a sector does. Asked of the sky alone, the sector
		// the aircraft just left would never hear of it again, and could not
		// tell the pilot where to go.
		return f.sectorOnRadio(ctx, record, stationID, positions)
	}
	published, err := f.station.At(ctx, contract.StationFacility(stationID))
	if err != nil {
		return contract.StationView{}, false, err
	}
	for _, station := range published {
		if station.ID != stationID || station.Role != role {
			continue
		}
		// Custody is the position working the aircraft, while the aircraft is
		// where that position works. Into Sydney on 10 November, Ground's last
		// position was Queenstown's, four hours and a sea earlier, and Tower's
		// arrival handoff and every position report went there. Sydney Ground
		// never heard of the aircraft it was talking to. Routing asks the same
		// question of a call (`routing.Directory.Reaches`), and a role that
		// has left the field it worked from is the next field's.
		there, within, err := f.station.Reaches(ctx, station.ID, station.FrequencyHz, record.Ownship)
		if err != nil || !within {
			return contract.StationView{}, false, err
		}
		return there, true, nil
	}
	return contract.StationView{}, false, nil
}

// handedEnroute keeps radar updates with the position still on the radio. A
// refused offer can leave it working an aircraft past its facility boundary.
func (f *facts) handedEnroute(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	if record.ActiveFrequencyHz == 0 || record.Ownship.OnGround {
		return contract.StationView{}, false, nil
	}
	stationID, channel, err := f.interest.HandedContact(ctx, record.ID)
	if err != nil || stationID == "" || channel != record.ActiveFrequencyHz {
		return contract.StationView{}, false, err
	}
	station, found, err := f.station.EnroutePosition(ctx, stationID, channel)
	if err != nil {
		return contract.StationView{}, false, err
	}
	return station, found && station.Role == role, nil
}

// sectorOnRadio is a centre's sector the pilot is still tuned to, where that
// centre still covers the aircraft.
func (f *facts) sectorOnRadio(ctx context.Context, record flight.Record, stationID string, covering []contract.StationView) (contract.StationView, bool, error) {
	if record.ActiveFrequencyHz == 0 {
		return contract.StationView{}, false, nil
	}
	facility := contract.StationFacility(stationID)
	for _, position := range covering {
		if position.Role != contract.RoleCenter || position.Facility == "" ||
			!strings.EqualFold(position.Facility, facility) {
			continue
		}
		station, found, err := f.station.EnroutePosition(ctx, stationID, record.ActiveFrequencyHz)
		if err != nil || !found {
			return contract.StationView{}, false, err
		}
		return station, true, nil
	}
	return contract.StationView{}, false, nil
}

// onItsChannel is a centre on the channel the aircraft is working it on.
//
// A centre publishes many channels and its airspace names one. A pilot on
// another of the same centre's is still talking to it, and a position told it
// is on a channel the aircraft is not on can decide but never speak. Over
// Guangxi, AC21 worked Guangzhou on 118.975 while every radar input named
// Guangzhou on 118.95. All of them were refused as not addressable, and the
// handoff to Hanoi at the border never came.
func (f *facts) onItsChannel(ctx context.Context, record flight.Record, station contract.StationView) contract.StationView {
	tuned := record.ActiveFrequencyHz
	if tuned == 0 || tuned == station.FrequencyHz {
		return station
	}
	there, found, err := f.station.Reaches(ctx, station.ID, tuned, record.Ownship)
	if err != nil || !found || there.ID != station.ID {
		return station
	}
	return there
}

// tunedTo is the position working this role on the frequency the aircraft has
// tuned, whichever of two facilities publishes it.
//
// Two candidates and no more: the field the aircraft is at, and the facility
// this role has been working it from. Both are places this role could
// legitimately be, and the radio decides between them — the same rule
// `routing.Directory.Resolve` applies among one facility's positions, applied
// one level up. It is deliberately not a search: a frequency identifies a
// channel only within a facility, and 121.9 is Ground at a few thousand of
// them, so asking "who publishes this number" of the whole world would answer
// with somebody else's airport.
//
// Where both publish the channel the aircraft is on, the facility this role
// has been working it from is the answer. Out of Ottawa, Departure was working
// AC21 on 128.175 when, climbing through 6,800 feet, its nearest airport became
// Carp — an untowered satellite that lists Ottawa Terminal's 128.175 as a
// departure position of its own. Asked first, Carp won, Departure found itself
// at a facility it had never identified the aircraft from, and the handoff to
// Montreal Center at the top of the terminal area never came. A satellite
// listing the terminal's channel is the terminal working it (AIM 3-2-4), and a
// role keeps its aircraft only until it hands it on, so this cannot hold one
// at a field the aircraft has left behind for good.
//
// An aircraft that has reported no frequency is not answered here. There is
// nothing for the radio to decide between, and the questions below know more
// than a guess would.
func (f *facts) tunedTo(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	if record.ActiveFrequencyHz == 0 {
		return contract.StationView{}, false, nil
	}
	var candidates []string
	if f.interest != nil {
		facility, known, err := f.interest.Facility(ctx, record.ID, role)
		if err != nil {
			return contract.StationView{}, false, err
		}
		if known && facility != "" && facility != record.AirportID {
			candidates = append(candidates, facility)
		}
	}
	if onField(record) {
		candidates = append(candidates, record.AirportID)
	}
	for _, facility := range candidates {
		if facility == "" {
			continue
		}
		station, found, err := f.station.Resolve(ctx, facility, role, record.ActiveFrequencyHz)
		if err != nil {
			return contract.StationView{}, false, err
		}
		// Resolve falls back to the first published position when nothing
		// matches the radio, so "found" alone is not a match. Only a station
		// the aircraft is actually listening to answers this question.
		if found && station.FrequencyHz == record.ActiveFrequencyHz {
			return station, true, nil
		}
	}
	return contract.StationView{}, false, nil
}

// working is the position this role has actually been working the aircraft
// from, and it is the answer the places resolve asks about cannot give.
//
// The field and the sky both ask where the aeroplane is. A facility is its
// nearest airport, and the owner of the sky is whoever the boundary names — so
// a departure that has flown twenty miles down track has a nearest airport that publishes no
// departure position and is inside a centre's airspace, and both questions say
// this role is nobody. The role is not nobody: it is radar identified, it is on
// the frequency, and it is the only controller the pilot is talking to.
//
// That is not an edge case; it is the shape of the job. And it silenced the one
// thing the role was waiting to notice — a live departure was never handed to
// the centre because the condition that would have made it hand over, leaving
// this airspace, is the same condition that stopped it being told anything at
// all. The last world change reached it at 5,634 feet and the aircraft was
// still climbing on that frequency twenty minutes later.
//
// So a role that has committed an outcome for this flight keeps being told
// about it, from the facility it was working then, until it hands the aircraft
// on or the session ends. Which is what the interest record already means: a
// role with state about an aircraft is a role that needs to hear about it.
func (f *facts) working(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	if f.interest == nil {
		return contract.StationView{}, false, nil
	}
	facility, known, err := f.interest.Facility(ctx, record.ID, role)
	if err != nil || !known || facility == "" || facility == record.AirportID {
		// Nothing recorded, or the same field the first question already asked
		// about and did not answer.
		return contract.StationView{}, false, err
	}
	station, found, err := f.station.Resolve(ctx, facility, role, record.ActiveFrequencyHz)
	if err != nil || !found {
		return contract.StationView{}, false, err
	}
	// A facility the aircraft has left is not one it is being worked from,
	// for the same reason custody ends there.
	if !enroute(role) {
		there, within, err := f.station.Reaches(ctx, station.ID, station.FrequencyHz, record.Ownship)
		if err != nil || !within {
			return contract.StationView{}, false, err
		}
		return there, true, nil
	}
	return station, true, nil
}

// onField reports an aircraft on the ground at the airport the simulator
// names, which is the one place that airport is where it is talking: taxiing,
// it is on that field's surface and calling that field's positions. Airborne
// the nearest airport is only what is underneath.
func onField(record flight.Record) bool {
	return record.AirportID != "" && record.Ownship.OnGround
}

// enroute reports a role whose controller is decided by the airspace the
// aircraft is in rather than by the airport it is nearest.
func enroute(role contract.Role) bool {
	return role == contract.RoleCenter || role == contract.RoleOceanic
}
