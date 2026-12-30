package routing

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A call nobody handed, on an approach channel two fields publish.
//
// A satellite field lists its terminal controller's channel as its own, so the
// nearest field publishing a channel is not always the one being called.
// ANZ115, filed to Queenstown, called Queenstown Approach from the northwest
// and was worked for Wanaka, which is nearer from there and lists the same
// channel (#1452). The filed plan says which field the flight is going to, and
// that field's approach or departure is who it is calling.
//
// The plan is a fact about the flight, like the handoff before it in Calling.
// Nothing here reads the phase of flight or what was said.

// atDestination is the approach or departure position of the field this flight
// filed to, where that field publishes the channel and the aircraft is in the
// air within its terminal reach. From centreSkyFt up, a centre working the
// channel in that sky comes first, as it does for any cold call.
func (d *Directory) atDestination(ctx context.Context, flightID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	position := ownship.Position()
	if d.filed == nil || d.nearby == nil || channel == 0 || ownship.OnGround || !position.Usable() ||
		strings.TrimSpace(flightID) == "" {
		return contract.StationView{}, false, nil
	}
	// A plan that cannot be read costs this answer, not the call: it is still
	// placed by where the aircraft is.
	plan, filed, err := d.filed.Get(ctx, flightID)
	destination := strings.ToUpper(strings.TrimSpace(plan.Destination))
	if err != nil || !filed || destination == "" {
		return contract.StationView{}, false, nil
	}
	station, found, err := d.Addressee(ctx, destination, channel)
	if err != nil || !found || !terminal(station.Role) {
		return contract.StationView{}, false, err
	}
	if within, err := d.within(ctx, destination, ownship, terminalReachNM); err != nil || !within {
		return contract.StationView{}, false, err
	}
	if ownship.AltitudeFtMSL >= centreSkyFt && d.enroute != nil {
		if _, centre, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, true); err != nil || centre {
			return contract.StationView{}, false, err
		}
	}
	return station, true, nil
}
