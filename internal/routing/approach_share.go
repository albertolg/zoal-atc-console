package routing

import (
	"context"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// How a busy field shares its arrivals among its Approach positions
// (docs/development/routing-and-delivery.md, "Sharing arrivals by load").
//
// The arrival gate chooses the position and does not see how busy it is. At a
// simulated O'Hare one channel had 12 aircraft at once where the others had 4,
// and never said four in ten of its instructions. So the first handoff of an
// aircraft to Approach goes to the quietest open position when the gate's own
// is far busier. After that the record of what the pilot was told answers, and
// load is not read again for that aircraft.

const (
	// An arrival is sent elsewhere only where its gate's channel was held at
	// least reliefBusy of the last splitWindow, and reliefMargin more of it
	// than the quietest. Two positions working one corner have to coordinate,
	// so a small difference is left alone. Replayed over two O'Hare flights, 30
	// and 40 points moved nearly the same aircraft, and 20 put more close pairs
	// across two positions.
	reliefBusy   = 0.50
	reliefMargin = 0.30
)

// toldApproach is the Approach position among published that the flight's last
// handoff named: where the pilot is going, or is, however busy it has become
// and whether or not it is still open.
//
// Tower's handoff of a go-around names no position, only the channel.
func (d *Directory) toldApproach(ctx context.Context, flightID string, published []contract.StationView) (contract.StationView, bool) {
	if d.handoffs == nil || flightID == "" {
		return contract.StationView{}, false
	}
	role, handed, err := d.handoffs.HandedTo(ctx, flightID)
	if err != nil || !handed || role != contract.RoleApproach {
		return contract.StationView{}, false
	}
	stationID, channel, err := d.handoffs.HandedContact(ctx, flightID)
	if err != nil {
		return contract.StationView{}, false
	}
	for _, station := range published {
		if station.ID == stationID || (stationID == "" && station.FrequencyHz == channel) {
			return station, true
		}
	}
	return contract.StationView{}, false
}

// lastApproach is the open position that last worked the flight as Approach:
// who a go-around goes back to. The aircraft is over the field, so its bearing
// from it says which runway it was landing on, not which gate it came over.
func (d *Directory) lastApproach(ctx context.Context, flightID string, open []contract.StationView) (contract.StationView, bool) {
	if d.handoffs == nil || flightID == "" {
		return contract.StationView{}, false
	}
	worked, err := d.handoffs.WorkedStations(ctx, flightID)
	if err != nil {
		return contract.StationView{}, false
	}
	return oneOf(open, worked)
}

// oneOf is the position among open that worked names. The record keeps one
// position for each role, the last to decide anything about the flight, so
// among one role's positions there is at most one.
func oneOf(open []contract.StationView, worked []string) (contract.StationView, bool) {
	for _, station := range open {
		if slices.Contains(worked, station.ID) {
			return station, true
		}
	}
	return contract.StationView{}, false
}

// handedByLoad is the position an aircraft being handed to Approach goes to,
// where its gate says `gate`, or to Departure, where its clearance does.
//
// A position already working the flight keeps it. One that has been offered the
// aircraft counts, so an offer waiting for its answer is not made again to
// another position because the load moved. Otherwise it is the quietest open
// position when the gate's is far busier. A flight with no record, a record or
// a load that cannot be read, is the gate's.
func (d *Directory) handedByLoad(ctx context.Context, flightID string, airport navdata.Airport,
	open []contract.StationView, gate contract.StationView) contract.StationView {
	if d.handoffs == nil || d.load == nil || flightID == "" {
		return gate
	}
	worked, err := d.handoffs.WorkedStations(ctx, flightID)
	if err != nil || len(worked) == 0 {
		return gate
	}
	if working, ok := oneOf(open, worked); ok {
		return working
	}
	site, now := frequency.FieldSite(geo.At(airport.LatitudeDeg, airport.LongitudeDeg)), d.clock()
	held, err := d.load.Busy(ctx, gate.FrequencyHz, site, splitWindow, now)
	if err != nil || held < reliefBusy {
		return gate
	}
	best, least := gate, held
	for _, station := range open {
		if station.ID == gate.ID {
			continue
		}
		busy, err := d.load.Busy(ctx, station.FrequencyHz, site, splitWindow, now)
		if err != nil {
			return gate
		}
		if busy < least {
			best, least = station, busy
		}
	}
	if held-least < reliefMargin {
		return gate
	}
	return best
}
