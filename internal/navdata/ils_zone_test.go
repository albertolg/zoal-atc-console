package navdata_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An ILS critical area is not the runway's protected zone. At San Diego on 28
// November apt.dat marks parallel taxiway Bravo "1204 ils 27" a hundred metres
// south of 09/27, and the boundary of that area was read as a hold short of
// runway 09: N625TM was taxied there, held, and when cleared for takeoff drove
// across the grass to the runway, because no taxiway joins it there. Only a
// departure or arrival zone is where a runway's hold line is painted.
func TestAnILSCriticalAreaIsNotARunwayHold(t *testing.T) {
	field := strings.Replace(smallField,
		"1202 3 4 twoway taxiway_C A\n",
		"1202 3 4 twoway taxiway_C A\n"+
			"1201 44.9980 -75.0050 both 5\n"+
			"1201 44.9980 -75.0030 both 6\n"+
			"1201 44.9980 -75.0010 both 7\n"+
			"1202 4 5 twoway taxiway_C B\n"+
			"1202 5 6 twoway taxiway_C B\n"+
			"1204 ils 25\n"+
			"1202 6 7 twoway taxiway_C B\n", 1)
	airport := parseField(t, field)
	for _, node := range airport.Surface.Nodes {
		if node.ID == "n5" || node.ID == "n6" {
			assert.Equal(t, contract.SurfaceTaxiway, node.Kind,
				"%s is the edge of an ILS critical area on a parallel taxiway, not a runway hold", node.ID)
		}
	}
	holds := 0
	for _, node := range airport.Surface.Nodes {
		if node.Kind == contract.SurfaceRunwayHold {
			holds++
		}
	}
	assert.Equal(t, 2, holds, "the runway's own two holds, and nothing from the ILS area")
}
