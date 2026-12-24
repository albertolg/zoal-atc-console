package terrain

import (
	"math"
	"sync/atomic"
)

// feetPerMetre turns the mesh's unit into a controller's.
const feetPerMetre = 3.28084

// tile is one degree square reduced to the highest and lowest ground of each
// cell, in whole metres, the southernmost row first and each row west to east.
//
// A cell's highest is never lower than any ground in it, so an answer is wrong
// only toward too high, and by no more than the half mile a cell is across.
type tile struct {
	highest, lowest [cellsPerTile]int16
	// top and bottom are the whole square's.
	top, bottom int16
	// The relief round each cell is worked out when it is first asked for and
	// is the same ever after, so it is kept: a bit for whether it has been
	// worked out, and one for what it was.
	judged, steep [(cellsPerTile + 31) / 32]atomic.Uint32
}

// measure works out what the whole square's highest and lowest are.
func (t *tile) measure() *tile {
	t.top, t.bottom = t.highest[0], t.lowest[0]
	for i := range t.highest {
		t.top, t.bottom = max(t.top, t.highest[i]), min(t.bottom, t.lowest[i])
	}
	return t
}

// relief is whether a cell was found to be mountainous, and whether anybody
// has looked.
func (t *tile) relief(cell int) (mountainous, judged bool) {
	bit := uint32(1) << (cell % 32)
	if t.judged[cell/32].Load()&bit == 0 {
		return false, false
	}
	return t.steep[cell/32].Load()&bit != 0, true
}

// judge keeps what a cell was found to be. The answer is written before the
// mark that there is one, so nobody reads the mark without it.
func (t *tile) judge(cell int, mountainous bool) {
	bit := uint32(1) << (cell % 32)
	if mountainous {
		t.steep[cell/32].Or(bit)
	}
	t.judged[cell/32].Or(bit)
}

// raster is a tile's elevation as the scenery holds it: rows from the south,
// each from the west.
type raster struct {
	width, height int
	// posts is a raster of points, the first and last of them on the tile's
	// edges, and otherwise of areas side by side.
	posts bool
	// metres is the height at one place in it.
	metres func(index int) float64
}

// reduce keeps the highest and lowest of everything in each cell. A post on
// the line between two cells is in both, and so is one either side of a cell
// that has none of its own, so nothing on a line or between two posts is lost.
func (r *raster) reduce() *tile {
	out := new(tile)
	for row := range cellsPerDegree {
		south, north := r.across(row, r.height)
		for column := range cellsPerDegree {
			west, east := r.across(column, r.width)
			highest, lowest := math.Inf(-1), math.Inf(1)
			for y := south; y <= north; y++ {
				for x := west; x <= east; x++ {
					metres := r.metres(y*r.width + x)
					highest, lowest = max(highest, metres), min(lowest, metres)
				}
			}
			cell := row*cellsPerDegree + column
			out.highest[cell], out.lowest[cell] = int16(math.Ceil(highest)), int16(math.Floor(lowest))
		}
	}
	return out.measure()
}

// across is the first and last of so many samples that bear on a cell.
func (r *raster) across(cell, samples int) (first, last int) {
	if r.posts {
		gaps := samples - 1
		return cell * gaps / cellsPerDegree, ((cell+1)*gaps + cellsPerDegree - 1) / cellsPerDegree
	}
	return cell * samples / cellsPerDegree, ((cell+1)*samples+cellsPerDegree-1)/cellsPerDegree - 1
}
