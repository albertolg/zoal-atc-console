package surveillance

import (
	"fmt"
	"math"
)

// The picture is partitioned by area.
//
// It used to be partitioned by the reporter's nearest airport, which is the
// simulator's answer and not a radar's: a controller sees the airspace it
// works, not the aircraft whose nearest field happens to match. Into Incheon
// the arrival's nearest airport was RK52, so Approach saw only traffic filed
// under RK52 — and an aircraft with no nearest airport at all, which is most
// of them at cruise, was in no picture anywhere.
//
// A cell is two degrees of latitude by two of longitude: big enough that a
// report from inside one is filed only there unless it is near an edge. A
// report is filed into
// the cell the reporter is in and into every other cell within cellReachNM of
// it, so the picture of any cell holds every reporter within that distance of
// any point in it — and with them everything their traffic feeds could see. A
// controller reads the one cell its aircraft is in and loses nobody across an
// edge.
const (
	cellDeg = 2.0
	// cellReachNM is how close another reporter must be to appear in an
	// aircraft's picture: farther than any minimum a controller separates by
	// and about as far as a traffic feed reports.
	cellReachNM = 40.0
)

// Cell is the area a point is in, as a picture key named for its south-west
// corner: "N36E126".
func Cell(latitude, longitude float64) string {
	row := int(math.Floor(latitude / cellDeg))
	column := int(math.Floor(normalLongitude(longitude) / cellDeg))
	return cellKey(row, column)
}

// cellsNear is the cell a point is in and every other cell within reachNM of
// it, which is where a report from that point is filed.
func cellsNear(latitude, longitude, reachNM float64) []string {
	row := int(math.Floor(latitude / cellDeg))
	column := int(math.Floor(normalLongitude(longitude) / cellDeg))
	cells := []string{cellKey(row, column)}
	reachLat := reachNM / 60
	cosine := math.Cos(latitude * math.Pi / 180)
	reachLon := 180.0
	if cosine > 0.01 {
		reachLon = math.Min(180, reachNM/(60*cosine))
	}
	spanRows := int(math.Ceil(reachLat / cellDeg))
	spanColumns := int(math.Ceil(reachLon / cellDeg))
	for dr := -spanRows; dr <= spanRows; dr++ {
		for dc := -spanColumns; dc <= spanColumns; dc++ {
			if dr == 0 && dc == 0 {
				continue
			}
			r, c := row+dr, column+dc
			if r < -90 || r >= 90 {
				continue
			}
			if distanceToCellNM(latitude, longitude, r, c) <= reachNM {
				cells = append(cells, cellKey(r, wrapColumn(c)))
			}
		}
	}
	return dedupe(cells)
}

// distanceToCellNM is how far a point is from the nearest edge of a cell.
func distanceToCellNM(latitude, longitude float64, row, column int) float64 {
	south, north := float64(row)*cellDeg, float64(row+1)*cellDeg
	west, east := float64(column)*cellDeg, float64(column+1)*cellDeg
	nearestLat := math.Max(south, math.Min(north, latitude))
	longitude = normalLongitude(longitude)
	nearestLon := longitude
	if longitude < west || longitude > east {
		nearestLon = west
		if math.Abs(angularGap(longitude, east)) < math.Abs(angularGap(longitude, west)) {
			nearestLon = east
		}
	}
	northNM := (nearestLat - latitude) * 60
	eastNM := angularGap(longitude, nearestLon) * 60 * math.Cos((latitude+nearestLat)/2*math.Pi/180)
	return math.Hypot(northNM, eastNM)
}

func angularGap(from, to float64) float64 {
	return math.Mod(to-from+540, 360) - 180
}

func normalLongitude(longitude float64) float64 {
	return math.Mod(math.Mod(longitude+180, 360)+360, 360) - 180
}

func wrapColumn(column int) int {
	span := int(360 / cellDeg)
	return ((column+int(180/cellDeg))%span+span)%span - int(180/cellDeg)
}

func cellKey(row, column int) string {
	row, column = row*int(cellDeg), column*int(cellDeg)
	ns, ew := 'N', 'E'
	if row < 0 {
		ns, row = 'S', -row
	}
	if column < 0 {
		ew, column = 'W', -column
	}
	return fmt.Sprintf("%c%02d%c%03d", ns, row, ew, column)
}

func dedupe(cells []string) []string {
	seen := map[string]bool{}
	out := cells[:0]
	for _, cell := range cells {
		if !seen[cell] {
			seen[cell] = true
			out = append(out, cell)
		}
	}
	return out
}
