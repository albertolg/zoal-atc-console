package terrain

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// cellReachNM is a little more than from a cell's middle to its corner. A cell
// on the edge of a circle is in it, and its own relief is measured from its
// middle.
const cellReachNM = 0.5

// survey is the ground one question is about, all of it read.
type survey struct {
	grid   Grid
	sheets map[square]*sheet
	// minima is what the grid said of the squares with no tile, each asked
	// once.
	minima map[square]gridMinimum
	// flat is a survey with nothing in it that could be mountainous, which is
	// most of them, and saves looking.
	flat bool
}

type gridMinimum struct {
	feet  float64
	found bool
}

// survey reads every square within a distance of a path.
func (g *Ground) survey(ctx context.Context, path []geo.Point, withinNM float64) (*survey, error) {
	var wanted []square
	seen := map[square]bool{}
	for _, at := range path {
		circle := around(at, withinNM)
		for square := range circle.squares() {
			if !seen[square] {
				seen[square] = true
				wanted = append(wanted, square)
			}
		}
	}
	sheets, err := g.tiles.take(ctx, wanted)
	if err != nil {
		return nil, err
	}
	out := &survey{grid: g.grid, sheets: sheets, flat: true}
	top, bottom := math.MinInt, math.MaxInt
	for _, sheet := range sheets {
		switch {
		case sheet.tile != nil:
			top, bottom = max(top, int(sheet.tile.top)), min(bottom, int(sheet.tile.bottom))
		case sheet.err != nil:
			out.flat = false
		default:
			top, bottom = max(top, 0), min(bottom, 0)
		}
	}
	if out.flat && len(sheets) > 0 {
		out.flat = !steep(top, bottom)
	}
	return out, nil
}

// steep is whether ground that changes this much, in metres, is mountainous.
func steep(highest, lowest int) bool {
	return float64(highest-lowest)*feetPerMetre > reliefFt
}

// need is the altitude one circle needs, what that was read from, and whether
// the ground it was read off was given the higher height for mountains.
type need struct {
	feet        float64
	basis       contract.TerrainBasis
	mountainous bool
}

// minimum is what one circle needs, and what that was read from. It looks no
// further than it must to know whether the circle needs more than most, the
// highest need found so far on the path, and answers with something no higher
// when it does not.
//
// The highest ground does not always need the most: a lower mountainous cell
// can need 2,000 feet over it where a higher one beside it needs 1,000. So
// every cell that could still need more than the most found is checked.
func (s *survey) minimum(ctx context.Context, within circle, by rule, most float64) (need, error) {
	found := need{feet: math.Inf(-1), basis: contract.TerrainUnknown}
	var highest int16 = math.MinInt16
	var highestAt square
	highestCell := -1
	for run := range within.cells() {
		tile := s.sheets[run.square].tile
		if tile == nil {
			published, err := s.offRoute(ctx, run.square)
			if err != nil || !published.found {
				return need{}, err
			}
			if published.feet > found.feet {
				found = need{feet: published.feet, basis: contract.TerrainGrid}
			}
			continue
		}
		for i, metres := range tile.highest[run.first:run.past] {
			if metres > highest || highestCell < 0 {
				highest, highestAt, highestCell = metres, run.square, run.first+i
			}
		}
	}
	if highestCell < 0 {
		return found, nil
	}
	ground := float64(highest) * feetPerMetre
	// The highest ground first. It settles it wherever it is mountainous
	// itself, which in mountains it usually is.
	settled := !by.twoHeights() || s.flat || ground+by.mountainousFt <= most
	highestNeeds := need{feet: ground + by.heightFt, basis: contract.TerrainMesh}
	if by.twoHeights() && (by.allMountainous || !settled && s.mountainous(highestAt, highestCell)) {
		highestNeeds.feet, highestNeeds.mountainous, settled = ground+by.mountainousFt, true, true
	}
	if highestNeeds.feet >= found.feet {
		found = highestNeeds
	}
	if settled {
		return found, nil
	}
	for run := range within.cells() {
		tile := s.sheets[run.square].tile
		if tile == nil {
			continue
		}
		for i, metres := range tile.highest[run.first:run.past] {
			needs := float64(metres)*feetPerMetre + by.mountainousFt
			if needs > found.feet && needs > most && s.mountainous(run.square, run.first+i) {
				found = need{feet: needs, basis: contract.TerrainMesh, mountainous: true}
			}
		}
	}
	return found, nil
}

// offRoute is the grid's minimum for a square with no tile. It is an altitude
// to fly already, so nothing is added to it.
func (s *survey) offRoute(ctx context.Context, at square) (gridMinimum, error) {
	if known, asked := s.minima[at]; asked || s.grid == nil {
		return known, nil
	}
	latitude, longitude := at.corner()
	feet, found, err := s.grid.OffRouteMinimum(ctx, latitude, longitude)
	if err != nil {
		return gridMinimum{}, err
	}
	if s.minima == nil {
		s.minima = map[square]gridMinimum{}
	}
	s.minima[at] = gridMinimum{feet: float64(feet), found: found}
	return s.minima[at], nil
}

// mountainous is whether the ground within 10 miles of a cell changes by more
// than 3,000 feet. A square the scenery does not have is taken as the sea,
// which it nearly always is. One that could not be read may be a mountain, so
// the cell is taken as mountainous, and that result is not kept, because the
// square may be read later.
func (s *survey) mountainous(at square, cell int) bool {
	own := s.sheets[at].tile
	if found, judged := own.relief(cell); judged {
		return found
	}
	highest, lowest := math.MinInt, math.MaxInt
	circle := around(at.centre(cell), reliefNM)
	for run := range circle.cells() {
		sheet := s.sheets[run.square]
		if sheet.tile == nil {
			if sheet.err != nil {
				return true
			}
			highest, lowest = max(highest, 0), min(lowest, 0)
			continue
		}
		for _, metres := range sheet.tile.highest[run.first:run.past] {
			highest = max(highest, int(metres))
		}
		for _, metres := range sheet.tile.lowest[run.first:run.past] {
			lowest = min(lowest, int(metres))
		}
	}
	found := steep(highest, lowest)
	own.judge(cell, found)
	return found
}
