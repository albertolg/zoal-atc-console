package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// parallels is Miami's 08R, and the line of it on Lima seven.
type parallels struct{ field }

var (
	end08R, end26L = At(25.8007005, -80.3014304), At(25.8020175, -80.2695354)
	runway08R      = Runway{Ident: "8R", Threshold: end08R, CourseDeg: BearingDeg(end08R, end26L), LengthM: DistanceNM(end08R, end26L) * MetresPerNM}

	// Where ENY3858 stood between the parallels, and the way Ground gave it: from the
	// line of 08R behind it, over 08R (kmia/1, minute 30.95).
	between08s = At(25.802063, -80.282111)
	over08R    = []Point{At(25.80227, -80.28217), At(25.8015, -80.28195), At(25.80069, -80.28189), At(25.80041, -80.28188), At(25.80036, -80.28321)}
)

func (*parallels) Runway(_, ident string) (Runway, bool) { return runway08R, ident == "8R" }

func (*parallels) HoldShort(_ string, route []Point, runways []string) []Point {
	if len(runways) == 0 || runways[0] != "8R" || route[0] != over08R[0] {
		return nil
	}
	return route[:1]
}

func (f *Flight) sideOf08R() float64 {
	return CrossTrackNM(end08R, end26L, f.State.Position) * MetresPerNM
}

var (
	taxiOver08R = contract.Element{Kind: contract.ElementTaxi, Fix: "D42", Route: over08R, HoldShort: []string{"8R"}}
	cross08R    = contract.OnRunway(contract.ElementCrossRunway, "8R")
)

// offBetweenThe08s is an aircraft told to taxi over 08R from between the parallels.
func offBetweenThe08s(from Point, kts float64) *Flight {
	f := Parked(from, 165, 8, a320)
	f.State.GroundspeedKts = kts
	told(f, &parallels{}, taxiOver08R)
	return f
}

func TestAnAircraftPastTheLineWaitsForItsCrossing(t *testing.T) {
	f := offBetweenThe08s(between08s, 0)
	advance(f, 300, nil)
	require.Less(t, DistanceNM(f.State.Position, between08s)*MetresPerNM, 1.0, "08R is ahead and it is not cleared to cross")
	require.True(t, f.Holding())

	f = twin(t, f)
	told(f, &parallels{}, contract.Element{Kind: contract.ElementContinueTaxi})
	advance(f, 60, nil)
	require.Less(t, DistanceNM(f.State.Position, between08s)*MetresPerNM, 1.0, "continue taxi is not a crossing")

	told(f, &parallels{}, cross08R)
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Equal(t, PhaseStopped, f.Phase, "across and at the end of its route")
}

// Cleared in the same call, or before it has moved, it goes.
func TestAnAircraftPastTheLineGoesWhenClearedAtOnce(t *testing.T) {
	f := offBetweenThe08s(between08s, 0)
	told(f, &parallels{}, cross08R)
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Equal(t, PhaseStopped, f.Phase)
}

// A crossing taken back short of the runway, with the line behind, is waited for again.
func TestACrossingCancelledPastTheLineIsTakenBack(t *testing.T) {
	f := offBetweenThe08s(between08s, 0)
	told(f, &parallels{}, cross08R)
	advance(f, 3, nil)
	told(f, &parallels{}, holdPosition, contract.OnRunway(contract.ElementHoldShort, "8R"))
	told(f, &parallels{}, contract.Element{Kind: contract.ElementContinueTaxi})
	advance(f, 200, nil)
	require.Greater(t, math.Abs(f.sideOf08R()), runwayHalfM)
	told(f, &parallels{}, cross08R)
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Equal(t, PhaseStopped, f.Phase)
}

// On the runway, or too near to stop short of it, an aircraft goes on and off it,
// "hold position" or not, and stops only clear of it.
func TestAnAircraftOnTheRunwayGoesOffIt(t *testing.T) {
	near := Destination(over08R[1], BearingDeg(over08R[1], over08R[0]), 38/MetresPerNM)
	for name, from := range map[string]Point{"on it": over08R[1], "too near to stop": near} {
		t.Run(name, func(t *testing.T) {
			f := offBetweenThe08s(from, 15)
			advance(f, 3, nil)
			told(f, &parallels{}, holdPosition)
			advance(f, 300, nil)
			assert.Zero(t, f.State.GroundspeedKts)
			assert.Greater(t, math.Abs(f.sideOf08R()), runwayClearM-1)
		})
	}
}

// An aircraft that landed rolls off 08R and taxies away from it.
func TestAnArrivalRollingOffIsNotStopped(t *testing.T) {
	away := []Point{At(25.80140, -80.2818), over08R[1], between08s, over08R[0]}
	f := Parked(away[0], 345, 8, a320)
	f.State.GroundspeedKts = 15
	told(f, &parallels{}, contract.Element{Kind: contract.ElementTaxi, Fix: "D42", Route: away, HoldShort: []string{"8R"}})
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Equal(t, PhaseStopped, f.Phase)
}
