package navdata

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Where an aircraft stops that has left a runway and has no taxi route yet. "Once all
// parts of the aircraft have crossed the runway holding position markings, the pilot must
// hold unless further instructions have been issued by ATC" (FAA AIM 4-3-21). It may
// protrude into another taxiway where it has to, to be clear of the runway, and at many
// fields it does not have to.
const (
	// tailPastHoldM is how far past the holding position the tail comes to rest.
	tailPastHoldM = 5.0
	// taxiwayClearM is what an aircraft on another taxiway needs beside that taxiway's
	// centreline: the least between a taxiway centreline and an object
	// for code C, the size of most airliners (ICAO Annex 14 Vol I, Table 3-1, column 11).
	taxiwayClearM = 26.0
)

// stopsClear is the way on from a holding position, off, cut short where an aircraft of
// this size would end in the way on another taxiway and has room to stop before it, with
// its tail past the holding position. Clear of the runway comes first: without the room,
// or without a published length, off stays as it is.
func stopsClear(surface contract.Surface, hold contract.SurfaceNode, off []motion.Point, size motion.Size) []motion.Point {
	if len(off) == 0 || size.LengthM <= 0 || size.WingspanM <= 0 {
		return off
	}
	way := append([]motion.Point{motion.At(hold.LatitudeDeg, hold.LongitudeDeg)}, off...)
	others := otherTaxiways(surface, hold, way[1])
	last := len(way) - 1
	if clearOfTaxiways(way[last], motion.BearingDeg(way[last-1], way[last]), size, others) {
		return off
	}
	left := (size.LengthM/2 + tailPastHoldM) / motion.MetresPerNM
	for i := 1; i < len(way); i++ {
		length := motion.DistanceNM(way[i-1], way[i])
		if left > length {
			left -= length
			continue
		}
		headingDeg := motion.BearingDeg(way[i-1], way[i])
		stop := motion.Destination(way[i-1], headingDeg, left)
		if !clearOfTaxiways(stop, headingDeg, size, others) {
			return off
		}
		return append(append([]motion.Point{}, off[:i-1]...), stop)
	}
	return off
}

// otherTaxiways is every named taxiway segment but those of the one that leaves the
// holding position toward next.
func otherTaxiways(surface contract.Surface, hold contract.SurfaceNode, next motion.Point) [][2]motion.Point {
	nodes := make(map[string]motion.Point, len(surface.Nodes))
	for _, node := range surface.Nodes {
		nodes[node.ID] = motion.At(node.LatitudeDeg, node.LongitudeDeg)
	}
	own, nearest := "", math.Inf(1)
	for _, edge := range surface.Edges {
		other := edge.To
		if edge.To == hold.ID {
			other = edge.From
		} else if edge.From != hold.ID {
			continue
		}
		at := nodes[hold.ID]
		if turn := math.Abs(motion.AngleDiff(motion.BearingDeg(at, next), motion.BearingDeg(at, nodes[other]))); turn < nearest {
			own, nearest = edge.Taxiway, turn
		}
	}
	var others [][2]motion.Point
	for _, edge := range surface.Edges {
		if !edge.OnRunway && edge.Taxiway != "" && edge.Taxiway != own {
			others = append(others, [2]motion.Point{nodes[edge.From], nodes[edge.To]})
		}
	}
	return others
}

// clearOfTaxiways reports the nose and both wingtips of an aircraft with its middle here
// far enough from every one of these segments.
func clearOfTaxiways(at motion.Point, headingDeg float64, size motion.Size, segments [][2]motion.Point) bool {
	for _, tip := range [][2]float64{{headingDeg, size.LengthM}, {headingDeg + 90, size.WingspanM}, {headingDeg - 90, size.WingspanM}} {
		point := motion.Destination(at, motion.Wrap360(tip[0]), tip[1]/2/motion.MetresPerNM)
		for _, segment := range segments {
			if point.MetersFromSegment(segment[0], segment[1]) < taxiwayClearM {
				return false
			}
		}
	}
	return true
}
