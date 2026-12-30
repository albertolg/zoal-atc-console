package runwayinuse

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// withoutSID is the runway each of so many departures that filed no SID is given at a place.
func withoutSID(t *testing.T, f *Fields, planned string, at geo.Point, flights int) map[string]int {
	t.Helper()
	given := map[string]int{}
	for i := range flights {
		inUse, _, err := f.InUse(t.Context(), "KDEN", contract.RunwayQuery{Operation: contract.RunwayDeparture,
			FlightID: fmt.Sprintf("ai:tt:%d:20261230", 380000+i), AircraftType: "B738", Position: &at, Runway: planned})
		assert.NoError(t, err)
		given[inUse.Runway]++
	}
	return given
}

func TestDeparturesWithoutASIDAreSharedOutToBringTheRunwaysLevel(t *testing.T) {
	const flights = 1000
	for name, c := range map[string]struct {
		planned string
		at      geo.Point
		day     []Departing
		off34L  float64
	}{
		"nobody recorded":            {"", denverStand, nil, 0.5},
		"34R has 300 of its own":     {"", denverStand, []Departing{{Runway: "34R", Flights: 300}, {Runway: "08", Flights: 500}}, 0.8},
		"34R has more than half":     {"", denverStand, []Departing{{Runway: "34R", Flights: 700}, {Runway: "08", Flights: 100}}, 1},
		"a runway not departed from": {"08", denverStand, nil, 0.5},
		"it planned one of them":     {"34R", denverStand, nil, 0},
		"it only reaches one":        {"", denverCargo, []Departing{{Runway: "34L", Flights: 900}, {Runway: "08", Flights: 100}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			given := withoutSID(t, recorded(departing(t, denverDeparting(), 340), c.day...), c.planned, c.at, flights)
			assert.InDelta(t, c.off34L, float64(given["34L"])/flights, 0.05)
			assert.Equal(t, flights, given["34L"]+given["34R"])
		})
	}
}

func TestLevelledFillsTheEmptiestFirst(t *testing.T) {
	assert.Equal(t, map[string]float64{"22L": 81, "27L": 259, "28R": 259},
		levelled(map[string]float64{"22L": 214, "27L": 36, "28R": 36}, 599), "O'Hare's recorded day")
	assert.Equal(t, map[string]float64{"34L": 100, "34R": 0}, levelled(map[string]float64{"34L": 0, "34R": 700}, 100))
	assert.Empty(t, levelled(map[string]float64{}, 10))
}
