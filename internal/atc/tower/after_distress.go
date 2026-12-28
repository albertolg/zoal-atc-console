package tower

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure told "hold position" for an aircraft in distress (priority.go).
//
// It was cleared and had its clearance taken back, so it does not have to ask again. It
// is worked as a departure held short is, from when the aircraft in distress no longer
// wants the runway: it is on the ground, and the runway is looked at like any other, or
// it has left for somewhere else.

const (
	// distressNearNM is how near an aircraft in distress in the air is taken to want the
	// runway whichever way it points. Farther away it does while it comes this way,
	// within distressTowardDeg.
	distressNearNM    = 10.0
	distressTowardDeg = 60.0
	// distressUnseenFor is how long the runway is kept for one that is not in the
	// picture. It may have lost its transponder on the final.
	distressUnseenFor = 10 * time.Minute
)

// OwedDeparture is the takeoff clearance taken back from a departure for an aircraft in
// distress.
type OwedDeparture struct {
	// For is the flight in distress.
	For      string    `json:"for"`
	Runway   string    `json:"runway"`
	Pavement string    `json:"pavement"`
	At       time.Time `json:"at"`
}

func (g *GaveWay) owed() *OwedDeparture {
	if g == nil {
		return nil
	}
	return g.Owed
}

// owedAfterDistress is what a departure is owed, and nil where the coordination does not
// say who is in distress.
func owedAfterDistress(event contract.CoordinationEvent, taken Clearance, at time.Time) *OwedDeparture {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.Distress == "" {
		return nil
	}
	return &OwedDeparture{For: payload.Distress, Runway: taken.Runway, Pavement: taken.Pavement, At: at}
}

// stillWanted reports the aircraft in distress still to land here.
func (o *OwedDeparture) stillWanted(input contract.Input) bool {
	here := input.World.Ownship.Position()
	for i := range input.World.Tracks {
		track := &input.World.Tracks[i]
		if track.FlightID != o.For {
			continue
		}
		if track.OnGround {
			return false
		}
		there := track.Position()
		return here.DistanceNM(there) < distressNearNM || angleBetween(track.GroundTrackDeg, there.BearingTo(here)) <= distressTowardDeg
	}
	return input.Since().Sub(o.At) < distressUnseenFor
}

// workTheOwedDeparture clears it again when the runway is free. Its takeoff clearance was
// cancelled, so the next instruction onto the runway is a takeoff clearance and not a
// line up (lineUp).
func (m *Module) workTheOwedDeparture(ctx context.Context, state State, input contract.Input, owed OwedDeparture) (contract.Outcome, error) {
	if owed.stillWanted(input) {
		return (&recorder{}).Silent("tower_departure_held_for_aircraft_in_distress")
	}
	held := HeldShort{Runway: owed.Runway, Pavement: owed.Pavement, ReadBack: true,
		Cancelled: &CancelledDeparture{Kind: ClearanceTakeoff, Returned: true}}
	state.HeldShort = &held
	return m.workTheHeldDeparture(ctx, state, input, held)
}
