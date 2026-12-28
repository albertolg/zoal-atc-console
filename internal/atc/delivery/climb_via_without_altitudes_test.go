package delivery_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// plainLike is Denver's PLAIN2 at Toronto: a climb off the runway and fixes, with an
// altitude at the first of them only where one is given.
func plainLike(atFt int) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PLAIN2", Runways: []string{"05"},
		Segments: []contract.ProcedureSegment{{
			Kind: contract.SegmentRunway, Transition: "RW05", Runways: []string{"05"},
			Legs: []contract.ProcedureLeg{
				// Where the first climb ends, which is no restriction.
				{Path: "VA", AltitudeFt: 5934, AltitudeRule: "+"},
				{Path: "DF", Fix: "EEONS", AltitudeFt: atFt, AltitudeRule: "+"},
				{Path: "TF", Fix: "HCT"},
			},
		}},
	}
}

// 53 of 98 departures from a simulated Denver were cleared "climb via SID" on a SID that
// names no altitude, and flew level: they had been given nothing to climb to. Such a SID
// takes "maintain" (FAA JO 7110.65 4-3-2 e.5).
func TestASIDThatNamesNoAltitudeIsClearedWithALevel(t *testing.T) {
	text, clearance := clearedOutUnder(t, "USA United States", "05", []contract.Procedure{plainLike(0)}, contract.FlightPlan{})

	assert.Equal(t, "PLAIN2", clearance.Departure)
	assert.False(t, clearance.ClimbVia)
	assert.Contains(t, text, "climb and maintain flight level two niner zero")
	assert.NotContains(t, text, "climb via SID")
}

func TestASIDThatNamesAnAltitudeIsFlownAsPublished(t *testing.T) {
	text, clearance := clearedOutUnder(t, "USA United States", "05", []contract.Procedure{plainLike(12000)}, contract.FlightPlan{})

	assert.True(t, clearance.ClimbVia)
	assert.Contains(t, text, "climb via SID")
	assert.NotContains(t, text, "climb and maintain")
}
