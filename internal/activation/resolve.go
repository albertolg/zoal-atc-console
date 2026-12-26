package activation

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

func (f *facts) resolve(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	// Custody first. A role that has worked this flight worked it from one
	// position, which keeps the aircraft until it hands it on (FAA JO 7110.65
	// 5-4-5). The questions below go by place, and the nearest airport is often
	// a satellite field or one merely being overflown.
	if station, found, err := f.custody(ctx, record, role); err != nil || found {
		return station, found, err
	}
	// Then the position this role works that the aircraft is listening to. A
	// controller may address a flight only on its staffed frequency, so a
	// station at the wrong facility could decide but never speak. The nearest
	// airport of an aircraft enroute may well publish this role on a channel
	// the aircraft is not on.
	if station, found, err := f.tunedTo(ctx, record, role); err != nil || found {
		return station, found, err
	}
	if enroute(role) {
		// A centre's or an oceanic position's airspace is what makes it this
		// aircraft's controller. It is asked before the airport, because an
		// airport can list a centre position on a channel other than the one
		// the aircraft is working.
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
// position is still published and still reaches the aircraft.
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
		// A centre's custody is decided by its airspace: this position keeps
		// the aircraft while it owns the sky the aircraft is in.
		station, found, err := f.station.Controller(ctx,
			record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg, record.Ownship.AltitudeFtMSL)
		if err != nil {
			return contract.StationView{}, false, err
		}
		if found && station.ID == stationID {
			return f.onItsChannel(ctx, record, station), true, nil
		}
		// It also keeps the aircraft under a smaller volume inside its own,
		// such as a terminal area delegated out of the centre's airspace. A
		// descending arrival is the centre's until the centre hands it on, so
		// it must still hear about it there.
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
		// Another sector, or another centre, may now work the sky here while
		// the pilot is still on this position's channel. This one keeps the
		// aircraft until it hands it on; otherwise it could not tell the pilot
		// where to go, and the one whose sky it is could not speak to them.
		return f.stillOnRadio(ctx, record, stationID)
	}
	published, err := f.station.At(ctx, contract.StationFacility(stationID))
	if err != nil {
		return contract.StationView{}, false, err
	}
	for _, station := range published {
		if station.ID != stationID || station.Role != role {
			continue
		}
		// Custody holds only while the aircraft is within the position's reach.
		// Once it has flown away, as on a later leg, the role belongs to the
		// field it is at now. Routing asks the same question of a call
		// (routing.Directory.Reaches).
		there, within, err := f.station.Reaches(ctx, station.ID, station.FrequencyHz, record.Ownship)
		if err != nil || !within {
			return contract.StationView{}, false, err
		}
		return there, true, nil
	}
	return contract.StationView{}, false, nil
}

// talkingToAnother reports that the pilot is on the channel of the position
// recorded as working this role's side of the flight, and not on stationID's.
// Where both work the channel, the radio does not tell them apart.
func (f *facts) talkingToAnother(ctx context.Context, flightID string, role contract.Role, stationID string) (bool, error) {
	worked, known, err := f.interest.Station(ctx, flightID, role)
	if err != nil || !known || worked == stationID {
		return false, err
	}
	record, found, err := f.flights.Get(ctx, flightID)
	if err != nil || !found {
		return false, err
	}
	if on, err := f.onRadio(ctx, record, role, worked); err != nil || !on {
		return false, err
	}
	on, err := f.onRadio(ctx, record, role, stationID)
	return !on, err
}

// onRadio reports whether the pilot is tuned to this position, where it still
// has the aircraft: a centre over its boundary too, a field's position within
// its reach.
func (f *facts) onRadio(ctx context.Context, record flight.Record, role contract.Role, stationID string) (bool, error) {
	if enroute(role) {
		_, on, err := f.stillOnRadio(ctx, record, stationID)
		return on, err
	}
	if record.ActiveFrequencyHz == 0 {
		return false, nil
	}
	_, on, err := f.station.Reaches(ctx, stationID, record.ActiveFrequencyHz, record.Ownship)
	return on, err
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

// stillOnRadio is the enroute position last working the flight, while the pilot
// is in the air and still tuned to its channel.
func (f *facts) stillOnRadio(ctx context.Context, record flight.Record, stationID string) (contract.StationView, bool, error) {
	if record.ActiveFrequencyHz == 0 || record.Ownship.OnGround {
		return contract.StationView{}, false, nil
	}
	return f.station.EnroutePosition(ctx, stationID, record.ActiveFrequencyHz)
}

// onItsChannel is a centre on the channel the aircraft is working it on.
//
// A centre publishes many channels and its airspace names one. A pilot on
// another of them is still talking to that centre, and a position given a
// channel the aircraft is not on can decide but never speak.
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
// tuned.
//
// There are only two candidate facilities: the field the aircraft is on, and
// the one this role has been working it from. It is not a search for whoever
// publishes the frequency, because channels are reused: 121.9 is Ground at
// thousands of fields.
//
// The facility the role has been working from is asked first. A satellite field
// may list the terminal's channel as its own departure position, but it is the
// terminal working it (AIM 3-2-4), and picking the satellite would move the
// role to a facility it never worked the aircraft from.
//
// An aircraft that has reported no frequency is not answered here.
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

// working is the last resort: the position at the facility this role has been
// working the aircraft from.
//
// The field and the sky both go by where the aircraft is. A departure some
// miles out may be over an airport that publishes no departure position and
// inside a centre's airspace, yet Departure is still the controller it is
// talking to. Without this, leaving the role's airspace would also stop the
// reports that prompt it to hand the aircraft on.
//
// A role that has committed an outcome for the flight therefore keeps hearing
// about it from that facility, for as long as the position reaches the
// aircraft.
func (f *facts) working(ctx context.Context, record flight.Record, role contract.Role) (contract.StationView, bool, error) {
	if f.interest == nil {
		return contract.StationView{}, false, nil
	}
	facility, known, err := f.interest.Facility(ctx, record.ID, role)
	if err != nil || !known || facility == "" || facility == record.AirportID {
		// Nothing recorded, or the same field that was already asked about and
		// did not answer.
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

// onField reports an aircraft on the ground at the airport the simulator names,
// where it is calling that field's positions. Airborne, the nearest airport is
// only what is underneath.
func onField(record flight.Record) bool {
	return record.AirportID != "" && record.Ownship.OnGround
}

// enroute reports a role whose controller is decided by the airspace the
// aircraft is in rather than by the airport it is nearest.
func enroute(role contract.Role) bool {
	return role == contract.RoleCenter || role == contract.RoleOceanic
}
