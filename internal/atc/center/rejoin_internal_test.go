package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// AC21 was 33 miles south of ELALO, the last point of a route that ended
// there, and was sent back to it (C70). Past the last point, nothing on the
// route is ahead.
func TestNothingIsAheadOfAnAircraftPastTheLastPoint(t *testing.T) {
	route := []placedLeg{
		{leg: contract.ProcedureLeg{Fix: "ESPOB"}, latitude: 7, longitude: 105.555},
		{leg: contract.ProcedureLeg{Fix: "ESBUM"}, latitude: 4.869444, longitude: 104.475},
		{leg: contract.ProcedureLeg{Fix: "ELALO"}, latitude: 4.211111, longitude: 104.558056},
	}
	past := contract.AircraftState{LatitudeDeg: 3.6526174, LongitudeDeg: 104.612543}
	assert.Equal(t, len(route), notYetPassed(past, route))

	between := contract.AircraftState{LatitudeDeg: 4.5, LongitudeDeg: 104.52}
	assert.Equal(t, 2, notYetPassed(between, route), "between ESBUM and ELALO, ELALO is next")
}

// Singapore's ELAL1B is published only for runway 20: asked for another runway
// it has no path, and the route it is part of stopped at its first fix (C70).
func TestAnArrivalPublishedForOneRunwayIsStillItsRoute(t *testing.T) {
	star := contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "ELAL1B", Runways: []string{"20L", "20R"},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentRunway, Transition: "RW20B", Runways: []string{"20L", "20R"},
			Legs: []contract.ProcedureLeg{{Fix: "ELALO", Path: "IF"}, {Fix: "KANLA", Path: "TF"}, {Fix: "KILOT", Path: "TF"}}}}}
	for _, runway := range []string{"", "02L", "20R"} {
		var fixes []string
		for _, leg := range arrivalPath(star, runway, "") {
			fixes = append(fixes, leg.Fix)
		}
		assert.Equal(t, []string{"ELALO", "KANLA", "KILOT"}, fixes, runway)
	}
}
