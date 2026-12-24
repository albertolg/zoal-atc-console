package activation

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// facts is what every activation needs before it can become an input: which
// flight, which station, and what that controller can see.
type facts struct {
	flights  Flights
	station  Stations
	world    surveillance.PictureSource
	interest Interest
}

// assemble builds the shared half of a controller input.
//
// The station is resolved rather than remembered, because the same role is
// worked from different positions as an aircraft moves: the field's own
// published position where there is one, and whoever owns the sky otherwise. A
// role staffed nowhere near the aircraft gets no input at all, which is how an
// aircraft that has flown out of a position's reach stops being its problem.
func (f *facts) assemble(ctx context.Context, flightID string, role contract.Role) (contract.Input, bool, error) {
	record, found, err := f.flights.Get(ctx, flightID)
	if err != nil || !found {
		return contract.Input{}, false, err
	}
	station, found, err := f.resolve(ctx, record, role)
	if err != nil || !found {
		return contract.Input{}, false, err
	}
	return f.inputAt(ctx, record, station), true, nil
}

// assembleNamed builds the input for a handoff at the position it named, where
// that position is one an airport publishes.
//
// A handoff says who the pilot was told to contact, and that is a better answer
// than any the aircraft's position can give. Into Ottawa, Approach handed AC21
// to Tower on the RNAV 25 eight miles out, where the nearest airport was CPK7 —
// which publishes no Tower — and the sky over the aircraft answered a tower
// position at Raleigh. So Ottawa Tower was never told about the arrival it had
// been handed, and treated the aircraft's first call as a stranger's (T25).
//
// The named position is looked for at its own field, then at the field the
// handing controller was working, then at the aircraft's own; a centre's
// position is not published by an airport and is placed by its airspace as
// before. Its own field first: Incheon Control handed AC21 to RKSI_APP_2, Seoul
// Approach for Incheon, while the nearest airport was Wonju, and the handoff
// reached Wonju's approach position instead (A32).
//
// Enroute positions are found by their published ID and channel. An offer can
// reach the receiving facility before the aircraft enters its airspace. One
// not found by its ID is looked for along the aircraft's track.
func (f *facts) assembleNamed(ctx context.Context, flightID string, role contract.Role, stationID, from string, channel contract.FrequencyHz) (contract.Input, bool, error) {
	record, found, err := f.flights.Get(ctx, flightID)
	if err != nil || !found || stationID == "" {
		return contract.Input{}, false, err
	}
	if enroute(role) {
		station, found, err := f.station.EnroutePosition(ctx, stationID, channel)
		if err != nil {
			return contract.Input{}, false, err
		}
		if found && station.Role == role {
			return f.inputAt(ctx, record, station), true, nil
		}
		if channel == 0 {
			return contract.Input{}, false, nil
		}
		station, found, err = f.station.Reaches(ctx, stationID, channel, record.Ownship)
		if err != nil || !found || station.ID != stationID || station.Role != role {
			return contract.Input{}, false, err
		}
		return f.inputAt(ctx, record, station), true, nil
	}
	facilities := []string{contract.StationFacility(stationID), from}
	if onField(record) {
		facilities = append(facilities, record.AirportID)
	}
	for _, facility := range facilities {
		if facility == "" {
			continue
		}
		published, err := f.station.At(ctx, facility)
		if err != nil {
			return contract.Input{}, false, err
		}
		for _, station := range published {
			if station.ID == stationID && station.Role == role {
				return f.inputAt(ctx, record, station), true, nil
			}
		}
	}
	return contract.Input{}, false, nil
}

// position is the input for one named position in the handoff protocol: the
// position an offer is for, or the one its answer goes back to.
//
// In order: where a handoff to it would find it — published at its field, or a
// centre on the channel offered; then the position this role is working the
// aircraft from, when that is the one named, which is where an answer to the
// position holding the aircraft is found, on the channel the aircraft is on;
// and failing both, that position by its ID, which keeps its own record even
// where it cannot be placed.
func (f *facts) position(ctx context.Context, flightID string, role contract.Role, stationID, from string, channel contract.FrequencyHz) (contract.Input, bool, error) {
	if named, found, err := f.assembleNamed(ctx, flightID, role, stationID, from, channel); err != nil || found {
		return named, found, err
	}
	resolved, found, err := f.assemble(ctx, flightID, role)
	if err != nil {
		return contract.Input{}, false, err
	}
	if found && resolved.Station.ID == stationID {
		return resolved, true, nil
	}
	return f.at(ctx, flightID, role, stationID, contract.StationFacility(stationID))
}

// at is the input for a position named by its ID, wherever it can be found:
// published at its own field, or for a centre the sky over the aircraft. A
// position that cannot be found is still that position, on no channel, so it
// can keep its own record and says nothing to an aircraft it cannot reach.
func (f *facts) at(ctx context.Context, flightID string, role contract.Role, stationID, facility string) (contract.Input, bool, error) {
	record, found, err := f.flights.Get(ctx, flightID)
	if err != nil || !found {
		return contract.Input{}, false, err
	}
	if enroute(role) {
		station, found, err := f.station.Controller(ctx,
			record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg, record.Ownship.AltitudeFtMSL)
		if err != nil {
			return contract.Input{}, false, err
		}
		if found && station.ID == stationID {
			return f.inputAt(ctx, record, station), true, nil
		}
	} else {
		published, err := f.station.At(ctx, contract.StationFacility(stationID))
		if err != nil {
			return contract.Input{}, false, err
		}
		for _, station := range published {
			if station.ID != stationID || station.Role != role {
				continue
			}
			// Found, but only on its channel while the aircraft is within
			// its reach, as custody is. Into LaGuardia on 1 December a
			// reminder Toronto City's Ground/Delivery had set fired 300 miles
			// from it, on the 121.7 both fields publish, and its menu asked
			// JZA536 to call Billy Bishop for an IFR clearance (#1295).
			there, within, err := f.station.Reaches(ctx, station.ID, station.FrequencyHz, record.Ownship)
			if err != nil {
				return contract.Input{}, false, err
			}
			if !within {
				break
			}
			return f.inputAt(ctx, record, there), true, nil
		}
	}
	return f.inputAt(ctx, record, contract.StationView{ID: stationID, Facility: facility, Role: role}), true, nil
}

func (f *facts) inputAt(ctx context.Context, record flight.Record, station contract.StationView) contract.Input {
	return contract.Input{
		Flight: contract.FlightView{
			ID:                record.ID,
			Callsign:          record.Callsign,
			ActiveFrequencyHz: record.ActiveFrequencyHz,
			// The count is carried on a timer as much as on a transcript, and
			// this is the one that matters: a deadline firing needs to know
			// whether the pilot is already answering it.
			TurnsCaptured: record.TurnsCaptured,
			Language:      record.Language,
			Datalink:      record.Can(wire.CapabilityDatalink),
		},
		Station: station,
		World:   f.picture(ctx, record),
	}
}

// picture is the same view routing gives a transcript, because it is literally
// the same assembly: a role told about traffic when a pilot speaks and told
// nothing when that aircraft moves would believe two different skies.
func (f *facts) picture(ctx context.Context, record flight.Record) contract.WorldView {
	view, _ := surveillance.Around(ctx, f.world, surveillance.Subject{
		FlightID:   record.ID,
		ObservedAt: record.ObservedAt, Ownship: record.Ownship,
	})
	return view
}
