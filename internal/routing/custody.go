package routing

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Calling is the position a pilot keying up on this channel is calling.
//
// It is one question, and it is asked here for everything that needs it:
// routing a transcript, and naming the station whisper is told the pilot is
// talking to. The answer is custody before geography. A pilot is talking to
// whoever they were told to contact, or to whoever has been working them, on
// that frequency (FAA JO 7110.65 5-4-5); only a call nobody can account for is
// placed by where the aircraft is.
//
// The simulator's nearest airport used to be asked first, and the answer has
// been wrong every way it can be. Climbing out it is a satellite under the
// terminal area. Enroute it is a field underneath that lists the centre's
// channel. Inbound it is a small field short of the destination: into Incheon
// it was RK52, Gimpo publishes Incheon's Seoul Approach channel too and was
// nearer, and Gimpo's approach answered the check-in Incheon was handed.
//
// In order:
//  1. the position the last handoff named, on the assigned channel for an
//     airborne enroute call, or within reach for a call to a field;
//  2. a position on this channel that has worked the flight and is still
//     within reach;
//  3. a call nobody handed: AddresseeAloft, which places it by the field the
//     aircraft is on and then by the airspace it is in.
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
			// the role they were just sent to: Tower at a field that publishes
			// no Ground works ground control on its own channel, and a landed
			// pilot it told "remain this frequency" is now talking to Ground.
			return d.sharedBy(ctx, handoffs, flightID, station), true, nil
		}
	}
	station, found, err := d.AddresseeAloft(ctx, airportID, channel, ownship)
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
// A readback is for whoever said the instruction. At Queenstown, which
// publishes no Ground, Ground gave a taxi on the tower's 118.1 and offered the
// aircraft to Tower a second later because the stand is near the hold. The
// pilot's taxi readback reached Tower, which had said nothing and answered
// "say again". So a role still waiting for a readback on this channel takes
// the call before the role the aircraft was last handed to; a pilot read back
// what they heard, whoever has the strip since.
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
