package terrain

import (
	"fmt"
	"iter"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	// cellsPerDegree makes a cell half a minute of latitude and of longitude:
	// half a mile north to south, and less east to west away from the equator.
	cellsPerDegree = 120
	cellsPerTile   = cellsPerDegree * cellsPerDegree
	// earthRadiusNM is geo.Point's, so a distance measured here and one
	// measured there are the same number.
	earthRadiusNM = 3440.065
)

// square is a degree square, counted north from the south pole and east from
// the date line, so that stepping over the line is arithmetic and not a case.
type square struct{ row, column int }

// corner is the square's south-west corner in whole degrees.
func (s *square) corner() (latitudeDeg, longitudeDeg int) { return s.row - 90, s.column - 180 }

// String is the square as the simulator names its tile, "-45+168".
func (s *square) String() string {
	latitude, longitude := s.corner()
	return fmt.Sprintf("%+03d%+04d", latitude, longitude)
}

// centre is the middle of one of the square's cells.
func (s *square) centre(cell int) geo.Point {
	latitude, longitude := s.corner()
	return geo.At(
		float64(latitude)+(float64(cell/cellsPerDegree)+0.5)/cellsPerDegree,
		float64(longitude)+(float64(cell%cellsPerDegree)+0.5)/cellsPerDegree)
}

// cellAt is the square a usable point is in, and which of its cells.
func cellAt(p geo.Point) (square, int) {
	row := min(int((p.LatitudeDeg+90)*cellsPerDegree), 180*cellsPerDegree-1)
	column := int((p.LongitudeDeg+180)*cellsPerDegree) % (360 * cellsPerDegree)
	return square{row / cellsPerDegree, column / cellsPerDegree},
		row%cellsPerDegree*cellsPerDegree + column%cellsPerDegree
}

// circle is everywhere within a distance of a point, on the sphere. The
// distance is less than a quarter of the way round the earth.
type circle struct {
	centre    geo.Point
	radiusDeg float64
	cosine    float64
	// haversine is the radius's.
	haversine float64
	// widestDeg is the latitude the circle is widest at, in longitude: a
	// little nearer the pole than its centre, and the pole itself when the
	// circle holds it.
	widestDeg float64
}

// smallestCircleNM is about two yards. With a radius of zero, rounding in the
// sine would leave the circle without its own centre.
const smallestCircleNM = 0.001

func around(centre geo.Point, radiusNM float64) circle {
	radiusNM = max(radiusNM, smallestCircleNM)
	radius, latitude := radiusNM/earthRadiusNM, centre.LatitudeDeg*math.Pi/180
	widest := math.Asin(max(-1, min(1, math.Sin(latitude)/math.Cos(radius))))
	return circle{
		centre: centre, radiusDeg: radius * 180 / math.Pi, cosine: math.Cos(latitude),
		haversine: haversine(radius), widestDeg: widest * 180 / math.Pi,
	}
}

func haversine(radians float64) float64 {
	half := math.Sin(radians / 2)
	return half * half
}

// halfWidth is how many degrees of longitude either side of its centre the
// circle reaches between two latitudes, and false where it does not reach them.
func (c *circle) halfWidth(southDeg, northDeg float64) (float64, bool) {
	at := max(southDeg, min(northDeg, c.widestDeg))
	left := c.haversine - haversine((at-c.centre.LatitudeDeg)*math.Pi/180)
	if left < 0 {
		return 0, false
	}
	// The parallel shrinks to nothing at the pole, where every longitude is in
	// reach.
	parallel := c.cosine * math.Cos(at*math.Pi/180)
	if left >= parallel {
		return 180, true
	}
	return 2 * math.Asin(math.Sqrt(left/parallel)) * 180 / math.Pi, true
}

// span is a run of columns in one row of a grid laid over the earth. It may
// run past the last column and on from the first.
type span struct{ row, column, count int }

// spans is every box the circle touches, on a grid of so many rows and columns
// to the degree. A box only partly inside counts.
func (c *circle) spans(perDegree int) iter.Seq[span] {
	ring, size := 360*perDegree, float64(perDegree)
	first := max(0, int(math.Floor((c.centre.LatitudeDeg-c.radiusDeg+90)*size)))
	last := min(180*perDegree-1, int(math.Floor((c.centre.LatitudeDeg+c.radiusDeg+90)*size)))
	return func(yield func(span) bool) {
		for row := first; row <= last; row++ {
			half, reached := c.halfWidth(float64(row)/size-90, float64(row+1)/size-90)
			if !reached {
				continue
			}
			west := int(math.Floor((c.centre.LongitudeDeg - half + 180) * size))
			east := int(math.Floor((c.centre.LongitudeDeg + half + 180) * size))
			if !yield(span{row: row, column: (west + ring) % ring, count: min(east-west+1, ring)}) {
				return
			}
		}
	}
}

// squares is every degree square the circle touches.
func (c *circle) squares() iter.Seq[square] {
	return func(yield func(square) bool) {
		for s := range c.spans(1) {
			for i := range s.count {
				if !yield(square{s.row, (s.column + i) % 360}) {
					return
				}
			}
		}
	}
}

// run is neighbouring cells of one square, west to east.
type run struct {
	square      square
	first, past int
}

// cells is every cell the circle touches.
func (c *circle) cells() iter.Seq[run] {
	return func(yield func(run) bool) {
		for s := range c.spans(cellsPerDegree) {
			for column, left := s.column, s.count; left > 0; {
				within := column % cellsPerDegree
				count := min(left, cellsPerDegree-within)
				first := s.row%cellsPerDegree*cellsPerDegree + within
				if !yield(run{square{s.row / cellsPerDegree, column / cellsPerDegree}, first, first + count}) {
					return
				}
				column, left = (column+count)%(360*cellsPerDegree), left-count
			}
		}
	}
}
