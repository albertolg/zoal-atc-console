package navdata

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// buildSurface turns the taxi rows into the graph a ground controller works.
//
// The taxi network has no holding positions. It says which segments lie inside
// a runway's protected area, and the hold line is painted where that area
// begins, so a node joining a segment inside the zone to one outside it is
// where an aircraft stops. Ways onto a runway that this leaves without a line get
// one from addHoldLines.
func buildSurface(surface *contract.Surface, nodes []taxiNode, edges []taxiEdge, stands []Stand, painted []paintedLine, distanceM func(*contract.Runway) float64) {
	if len(nodes) == 0 {
		return
	}
	positions := make(map[int]taxiNode, len(nodes))
	for _, node := range nodes {
		positions[node.id] = node
	}

	// Which runways each node sits on the protected boundary of.
	inside := map[int]map[string]bool{}
	outside := map[int]bool{}
	touched := map[int]bool{}
	for _, edge := range edges {
		if _, ok := positions[edge.from]; !ok {
			continue
		}
		if _, ok := positions[edge.to]; !ok {
			continue
		}
		touched[edge.from], touched[edge.to] = true, true
		zones := edge.zones
		if edge.onRunway {
			// Runway pavement counts as being inside its own zone even where
			// the file left the zone rows off.
			zones = append(append([]string(nil), zones...), splitRunwayPair(edge.runway)...)
		}
		if len(zones) == 0 {
			outside[edge.from], outside[edge.to] = true, true
			continue
		}
		for _, end := range []int{edge.from, edge.to} {
			if inside[end] == nil {
				inside[end] = map[string]bool{}
			}
			for _, zone := range zones {
				if zone = strings.TrimSpace(zone); zone != "" {
					inside[end][zone] = true
				}
			}
		}
	}

	holds := map[int]string{}
	for id, zones := range inside {
		if !outside[id] {
			// Wholly inside the protected area: this is a point on the runway
			// or between hold lines, not a place to stop an aircraft.
			continue
		}
		if runway, ok := nearestZoneRunway(*surface, positions[id], zones); ok {
			holds[id] = runway
		}
	}

	index := map[int]string{}
	for _, node := range nodes {
		if !touched[node.id] {
			// A node no segment uses is a place a controller could not route to
			// or from.
			continue
		}
		id := fmt.Sprintf("n%d", node.id)
		index[node.id] = id
		entry := contract.SurfaceNode{
			ID: id, Kind: contract.SurfaceTaxiway, Name: node.name,
			LatitudeDeg: node.latitudeDeg, LongitudeDeg: node.longitudeDeg,
		}
		if runway, isHold := holds[node.id]; isHold {
			entry.Kind, entry.Runway, entry.Name = contract.SurfaceRunwayHold, runway, ""
		}
		surface.Nodes = append(surface.Nodes, entry)
	}

	// protected marks the segments a gate may not join halfway along: runway
	// pavement and the taxiway between a hold line and the runway.
	var protected []bool
	for _, edge := range edges {
		from, okFrom := index[edge.from]
		to, okTo := index[edge.to]
		if !okFrom || !okTo || from == to {
			continue
		}
		surface.Edges = append(surface.Edges, contract.SurfaceEdge{
			From: from, To: to, Taxiway: taxiwayName(edge),
			OneWay: edge.oneway, OnRunway: edge.onRunway,
		})
		protected = append(protected, edge.onRunway || len(edge.zones) > 0)
	}
	addHoldLines(surface, &protected, painted, zoneEnds(*surface, edges, positions), distanceM)
	attachStands(surface, stands, protected)
}

// zoneEnds is, by place, the runways whose protected area ends there: some
// segment at it is in the area and another is not. buildSurface makes a hold line
// only of a place some segment leaves for no runway's area at all, which leaves
// out one where two runways' areas meet.
func zoneEnds(surface contract.Surface, edges []taxiEdge, positions map[int]taxiNode) map[string][]string {
	type sides struct{ in, out bool }
	out := map[string][]string{}
	for i := range surface.Runways {
		runway := &surface.Runways[i]
		at := map[int]sides{}
		for _, edge := range edges {
			_, okFrom := positions[edge.from]
			_, okTo := positions[edge.to]
			if !okFrom || !okTo {
				continue
			}
			inside := slices.ContainsFunc(edge.zones, runway.Designates) ||
				edge.onRunway && slices.ContainsFunc(splitRunwayPair(edge.runway), runway.Designates)
			for _, end := range []int{edge.from, edge.to} {
				side := at[end]
				at[end] = sides{side.in || inside, side.out || !inside}
			}
		}
		for id, side := range at {
			if side.in && side.out {
				key := fmt.Sprintf("n%d", id)
				out[key] = append(out[key], runway.Name())
			}
		}
	}
	return out
}

// taxiwayName is what a pilot is told to follow along a segment.
//
// A segment on runway pavement is named for the runway, because "via runway two
// five" is a real instruction. An unnamed connector keeps its blank name, and
// phraseology leaves it out.
func taxiwayName(edge taxiEdge) string {
	if edge.onRunway {
		if edge.runway != "" {
			return edge.runway
		}
		return "runway"
	}
	return edge.taxiway
}

// splitRunwayPair turns "07/25" into both of its names.
func splitRunwayPair(name string) []string {
	parts := strings.Split(name, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// nearestZoneRunway names the hold.
//
// A holding position can bound more than one runway, and it is spoken with one
// name. The runway whose pavement is closest is the one an aircraft reaches
// first, and the end nearest the hold is the direction it would be entering.
func nearestZoneRunway(surface contract.Surface, node taxiNode, zones map[string]bool) (string, bool) {
	names := make([]string, 0, len(zones))
	for zone := range zones {
		names = append(names, zone)
	}
	// Sorted so a tie between two equidistant runways resolves the same way on
	// every console that builds this dataset.
	sort.Strings(names)

	best, bestMeters, found := "", math.MaxFloat64, false
	for _, name := range names {
		runway, ok := surface.FindRunway(name)
		if !ok {
			continue
		}
		for _, end := range runway.Ends {
			point := geo.At(node.latitudeDeg, node.longitudeDeg)
			meters := point.SurfaceMeters(end.Position())
			if meters < bestMeters {
				best, bestMeters, found = end.Ident, meters, true
			}
		}
	}
	if !found {
		// The zone named a runway this airport's rows never described, so there
		// is nothing to hold short of.
		return "", false
	}
	return best, true
}

// attachStands puts the gates on the map.
//
// Startup locations are not part of the taxi network, so each is joined to it
// where it comes nearest: the nearest point along a segment, which becomes a
// node of its own, or a node where one is about as near. Joining to the nearest
// node alone would route an aircraft past its gate and back wherever a long
// segment passes the gate and ends beyond it.
//
// The lead-in has no taxiway name because none is painted on it. No gate is
// joined halfway along runway pavement or inside a runway's protected area
// (protected, one per edge), because the point it joined would be a way onto
// the runway that skips the hold line.
func attachStands(surface *contract.Surface, stands []Stand, protected []bool) {
	if len(surface.Nodes) == 0 {
		return
	}
	for i, stand := range stands {
		if stand.Name == "" {
			continue
		}
		at := geo.At(stand.LatitudeDeg, stand.LongitudeDeg)
		nearest, meters, ok := nearestNode(surface.Nodes, stand.LatitudeDeg, stand.LongitudeDeg)
		join := nearest.ID
		if split, foot, footMeters, along := nearestAlong(*surface, protected, at); along &&
			footMeters <= standLeadInMeters && (!ok || footMeters < meters-standJoinSlackMeters) {
			join, meters, ok = splitEdge(surface, &protected, split, foot, fmt.Sprintf("j%d", i)), footMeters, true
		}
		if !ok || meters > standLeadInMeters {
			// A stand nowhere near the taxi network cannot be taxied to or
			// from, so it is left out.
			continue
		}
		id := fmt.Sprintf("s%d", i)
		surface.Nodes = append(surface.Nodes, contract.SurfaceNode{
			ID: id, Kind: contract.SurfaceParking, Name: stand.Name,
			LatitudeDeg: stand.LatitudeDeg, LongitudeDeg: stand.LongitudeDeg,
			Width: strings.ToUpper(strings.TrimSpace(stand.Width)), Classes: stand.Classes,
			Operation: stand.Operation,
		})
		surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: id, To: join})
		protected = append(protected, false)
	}
}

// standLeadInMeters is how far a gate may sit from the taxi network and still
// be considered joined to it.
const standLeadInMeters = 400

// standJoinSlackMeters is how much nearer than the nearest node a point along a
// segment has to be to be joined instead. Within it the two are the same place,
// and splitting the segment would only add a needless node.
const standJoinSlackMeters = 10

// standSplitEndMeters is how near either end of a segment its nearest point
// may be and still split it. Nearer than that, the end is the join.
const standSplitEndMeters = 5

// nearestAlong is the segment, not protected and not a lead-in, that comes
// nearest the point, the fraction of the way along it, and how far off it is.
// A nearest point at either end is left to nearestNode.
func nearestAlong(surface contract.Surface, protected []bool, at geo.Point) (int, float64, float64, bool) {
	nodes := make(map[string]contract.SurfaceNode, len(surface.Nodes))
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	best, bestFoot, bestMeters, found := 0, 0.0, math.MaxFloat64, false
	for i, edge := range surface.Edges {
		if i < len(protected) && protected[i] || edge.OnRunway {
			continue
		}
		from, okFrom := nodes[edge.From]
		to, okTo := nodes[edge.To]
		if !okFrom || !okTo || from.Kind == contract.SurfaceParking || to.Kind == contract.SurfaceParking {
			continue
		}
		ax, ay := at.OffsetMeters(from.Position())
		bx, by := at.OffsetMeters(to.Position())
		dx, dy := bx-ax, by-ay
		length := math.Hypot(dx, dy)
		if length <= 2*standSplitEndMeters {
			continue
		}
		// The point is the origin: the foot of the perpendicular from it.
		t := -(ax*dx + ay*dy) / (length * length)
		if t*length < standSplitEndMeters || (1-t)*length < standSplitEndMeters {
			continue
		}
		meters := math.Hypot(ax+t*dx, ay+t*dy)
		if meters < bestMeters {
			best, bestFoot, bestMeters, found = i, t, meters, true
		}
	}
	return best, bestFoot, bestMeters, found
}

// splitEdge puts a node the fraction foot of the way along edge index and
// joins the two halves through it, each keeping the segment's name and
// direction. The first half keeps the index. It returns the node's ID.
func splitEdge(surface *contract.Surface, protected *[]bool, index int, foot float64, id string) string {
	edge := surface.Edges[index]
	var from, to contract.SurfaceNode
	for _, node := range surface.Nodes {
		switch node.ID {
		case edge.From:
			from = node
		case edge.To:
			to = node
		}
	}
	surface.Nodes = append(surface.Nodes, contract.SurfaceNode{
		ID: id, Kind: contract.SurfaceTaxiway,
		LatitudeDeg:  from.LatitudeDeg + foot*(to.LatitudeDeg-from.LatitudeDeg),
		LongitudeDeg: from.LongitudeDeg + foot*(to.LongitudeDeg-from.LongitudeDeg),
	})
	second := edge
	second.From = id
	surface.Edges[index].To = id
	surface.Edges = append(surface.Edges, second)
	*protected = append(*protected, (*protected)[index])
	return id
}

// nearestNode is the taxi node nearest a point. Gates are not taxi nodes: one
// gate is never joined to the network through another.
func nearestNode(nodes []contract.SurfaceNode, latitude, longitude float64) (contract.SurfaceNode, float64, bool) {
	best, bestMeters, found := contract.SurfaceNode{}, math.MaxFloat64, false
	for _, node := range nodes {
		if node.Kind == contract.SurfaceParking {
			continue
		}
		point := geo.At(latitude, longitude)
		meters := point.SurfaceMeters(node.Position())
		if meters < bestMeters {
			best, bestMeters, found = node, meters, true
		}
	}
	return best, bestMeters, found
}

func surfaceCentre(surface contract.Surface) (float64, float64) {
	for _, runway := range surface.Runways {
		if len(runway.Ends) == 2 {
			return (runway.Ends[0].LatitudeDeg + runway.Ends[1].LatitudeDeg) / 2,
				(runway.Ends[0].LongitudeDeg + runway.Ends[1].LongitudeDeg) / 2
		}
	}
	for _, node := range surface.Nodes {
		return node.LatitudeDeg, node.LongitudeDeg
	}
	return 0, 0
}
