package ground

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Guidance is the taxi route Ground has cleared the aircraft along, for the
// cockpit to light (#1041).
//
// Only a route the pilot has read back is lit, because the lights repeat the
// instruction and an instruction not yet read back may still be corrected:
// lighting it first would have the aircraft following a route Ground has not
// confirmed it heard. Only the stretch to the hold short is lit, ending on its
// stop bar, because that is as far as the aircraft is cleared; the rest comes
// with the next instruction, and so do the next lights.
//
// The lights go out where Ground stops working the route: lent to Tower to
// cross a runway (Tower clears that, in words), handed to Tower at the
// departure end, held in position behind traffic until told to continue, at
// the end of the taxi, and when the session ends.
func (m *Module) Guidance(ctx context.Context, turn contract.Turn) (contract.Guidance, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Guidance{}, err
	}
	instruction := state.Taxi
	if instruction == nil || !instruction.ReadBack || instruction.Unspoken ||
		state.HandedToTower || state.AwayAtTower != "" || state.SpacingHeld != "" {
		return contract.Guidance{}, nil
	}
	if state.Facility != "" && turn.Input.Station.Facility != "" &&
		!strings.EqualFold(state.Facility, turn.Input.Station.Facility) {
		return contract.Guidance{}, nil
	}
	field, issue := m.field(ctx, turn.Input)
	if field == nil || issue != "" {
		return contract.Guidance{}, nil
	}
	return guidanceFor(field, *instruction), nil
}

// guidanceFor is an instruction's route as lights, cut at its hold short.
func guidanceFor(field *diagram, instruction TaxiInstruction) contract.Guidance {
	guidance := contract.Guidance{
		ID: instruction.ID, Airport: field.surface.AirportID, Scenery: field.surface.Scenery,
		Taxiways: append([]string(nil), instruction.Route...), Destination: instruction.Destination,
		DestinationRunway: instruction.DestinationRunway,
	}
	if instruction.DestinationRunway && strings.Contains(guidance.Destination, "/") && instruction.Flow != "" {
		guidance.Destination = instruction.Flow
	}
	// The hold short is the near side of the runway: a diagram may carry a
	// hold on each side of the pavement, and the first along the route is
	// where the aircraft stops. A runway already crossed earlier on the route
	// is passed over, because the hold short now in force is the next one.
	stop := -1
	if instruction.HoldShort != "" {
		for i, id := range instruction.Path {
			node, found := field.nodes[id]
			if found && node.Kind == contract.SurfaceRunwayHold && samePavement(field, node.Runway, instruction.HoldShort) {
				stop = i
				break
			}
		}
	}
	for i, id := range instruction.Path {
		node, found := field.nodes[id]
		if !found {
			// A route through a place the diagram no longer has cannot be
			// lit honestly: the lights would join its neighbours straight.
			return contract.Guidance{}
		}
		point := contract.GuidancePoint{Point: geo.At(node.LatitudeDeg, node.LongitudeDeg), Node: id}
		if i == stop {
			point.HoldShort = field.flowEnd(node.Runway, instruction.Flow)
		}
		if stop < 0 && i == len(instruction.Path)-1 && id == instruction.DestinationNode &&
			instruction.DestinationRunway && node.Kind == contract.SurfaceRunwayHold {
			// Sent to the runway, the route ends at its hold, and the
			// aircraft waits there for Tower: that is a stop bar too.
			point.HoldShort = guidance.Destination
		}
		guidance.Points = append(guidance.Points, point)
		if i == stop {
			break
		}
	}
	if len(guidance.Points) < 2 {
		return contract.Guidance{}
	}
	return guidance
}
