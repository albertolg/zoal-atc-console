package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

var (
	holdPosition   = contract.Actionless(contract.ElementHoldPosition)
	continueTaxi   = contract.Actionless(contract.ElementContinueTaxi)
	lineUp25       = contract.OnRunway(contract.ElementLineUpAndWait, "25")
	clearedOnto25  = contract.OnRunway(contract.ElementClearedTakeoff, "25")
	holdLine25     = Destination(runway25.Threshold, 340, 0.05)
	cornerBefore25 = Destination(holdLine25, 340, 0.15)
)

func told(f *Flight, places Places, elements ...contract.Element) {
	f.Obey(elements, "CYOW", places)
}

// clearedInTheLine is an aircraft taxiing to 25, round a corner from its hold line,
// that has been cleared for take-off.
func clearedInTheLine(t *testing.T) *Flight {
	t.Helper()
	f := Parked(Destination(cornerBefore25, 70, 0.2), 250, 374, a320)
	told(f, &field{}, contract.Element{Kind: contract.ElementTaxi, Runway: "25",
		Route: []geo.Point{cornerBefore25, holdLine25}, HoldShort: []string{"25"}})
	advance(f, 10, nil)
	told(f, &field{}, clearedOnto25)
	advance(f, 10, nil)
	require.Equal(t, PhaseTaxiing, f.Phase)
	return f
}

func settled(f *Flight) bool {
	return f.Phase == PhaseAirborne || f.Phase == PhaseLinedUp || f.Phase == PhaseStopped || f.Holding()
}

// A take-off cancelled with "hold position" stayed on record, and the aircraft took
// off when it was next told to line up and wait.
func TestALineUpAfterACancelledTakeoffWaits(t *testing.T) {
	f := clearedInTheLine(t)
	told(f, &field{}, holdPosition, contract.OnRunway(contract.ElementHoldShort, "25"))
	advance(f, 30, nil)
	require.Zero(t, f.State.GroundspeedKts)

	told(f, &field{}, lineUp25)
	nearestCorner := 1e9
	advance(f, 400, func(f *Flight) bool {
		nearestCorner = min(nearestCorner, DistanceNM(f.State.Position, cornerBefore25)*MetresPerNM)
		return settled(f)
	})
	require.Equal(t, PhaseLinedUp, f.Phase)
	assert.Less(t, nearestCorner, 30.0, "by the taxiway, not straight across the grass")
	advance(f, 60, nil)
	assert.Equal(t, PhaseLinedUp, f.Phase, "no take-off without a clearance")
}

func TestALineUpReplacesATakeoffClearance(t *testing.T) {
	f := clearedInTheLine(t)
	told(f, &field{}, lineUp25)
	advance(f, 400, settled)
	advance(f, 60, nil)
	assert.Equal(t, PhaseLinedUp, f.Phase)
}

// Told to continue its taxi, it stops at the hold line it was cleared past before.
func TestAContinuedTaxiAfterACancelledTakeoffStopsAtTheHoldLine(t *testing.T) {
	f := clearedInTheLine(t)
	told(f, &field{}, holdPosition)
	advance(f, 30, nil)
	told(f, &field{}, continueTaxi)
	advance(f, 400, settled)
	advance(f, 60, nil)
	assert.Contains(t, []Phase{PhaseTaxiing, PhaseStopped}, f.Phase)
	assert.Less(t, DistanceNM(f.State.Position, holdLine25)*MetresPerNM, HoldShortStopM+5)
}

func TestATakeoffClearanceAfterTheHoldGoes(t *testing.T) {
	for name, stop := range map[string]func(*Flight) bool{
		"in the line":      func(*Flight) bool { return true },
		"at the hold line": func(f *Flight) bool { return DistanceNM(f.State.Position, holdLine25)*MetresPerNM < 18 },
		"past it":          func(f *Flight) bool { return DistanceNM(f.State.Position, runway25.Threshold)*MetresPerNM < 60 },
	} {
		t.Run(name, func(t *testing.T) {
			f := clearedInTheLine(t)
			advance(f, 400, stop)
			told(f, &field{}, holdPosition)
			advance(f, 60, nil)
			require.Equal(t, PhaseTaxiing, f.Phase)
			require.Zero(t, f.State.GroundspeedKts, "stopped where it was, short of the runway or not")

			restored, err := Restore(f.Snapshot(), &field{})
			require.NoError(t, err)
			told(restored, &field{}, clearedOnto25)
			advance(restored, 600, func(f *Flight) bool { return f.Phase == PhaseAirborne })
			assert.Equal(t, PhaseAirborne, restored.Phase)
		})
	}
}

// On its roll it goes, and in the air it flies, whatever it is told about the runway.
func TestAHoldDoesNotStopATakeoffRoll(t *testing.T) {
	for name, element := range map[string]contract.Element{"hold position": holdPosition, "line up and wait": lineUp25} {
		t.Run(name, func(t *testing.T) {
			f := clearedInTheLine(t)
			advance(f, 600, func(f *Flight) bool { return f.Phase == PhaseTakeoff && f.State.GroundspeedKts > 60 })
			told(f, &field{}, element)
			advance(f, 120, func(f *Flight) bool { return f.Phase == PhaseAirborne })
			require.Equal(t, PhaseAirborne, f.Phase)
			told(f, &field{}, element)
			advance(f, 5, nil)
			assert.Equal(t, PhaseAirborne, f.Phase)
		})
	}
}

// twoRunways has 32 and then 25 to hold short of on one route.
type twoRunways struct{ field }

func (*twoRunways) HoldShort(_ string, route []Point, runways []string) []Point {
	var out []Point
	for _, runway := range runways {
		if at := map[string]int{"32": 1, "25": 3}[runway]; at > 0 && at < len(route) {
			out = append(out, route[at])
		}
	}
	return out
}

// atTheCrossing is an aircraft stopped short of 32 on its way to 25.
func atTheCrossing(t *testing.T) (*Flight, []Point) {
	t.Helper()
	start := At(45.32, -75.66)
	var route []Point
	for _, nm := range []float64{0.1, 0.2, 0.3, 0.4, 0.5} {
		route = append(route, Destination(start, 90, nm))
	}
	f := Parked(start, 90, 374, a320)
	told(f, &twoRunways{}, contract.Element{Kind: contract.ElementTaxi, Runway: "25", Route: route, HoldShort: []string{"32", "25"}})
	advance(f, 400, func(f *Flight) bool { return f.Holding() && f.State.GroundspeedKts == 0 })
	require.True(t, f.Holding())
	return f, route
}

// A crossing cancelled or said again counts once: cleared across 32, the aircraft
// still stops at 25.
func TestACrossingGivenTwiceIsOneCrossing(t *testing.T) {
	cross, short := contract.OnRunway(contract.ElementCrossRunway, "32"), contract.OnRunway(contract.ElementHoldShort, "32")
	for name, between := range map[string][]contract.Element{
		"said again": nil,
		"cancelled":  {holdPosition, short},
	} {
		t.Run(name, func(t *testing.T) {
			f, route := atTheCrossing(t)
			told(f, &twoRunways{}, cross)
			told(f, &twoRunways{}, between...)
			told(f, &twoRunways{}, cross)
			advance(f, 400, settledPast(route[2]))
			require.True(t, f.Holding(), "stopped at the next runway")
			assert.Less(t, DistanceNM(f.State.Position, route[3])*MetresPerNM, HoldShortStopM+1)
		})
	}
}

func settledPast(at Point) func(*Flight) bool {
	past := false
	return func(f *Flight) bool {
		past = past || DistanceNM(f.State.Position, at)*MetresPerNM < 40
		return f.Phase == PhaseStopped || (past && f.Holding())
	}
}

// "Continue taxi" does not take an aircraft over a runway its crossing of was
// cancelled. A hold short said with the crossing, for the runway after it, takes
// nothing back.
func TestACancelledCrossingIsNotContinued(t *testing.T) {
	f, route := atTheCrossing(t)
	cross := contract.OnRunway(contract.ElementCrossRunway, "32")
	told(f, &twoRunways{}, cross)
	told(f, &twoRunways{}, holdPosition, contract.OnRunway(contract.ElementHoldShort, "32"))
	told(f, &twoRunways{}, continueTaxi)
	advance(f, 60, nil)
	assert.Less(t, DistanceNM(f.State.Position, route[1])*MetresPerNM, HoldShortStopM+1)

	told(f, &twoRunways{}, cross, contract.OnRunway(contract.ElementHoldShort, "25"))
	advance(f, 400, settledPast(route[2]))
	assert.Less(t, DistanceNM(f.State.Position, route[3])*MetresPerNM, HoldShortStopM+1)
}
