package activation

import (
	"context"
	"time"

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
	now      func() time.Time
}

// assemble builds the shared half of a controller input.
//
// The station is resolved each time rather than remembered, because an aircraft
// moves between positions (see resolve). A role staffed nowhere near the
// aircraft gets no input, which is how an aircraft that has flown out of its
// reach stops being its problem.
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

// assembleNamed builds the input for a handoff at the position it named.
//
// A handoff says who the pilot was told to contact, which is more reliable than
// the aircraft's position: the nearest airport or the sky overhead can belong
// to a different facility with a position of the same role.
//
// An airport's position is looked for at its own field, then at the field the
// handing controller was working, then at the aircraft's own when it is on the
// ground there.
//
// Enroute positions are found by their published ID and channel, because an
// offer can reach the receiving facility before the aircraft enters its
// airspace. One not found by its ID is looked for along the aircraft's track.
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
// position an offer is for, or the one its answer goes back to. It tries, in
// order:
//
//  1. where a handoff to it would find it: published at its field, or a centre
//     on the channel offered;
//  2. the position this role is working the aircraft from, when that is the one
//     named, on the channel the aircraft is on;
//  3. the position by its ID alone, which keeps its own record even where it
//     cannot be placed.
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
			// Found, but it is on its channel only while the aircraft is within
			// its reach, as custody is. Fields far apart publish the same
			// frequency, so a matching channel alone would let it speak to an
			// aircraft that has left.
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
	return inputOf(record, station, f.picture(ctx, record))
}

func inputOf(record flight.Record, station contract.StationView, world contract.WorldView) contract.Input {
	return contract.Input{
		Flight: contract.FlightView{
			ID:                record.ID,
			Callsign:          record.Callsign,
			ActiveFrequencyHz: record.ActiveFrequencyHz,
			// A deadline that fires needs the count to know whether the pilot
			// is already answering it.
			TurnsCaptured: record.TurnsCaptured,
			Language:      record.Language,
			Datalink:      record.Can(wire.CapabilityDatalink),
		},
		Station: station,
		World:   world,
	}
}

// picture is the view routing gives a transcript, built by the same assembly,
// so a role sees the same traffic whether a pilot spoke or an aircraft moved.
func (f *facts) picture(ctx context.Context, record flight.Record) contract.WorldView {
	view, _ := surveillance.Around(ctx, f.world, surveillance.Subject{
		FlightID:   record.ID,
		ObservedAt: record.ObservedAt, Ownship: record.Ownship, Now: f.now(),
	})
	return view
}
