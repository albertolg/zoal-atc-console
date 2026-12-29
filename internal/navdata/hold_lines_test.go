package navdata_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A runway three kilometres long with a taxiway beside it, 222 metres north. The
// taxi network draws the runway's area on A and C at its ends, and leaves B, half
// way along, out.
const missingLine = `1    0 0 0 CTST Test Field
1302 country USA United States
1302 datum_lat 45.0
1302 datum_lon -75.0
100 45.72 1 0 0.25 0 3 0  09 45.0000 -75.0200 0 0 3 0 0 0 27 45.0000 -74.9800 0 0 3 0 0 0
1201 45.0000 -75.0190 both 1
1201 45.0008 -75.0190 both 2
1201 45.0020 -75.0190 both 3
1201 45.0000 -75.0000 both 4
1201 45.0020 -75.0000 both 5
1201 45.0000 -74.9810 both 6
1201 45.0008 -74.9810 both 7
1201 45.0020 -74.9810 both 8
1202 1 2 twoway taxiway_E A
1204 departure 09,27
1202 2 3 twoway taxiway_E A
1202 4 5 twoway taxiway_E B
1202 6 7 twoway taxiway_E C
1204 departure 09,27
1202 7 8 twoway taxiway_E C
1202 3 5 twoway taxiway_E P
1202 5 8 twoway taxiway_E P
1202 1 4 twoway runway 09/27
1202 4 6 twoway runway 09/27
`

// lineAcrossB is a hold line painted across B 78 metres north of the centreline,
// from east to west, which puts the runway on its left.
const lineAcrossB = "120 Hold line\n111 45.0007 -74.9997 54\n115 45.0007 -75.0003\n"

// oneField is a dataset of one airport.
type oneField struct{ field *navdata.Airport }

func (o *oneField) Airport(context.Context, string) (*navdata.Airport, bool, error) {
	return o.field, true, nil
}
func (*oneField) Fix(context.Context, string, float64, float64) (navdata.Fix, bool, error) {
	return navdata.Fix{}, false, nil
}
func (*oneField) Variation(context.Context, float64, float64) (float64, bool, error) {
	return 0, true, nil
}

func addedLines(airport *navdata.Airport) []contract.SurfaceNode {
	var added []contract.SurfaceNode
	for _, node := range airport.Surface.Nodes {
		if node.Kind == contract.SurfaceRunwayHold && node.HoldSource != "" {
			added = append(added, node)
		}
	}
	return added
}

// metresNorth is how far a place is from the runway along the 45th parallel.
func metresNorth(node contract.SurfaceNode) float64 {
	from, at := motion.At(45, node.LongitudeDeg), motion.At(node.LatitudeDeg, node.LongitudeDeg)
	return motion.DistanceNM(from, at) * motion.MetresPerNM
}

func TestAWayOntoARunwayWithNoLineGetsOneAtThePublishedDistance(t *testing.T) {
	field := parseField(t, missingLine+"99\n")
	require.NoError(t, field.Surface.Validate())
	added := addedLines(field)
	require.Len(t, added, 1)
	assert.Equal(t, contract.HoldSourcePublished, added[0].HoldSource)
	assert.InDelta(t, -75.0, added[0].LongitudeDeg, 1e-6, "on B")
	assert.InDelta(t, 280*0.3048, metresNorth(added[0]), 0.5, "FAA: 280 feet, at sea level")

	for _, edge := range field.Surface.Edges {
		assert.False(t, edge.From == "n4" && edge.To == "n5", "B goes through the line")
	}

	high := parseField(t, strings.Replace(missingLine, "1    0 0 0", "1    5000 0 0", 1)+"99\n")
	require.Len(t, addedLines(high), 1)
	assert.InDelta(t, 330*0.3048, metresNorth(addedLines(high)[0]), 0.5, "a foot more for each hundred feet up")

	abroad := parseField(t, strings.Replace(missingLine, "USA United States", "FRA France", 1)+"99\n")
	require.Len(t, addedLines(abroad), 1)
	assert.InDelta(t, 90, metresNorth(addedLines(abroad)[0]), 0.5, "ICAO Annex 14 table 3-2")
}

func TestThePaintedLineIsTakenBeforeThePublishedDistance(t *testing.T) {
	added := addedLines(parseField(t, missingLine+lineAcrossB+"99\n"))
	require.Len(t, added, 1)
	assert.Equal(t, contract.HoldSourcePainted, added[0].HoldSource)
	assert.InDelta(t, 45.0007, added[0].LatitudeDeg, 1e-6)

	// Painted the other way round, it holds aircraft coming from the runway.
	turned := "120 Hold line\n111 45.0007 -75.0003 54\n115 45.0007 -74.9997\n"
	added = addedLines(parseField(t, missingLine+turned+"99\n"))
	require.Len(t, added, 1)
	assert.Equal(t, contract.HoldSourcePublished, added[0].HoldSource)

	// A line on a taxiway that has one already is that one.
	onA := strings.ReplaceAll(lineAcrossB, "-74.9997", "-75.0187")
	onA = strings.ReplaceAll(onA, "-75.0003", "-75.0193")
	assert.Len(t, addedLines(parseField(t, missingLine+onA+"99\n")), 1, "only B's")
}

func TestNoLineIsAddedWhereItWouldStopAnAircraftForNothing(t *testing.T) {
	for name, field := range map[string]string{
		"the taxiway beside the runway is nearer than the line would be": strings.ReplaceAll(missingLine, "45.0020", "45.0007"),
		"the taxiway is only a way off the runway":                       strings.Replace(missingLine, "1202 4 5 twoway", "1202 4 5 oneway", 1),
		"departures would be sent to it": strings.NewReplacer(
			"45.0000 -75.0000 both 4", "45.0000 -75.0195 both 4", "45.0020 -75.0000 both 5", "45.0020 -75.0195 both 5").Replace(missingLine),
		"the network draws no area for the runway": strings.ReplaceAll(missingLine, "1204 departure 09,27\n", ""),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, addedLines(parseField(t, field+"99\n")))
		})
	}
}

// An aircraft stopped short of one runway may not be on another, or so near it
// that Tower does not take it to be off it. Sioux Falls's C2 and A2 meet where
// 09/27 and 15/33 cross, and one line there is for both.
func TestNoLineIsAddedWhereAnotherRunwayIsInTheWay(t *testing.T) {
	through := "100 45.72 1 0 0.25 0 3 0  18 45.0100 -75.0000 0 0 3 0 0 0 36 44.9900 -75.0000 0 0 3 0 0 0\n"
	assert.Empty(t, addedLines(parseField(t, missingLine+through+"99\n")), "both runways at once")

	beside := "100 45.72 1 0 0.25 0 3 0  08 45.0018 -75.0200 0 0 3 0 0 0 26 45.0018 -74.9800 0 0 3 0 0 0\n"
	assert.Empty(t, addedLines(parseField(t, missingLine+beside+"99\n")), "no room between the two")
}

// The simulated pilot stops at the line on the way over, and an arrival coming
// off the runway there is not stopped by it.
func TestAnAddedLineStopsTheWayOnAndNotTheWayOff(t *testing.T) {
	field := parseField(t, missingLine+lineAcrossB+"99\n")
	places := navdata.NewPlaces(&oneField{field})
	line := motion.At(45.0007, -75.0)
	taxiway, runway, beyond := motion.At(45.0020, -75.0), motion.At(45, -75.0), motion.At(44.9980, -75.0)

	held := places.HoldShort("CTST", []motion.Point{taxiway, line, runway, beyond}, []string{"27"})
	require.Len(t, held, 1)
	assert.Less(t, motion.DistanceNM(held[0], line)*motion.MetresPerNM, 1.0)

	exit := places.Exit("CTST", "27", motion.At(45, -74.9970), 270, motion.Size{})
	require.NotEmpty(t, exit)
	last := exit[len(exit)-1]
	assert.Greater(t, math.Abs(last.LatitudeDeg-45), 0.0007, "off past the line, and not stopped at it")
}

// A gate is not joined between the line and the runway.
func TestAGateIsNotJoinedInsideAnAddedLine(t *testing.T) {
	gate := "1300 45.0004 -75.0010 90 gate jets Gate 1\n"
	field := parseField(t, missingLine+lineAcrossB+gate+"99\n")
	for _, node := range field.Surface.Nodes {
		assert.False(t, strings.HasPrefix(node.ID, "j"), "joined halfway along the way onto the runway")
	}
}
