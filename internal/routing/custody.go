package routing

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Calling is the position a pilot keying up on this channel is calling.
//
// Everything that needs to know who is being called asks here: routing a
// transcript, and naming the station the transcription prompt is given. Custody
// comes before geography. A pilot is talking to whoever they were told to
// contact, or to whoever has been working them, on that frequency (FAA JO
// 7110.65 5-4-5); only a call nobody can account for is placed by where the
// aircraft is.
//
// The simulator's nearest airport is not a safe first answer: it may be a
// satellite under the terminal area, a field that lists the centre's channel,
// or a neighbour that publishes the same approach channel as the destination.
//
// In order:
//  1. the position the last handoff named, on the assigned channel for an
//     airborne enroute call, or within reach for a call to a field;
//  2. a position on this channel that has worked the flight and is still
//     within reach;
//  3. a call nobody handed, on a terminal channel of the field the flight
//     filed to, within that field's reach (destination.go);
//  4. any other call nobody handed: AddresseeAloft, which places it by the
//     field the aircraft is on and then by the airspace it is in.
//
// Then, where two roles share the channel, the one waiting for this pilot's
// readback, and failing that the one the pilot was sent to.
func (d *Directory) Calling(ctx context.Context, handoffs Handoffs, flightID, airportID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	if handoffs != nil {
		station, found, err := d.custody(ctx, handoffs, flightID, channel, ownship)
		if err != nil {
			return station, found, err
		}
		if found {
			// The position they have been working may share this channel with
			// the role they were just sent to. Where Tower also works ground
			// control, a landed pilot told to remain on the frequency is now
			// talking to Ground.
			return d.sharedBy(ctx, handoffs, flightID, station), true, nil
		}
	}
	station, found, err := d.atDestination(ctx, flightID, channel, ownship)
	if err != nil {
		return station, found, err
	}
	if !found {
		station, found, err = d.AddresseeAloft(ctx, airportID, channel, ownship)
	}
	if err != nil || !found {
		return station, found, err
	}
	if handoffs == nil {
		return station, true, nil
	}
	return d.sharedBy(ctx, handoffs, flightID, station), true, nil
}

// AwaitingReplies is the role whose instruction this flight has yet to read
// back, and the channel it was said on. Optional: a record without it routes a
// shared channel by the last handoff alone.
type AwaitingReplies interface {
	AwaitingReply(ctx context.Context, flightID string) (contract.Role, contract.FrequencyHz, bool, error)
}

// sharedBy is the role on a channel two roles share that this call is for.
//
// A readback is for whoever said the instruction. On a combined channel the
// aircraft may already have been handed to the other role when the pilot reads
// back, so a role still waiting for a readback on this channel takes the call
// before the role of the last handoff.
func (d *Directory) sharedBy(ctx context.Context, handoffs Handoffs, flightID string, station contract.StationView) contract.StationView {
	if replies, ok := handoffs.(AwaitingReplies); ok {
		if role, on, awaiting, err := replies.AwaitingReply(ctx, flightID); err == nil && awaiting && on == station.FrequencyHz {
			return d.SentTo(ctx, station, role)
		}
	}
	if role, handed, err := handoffs.HandedTo(ctx, flightID); err == nil && handed {
		return d.SentTo(ctx, station, role)
	}
	return station
}

// custody is the handed or worked position the pilot is calling, if any.
func (d *Directory) custody(ctx context.Context, handoffs Handoffs, flightID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	var named []string
	// A record that cannot be read costs the custody answer, not the call:
	// the call is still placed by where the aircraft is.
	if stationID, assigned, err := handoffs.HandedContact(ctx, flightID); err == nil && stationID != "" &&
		(assigned == 0 || channel == 0 || assigned == channel) {
		if assigned != 0 && !ownship.OnGround {
			// Crossing a boundary after a refused offer leaves the pilot
			// talking to the last controller they were sent to.
			if station, found, err := d.EnroutePosition(ctx, stationID, channel); err != nil || found {
				return station, found, err
			}
		}
		named = append(named, stationID)
	}
	if worked, err := handoffs.WorkedStations(ctx, flightID); err == nil {
		named = append(named, worked...)
	}
	for _, stationID := range named {
		station, found, err := d.Reaches(ctx, stationID, channel, ownship)
		if err != nil || found {
			return station, found, err
		}
	}
	return contract.StationView{}, false, nil
}

// Reaches is a named position, where it works this channel and the aircraft is
// within its reach: a centre's or oceanic position in the sky the aircraft is
// in or about to be, an airport's within its terminal area or its zone.
func (d *Directory) Reaches(ctx context.Context, stationID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	if station, found, err := d.Handed(ctx, stationID, channel, ownship); err != nil || found {
		return station, found, err
	}
	return d.HandedAtField(ctx, stationID, channel, ownship)
}
