package ground

import (
	"context"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A route over a runway is reserved in pieces.
//
// The aircraft stops at the hold line whatever its route says after it, and may
// stand there for a long time. Held from the gate, the pavement past the runway
// kept off everybody who had to come the other way over it, for as long as there
// was another departure on the way (docs/ground.md, G106). So a route holds its
// pavement as far as the line, and the rest is taken before the aircraft is
// offered to Tower for the crossing.
//
// Whenever pavement is taken, for a new route or for the next piece of one, all
// that is left of the route has to be free, and not only the piece kept. An
// aircraft waiting at a line can then only be waiting for one that took its
// pavement later than it did, so no two of them, and no ring of them, can each be
// waiting for the other.

// pastCrossing marks pavement a route goes over after the runway it is held short
// of. Taxis share it whichever way they go. Only a push contends for it: an
// aircraft pushed out there could have no way to go but over the same crossing the
// other way, and would never give the pavement back.
const pastCrossing = "past a crossing "

// marked is these zones as pavement past a crossing, for a taxi that will go over
// them or a push that must not end on them.
func marked(zones []contract.SurfaceZone, movement string) []contract.SurfaceZone {
	marks := make([]contract.SurfaceZone, 0, len(zones))
	for _, zone := range zones {
		zone.Place, zone.Movement = pastCrossing+zone.Place, movement
		marks = append(marks, zone)
	}
	return marks
}

// placesOf is the pavement these zones are on, with the mark on each, which is
// how it is given back.
func placesOf(zones []contract.SurfaceZone) []string {
	places := make([]string, 0, 5*len(zones))
	for _, zone := range zones {
		places = append(places, zone.Place, pastCrossing+zone.Place, givenBack+zone.Place, wanted+zone.Place, givesWay+zone.Place)
	}
	return places
}

// piece is what a route holds while it is reserved as far as one place on it: the
// zones up to and through that place, and those after it. A place that is not on
// the path, or is where it starts, reserves the whole.
func piece(zones []contract.SurfaceZone, path []string, to string) (held, after []contract.SurfaceZone) {
	at := slices.Index(path, to)
	if to == "" || at <= 0 || 2*at >= len(zones) {
		return zones, nil
	}
	// Each segment is followed by the point at its far end (ZonesAlong).
	return zones[:2*at], zones[2*at:]
}

// reserveUpTo is the hold line a new route is reserved as far as, or "" for all of
// it: a route that crosses nothing, one that stops at the runway it is going to,
// and one from the line itself, where the crossing is asked for at once.
func reserveUpTo(field *diagram, places []string, path []contract.SurfaceEdge, arrival contract.SurfaceNode, going place, holds []HoldPoint) string {
	line, found := field.crossingLine(places[0], path, arrival)
	if len(holds) > 0 && field.overItsOwn(places, slices.Index(places, holds[0].Line), arrival) {
		// It goes over the runway it is going to.
		if holds[0].Line == places[0] {
			return ""
		}
		return holds[0].Line
	}
	if !found || line.ID == places[0] || going.Runway && len(holds) > 0 && sameRunway(going.Label, holds[0].Runway) {
		return ""
	}
	return line.ID
}

// lineAfter is the hold line of the next runway a route goes over after the one at
// this line, or "" where it goes over no other. It is where the aircraft stops
// next.
func lineAfter(field *diagram, instruction TaxiInstruction, line string) string {
	at := slices.Index(instruction.Path, line)
	if at < 0 {
		return ""
	}
	for _, node := range field.crossingLines(instruction.Path, field.nodes[instruction.DestinationNode]) {
		if slices.Index(instruction.Path, node.ID) <= at {
			continue
		}
		if instruction.DestinationRunway && samePavement(field, node.Runway, instruction.Destination) &&
			!field.overItsOwn(instruction.Path, slices.Index(instruction.Path, node.ID), field.nodes[instruction.DestinationNode]) {
			return ""
		}
		return node.ID
	}
	return ""
}

// takeOnward takes the next piece of a route whose aircraft is at the line it is
// reserved as far as. It answers where the route is reserved to now, nil where
// that has not changed, and whether the aircraft may be offered for the crossing.
//
// Refused, the aircraft waits at the line, where it was told to hold short.
func (m *Module) takeOnward(ctx context.Context, input contract.Input, field *diagram, instruction TaxiInstruction, runway string) (*string, bool) {
	next, clear, _ := m.askOnward(ctx, input, field, instruction, runway)
	return next, clear
}

// askOnward is takeOnward, and what refused it.
func (m *Module) askOnward(ctx context.Context, input contract.Input, field *diagram, instruction TaxiInstruction, runway string) (*string, bool, []contract.SurfaceZone) {
	if field == nil || instruction.ReservedTo == "" ||
		!samePavement(field, field.nodes[instruction.ReservedTo].Runway, runway) {
		return nil, true, nil
	}
	next := lineAfter(field, instruction, instruction.ReservedTo)
	reservation, _ := m.reserveRoute(ctx, input, m.wayOn(ctx, field, input, instruction.Path), next)
	if !reservation.Granted {
		return nil, false, reservation.Conflicts
	}
	return &next, true, nil
}

// wentOver is an aircraft past the line its route is reserved as far as, that
// Ground never offered for the crossing.
func wentOver(field *diagram, input contract.Input, instruction TaxiInstruction) bool {
	if instruction.ReservedTo == "" {
		return false
	}
	here, ok := progressAlong(field, input.World.Ownship, instruction.Path)
	return ok && here > slices.Index(instruction.Path, instruction.ReservedTo)
}
