package terrain

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Every cell with ground inside the circle is in it, and none that is further
// off than a cell is across: measured cell by cell with geo.Point's own
// distance, at the equator, near the poles and on the date line.
func TestACircleHoldsEveryCellItTouches(t *testing.T) {
	const radius = 5.0
	for _, centre := range []geo.Point{
		geo.At(0.001, 0.001), geo.At(45.3225, -75.6692), geo.At(-44.411, 168.776),
		geo.At(-17.5, 179.99), geo.At(65.2, -180), geo.At(65.2, 180), geo.At(70, -179.95),
		geo.At(81.3, 12.4), geo.At(44, 9), geo.At(-45, 170),
	} {
		within := map[square]map[int]bool{}
		circle := around(centre, radius)
		for run := range circle.cells() {
			for cell := run.first; cell < run.past; cell++ {
				if within[run.square] == nil {
					within[run.square] = map[int]bool{}
				}
				assert.False(t, within[run.square][cell], "%v: %s %d twice", centre, run.square.String(), cell)
				within[run.square][cell] = true
			}
		}
		home, _ := cellAt(centre)
		for row := home.row - 1; row <= home.row+1; row++ {
			for east := -1; east <= 1; east++ {
				at := square{row, (home.column + east + 360) % 360}
				latitude, longitude := at.corner()
				for cell := range cellsPerTile {
					if centre.DistanceNM(at.centre(cell)) > radius+2 && !within[at][cell] {
						continue
					}
					nearest := 1e9
					for _, part := range [][2]float64{{0, 0}, {0, 1}, {1, 0}, {1, 1}, {.5, .5}, {0, .5}, {1, .5}, {.5, 0}, {.5, 1}} {
						corner := geo.At(
							float64(latitude)+(float64(cell/cellsPerDegree)+part[0])/cellsPerDegree,
							float64(longitude)+(float64(cell%cellsPerDegree)+part[1])/cellsPerDegree)
						nearest = min(nearest, centre.DistanceNM(corner))
					}
					if nearest < radius && !within[at][cell] {
						t.Fatalf("%v: %s cell %d is %.3f miles off and not in the circle", centre, at.String(), cell, nearest)
					}
					if nearest > radius+0.2 && within[at][cell] {
						t.Fatalf("%v: %s cell %d is %.3f miles off and in the circle", centre, at.String(), cell, nearest)
					}
				}
			}
		}
	}
}

// At a pole every longitude is in reach, and nothing is out of range.
func TestACircleOverAPole(t *testing.T) {
	for _, centre := range []geo.Point{geo.At(90, 0), geo.At(-90, 12), geo.At(89.99, 77), geo.At(-89.95, -180)} {
		columns := map[int]bool{}
		circle := around(centre, 15)
		for at := range circle.squares() {
			assert.True(t, at.row == 0 || at.row == 179, "%v %v", centre, at.String())
			columns[at.column] = true
		}
		assert.Len(t, columns, 360, "%v", centre)
		inner := around(centre, 5)
		for run := range inner.cells() {
			assert.True(t, run.first >= 0 && run.first < run.past && run.past <= cellsPerTile)
		}
		_, cell := cellAt(centre)
		assert.Less(t, cell, cellsPerTile)
	}
}

func TestASquareIsNamedAsTheSimulatorNamesIt(t *testing.T) {
	for want, at := range map[string]geo.Point{
		"-45+168": geo.At(-44.411, 168.776), "+45-076": geo.At(45.3, -75.7),
		"+00+000": geo.At(0.5, 0.5), "-01-001": geo.At(-0.5, -0.5), "+65-180": geo.At(65.5, 180),
		"+52+004": geo.At(52.3, 4.7),
	} {
		in, _ := cellAt(at)
		assert.Equal(t, want, in.String())
	}
	in, _ := cellAt(geo.At(-44.411, 168.776))
	assert.Equal(t, "s/Earth nav data/-50+160/-45+168.dsf", tilePath("s", in))
}

// A circle of no size is still where it is.
func TestACircleOfNothingHoldsItsCentre(t *testing.T) {
	for latitude := -89.97; latitude < 90; latitude += 0.31 {
		at := geo.At(latitude, latitude*1.9)
		in, cell := cellAt(at)
		held := false
		circle := around(at, 0)
		for run := range circle.cells() {
			held = held || run.square == in && run.first <= cell && cell < run.past
		}
		assert.True(t, held, "%v", at)
	}
}

// A question reads every square it will look in before it looks: the ones its
// circles touch, and the ones the relief of any cell in them is measured over.
// One left out would be a nil sheet in the middle of a controller's decision.
func TestASurveyLeavesOutNoSquareItLooksIn(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	edges := []geo.Point{
		geo.At(90, 0), geo.At(-90, 180), geo.At(89.75, -180), geo.At(0, 180), geo.At(45, 10),
		geo.At(-45, -179.999), geo.At(60, 179.9999),
	}
	for i := range 1500 {
		at := geo.At(random.Float64()*180-90, random.Float64()*360-180)
		switch {
		case i < len(edges):
			at = edges[i]
		case i%4 == 0: // beside a corner of a square, where a rounding would show
			at = geo.At(float64(random.IntN(179)-89)+random.NormFloat64()/10, float64(random.IntN(360)-180))
		case i%50 == 1:
			at.LatitudeDeg = 90 - random.Float64()*2
		}
		if !at.Usable() {
			continue
		}
		for _, distance := range []float64{3, 5} {
			read := map[square]bool{}
			circle := around(at, 5+reliefNM+cellReachNM)
			for in := range circle.squares() {
				read[in] = true
			}
			inner := around(at, distance)
			for run := range inner.cells() {
				if !read[run.square] {
					t.Fatalf("%v: %s is in the circle and not read", at, run.square.String())
				}
				for _, cell := range []int{run.first, run.past - 1} {
					circle := around(run.square.centre(cell), reliefNM)
					for in := range circle.squares() {
						if !read[in] {
							t.Fatalf("%v: %s is in the relief of %s %d and not read", at, in.String(), run.square.String(), cell)
						}
					}
				}
			}
		}
	}
}
