package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A clearance said again changes nothing about the way to the runway: the aircraft
// keeps to its taxi route and its hold line, whether it was taxiing or told to stop.
func TestAClearanceSaidAgainKeepsTheTaxiRoute(t *testing.T) {
	for name, again := range map[string]func(f *Flight){
		"cleared for takeoff twice": func(f *Flight) { told(f, &field{}, clearedOnto25) },
		"line up, then cleared": func(f *Flight) {
			told(f, &field{}, lineUp25)
			told(f, &field{}, clearedOnto25)
		},
		"stopped, then cleared again": func(f *Flight) {
			f.now.Paused = true
			told(f, &field{}, clearedOnto25)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := clearedInTheLine(t)
			again(f)
			require.NotNil(t, f.now.LineUpHold, "still knows its hold line")
			nearest := 1e9
			advance(f, 400, func(f *Flight) bool {
				nearest = min(nearest, DistanceNM(f.State.Position, cornerBefore25)*MetresPerNM)
				return f.Phase == PhaseAirborne
			})
			assert.Equal(t, PhaseAirborne, f.Phase)
			assert.Less(t, nearest, 30.0, "by the taxiway, not straight across the grass")
		})
	}
}

// Line up and wait said twice keeps to the route too, and still waits.
func TestALineUpSaidAgainKeepsTheTaxiRoute(t *testing.T) {
	f := clearedInTheLine(t)
	told(f, &field{}, lineUp25)
	told(f, &field{}, lineUp25)
	nearest := 1e9
	advance(f, 400, func(f *Flight) bool {
		nearest = min(nearest, DistanceNM(f.State.Position, cornerBefore25)*MetresPerNM)
		return settled(f)
	})
	assert.Equal(t, PhaseLinedUp, f.Phase)
	assert.Less(t, nearest, 30.0)
}

// Hold position after the clearance was said again still stops it at the hold line.
func TestAClearanceSaidAgainCanStillBeTakenBack(t *testing.T) {
	f := clearedInTheLine(t)
	told(f, &field{}, clearedOnto25)
	told(f, &field{}, holdPosition)
	told(f, &field{}, continueTaxi)
	advance(f, 400, settled)
	assert.True(t, f.Holding(), "short of the runway")
	assert.Less(t, DistanceNM(f.State.Position, holdLine25)*MetresPerNM, HoldShortStopM+10)
}

// Standing behind another aircraft, it is cleared again and still waits for it.
func TestAClearanceSaidAgainDoesNotDriveThroughTraffic(t *testing.T) {
	f := clearedInTheLine(t)
	in := Destination(f.State.Position, f.State.HeadingDeg, 100/MetresPerNM)
	other := []Neighbour{{FlightID: "in front", State: State{Position: in, HeadingDeg: f.State.HeadingDeg, OnGround: true}}}
	for second := range 300 {
		if second > 60 && second%60 == 0 {
			told(f, &field{}, clearedOnto25)
		}
		f.Traffic(other)
		f.Advance(1)
		require.Greater(t, DistanceNM(f.State.Position, in)*MetresPerNM, 50.0)
	}
	assert.Zero(t, f.State.GroundspeedKts)
	assert.Equal(t, PhaseTaxiing, f.Phase)

	f.Traffic(nil)
	advance(f, 400, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	assert.Equal(t, PhaseAirborne, f.Phase, "and goes when it is clear")
}

// Said again during the roll or after it, the aircraft is already doing it.
func TestAClearanceSaidAgainDuringTheRollIsNothing(t *testing.T) {
	f := clearedInTheLine(t)
	advance(f, 400, func(f *Flight) bool { return f.Phase == PhaseTakeoff && f.State.GroundspeedKts > 60 })
	require.Equal(t, PhaseTakeoff, f.Phase)
	before := f.State.GroundspeedKts
	told(f, &field{}, clearedOnto25)
	f.Advance(1)
	assert.Equal(t, PhaseTakeoff, f.Phase)
	assert.Greater(t, f.State.GroundspeedKts, before)

	advance(f, 120, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	f.Advance(5)
	told(f, &field{}, clearedOnto25)
	assert.Equal(t, PhaseAirborne, f.Phase)
}

// It still stops short of a runway it crosses on the way: neither clearance is for
// that one.
func TestAClearanceSaidAgainDoesNotCrossAnotherRunway(t *testing.T) {
	crossing := Destination(cornerBefore25, 70, 0.1)
	f := Parked(Destination(cornerBefore25, 70, 0.3), 250, 374, a320)
	f.Taxi([]Point{crossing, cornerBefore25, holdLine25}, []Point{crossing, holdLine25})
	f.Advance(1)
	f.TakeOff(runway25, 5000)
	f.TakeOff(runway25, 5000)
	advance(f, 300, settled)
	assert.True(t, f.Holding())
	assert.Less(t, DistanceNM(f.State.Position, crossing)*MetresPerNM, HoldShortStopM+10)
}
