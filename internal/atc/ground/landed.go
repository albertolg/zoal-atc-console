package ground

import (
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An aircraft that has just landed and one waiting to push can stand in the same place. The
// end of an exit of 08L at Miami is 25 metres from a charted stand, and arrivals stopped
// there were pushed back, taxied out and took off again. So where it stands does not decide
// it. Tower gives Ground an aircraft it was not lent for a crossing only after a landing.

const eventArrivalReceived = "ground.arrival_received"

// landing is an aircraft Tower gave to Ground after it landed at Facility.
type landing struct {
	Facility string `json:"facility"`
	Runway   string `json:"runway,omitempty"`
	// From is where it was then, and nil where that was not known.
	From *geo.Point `json:"from,omitempty"`
}

// landed is the landing Tower's hand-on is about, and false for the end of a crossing.
func landed(state State, input contract.Input, runway string) (landing, bool) {
	// The record may still be about the field it left: the first call here starts it again.
	here := state.Facility == "" || strings.EqualFold(state.Facility, input.Station.Facility)
	if here && (state.AwayAtTower != "" || state.Taxi != nil && !state.HandedToTower) {
		return landing{}, false
	}
	arrived := landing{Facility: input.Station.Facility, Runway: runway}
	if from := input.World.Ownship.Position(); from.Usable() {
		arrived.From = &from
	}
	return arrived, true
}

// yetToPark reports an aircraft that has landed here and not been to a stand since. Ground
// sent it to one and saw it stop there, or it stands on one further from where Tower gave it
// to Ground than any exit reaches, and has found its own way in.
func yetToPark(field *diagram, state State, input contract.Input) bool {
	arrived := state.Landed
	if arrived == nil || !strings.EqualFold(arrived.Facility, input.Station.Facility) {
		return false
	}
	if _, standing := field.standAt(input.World.Ownship); !standing || arrived.From == nil {
		return true
	}
	return arrived.From.SurfaceMeters(input.World.Ownship.Position()) <= exitMeters
}

// exitMeters is how far from where Tower gave it to Ground an aircraft can still be on the
// exit. Of 230 at Miami and O'Hare none had gone more than 66 metres at its first call.
const exitMeters = 150.0

// startFor is where a route to one of these places begins, for an aircraft nearest to origin.
//
// One that has landed and not parked came by a taxiway, and the stand it happens to be beside is
// no way on: whoever is parked there would hold it for as long as they stay. Its route begins at
// the nearest taxiway point, which may be behind it, unless it is sent to that very stand. With
// no such point in reach it begins at the stand.
func startFor(field *diagram, state State, input contract.Input, origin contract.SurfaceNode, to ...contract.SurfaceNode) contract.SurfaceNode {
	here := input.World.Ownship.Position()
	if origin.Kind != contract.SurfaceParking || !here.Usable() || !yetToPark(field, state, input) ||
		slices.ContainsFunc(to, func(node contract.SurfaceNode) bool { return node.ID == origin.ID }) {
		return origin
	}
	onTaxiway := func(node contract.SurfaceNode) bool { return node.Kind != contract.SurfaceParking }
	if taxiway, found := field.nearestReached(here, onTaxiway); found {
		return taxiway
	}
	return origin
}
