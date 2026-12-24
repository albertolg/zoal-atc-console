package surveillance

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

func TestACellIsNamedForItsSouthWestCorner(t *testing.T) {
	assert.Equal(t, "N36E126", Cell(37.4625, 126.4392), "Incheon")
	assert.Equal(t, "N36W124", Cell(37.6213, -122.3790), "San Francisco")
	assert.Equal(t, "S34E150", Cell(-33.9, 151.2), "Sydney")
	assert.Equal(t, "N00E000", Cell(0.5, 0.5))
}

// A report is filed where the reporter is and wherever else it is within
// reach: every reporter within reach of an aircraft is in the picture of the
// cell that aircraft is in.
func TestAReportIsFiledWithinReach(t *testing.T) {
	middle := cellsNear(37.0, 127.0, cellReachNM)
	assert.Equal(t, []string{"N36E126"}, middle, "farther than reach from every edge")

	corner := cellsNear(37.95, 127.95, cellReachNM)
	assert.ElementsMatch(t, []string{"N36E126", "N38E126", "N36E128", "N38E128"}, corner)

	// Across the antimeridian the neighbour is on the other side.
	east := cellsNear(52.5, 179.9, cellReachNM)
	assert.Contains(t, east, "N52W180")
}

// The guarantee, checked by brute force: any two points within reach of each
// other, one of them is filed into the other's cell.
func TestEveryReporterInReachIsInTheSubjectsCell(t *testing.T) {
	for _, subject := range [][2]float64{{37.95, 127.95}, {36.02, 126.5}, {37.0, 126.01}} {
		cell := Cell(subject[0], subject[1])
		for lat := subject[0] - 1; lat < subject[0]+1; lat += 0.07 {
			for lon := subject[1] - 1.2; lon < subject[1]+1.2; lon += 0.09 {
				point := geo.At(lat, lon)
				if point.DistanceNM(geo.At(subject[0], subject[1])) > cellReachNM {
					continue
				}
				assert.Contains(t, cellsNear(lat, lon, cellReachNM), cell, "%.2f,%.2f near %v", lat, lon, subject)
			}
		}
	}
}
