package tower

import (
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft that only goes past a runway's hold line.
//
// A line can be drawn across a taxiway beside a runway, or under its approach. The
// aircraft stops there and needs Tower, but it never goes over the runway, so it is
// told to proceed past the line and not to cross. The runway is held for it meanwhile
// like for any crossing, so nobody lands over it or departs toward it. In everything
// else it is a crossing. A simulated pilot is given the same element to act on: go on
// past the line for this runway.

// pastTheLineMeters is how far beyond the last line an aircraft is all of it past.
const pastTheLineMeters = 60.0

// coordinatedPassing is the last line for the runway on a route that only goes past
// it, or nil for a crossing.
func coordinatedPassing(event contract.CoordinationEvent) *place {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.Passing == nil {
		return nil
	}
	if line := payload.Passing.point(); !line.Usable() {
		return nil
	}
	return payload.Passing
}

// passedTheLine reports such an aircraft beyond the last line on its way: farther from
// where it was cleared than that line is.
func passedTheLine(crossing Crossing, ownship contract.AircraftState) bool {
	at := ownship.Position()
	if crossing.Passing == nil || crossing.IssuedAt == nil || !at.Usable() {
		return false
	}
	from := crossing.IssuedAt.point()
	return at.SurfaceMeters(from) >= from.SurfaceMeters(crossing.Passing.point())+pastTheLineMeters
}
