package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// field is Ottawa as Places: runway 25, a fix, a two-leg SID, and a
// variation of 13 degrees west.
type field struct{}

var tukir = At(45.10, -76.10)

func (*field) Runway(airport, ident string) (Runway, bool) {
	return runway25, airport == "CYOW" && ident == "25"
}
func (*field) Fix(ident string, _ Point) (Point, bool) { return tukir, ident == "TUKIR" }
func (*field) Procedure(_, name, _ string) ([]Leg, bool) {
	if name != "OTWA1" {
		return nil, false
	}
	return []Leg{{Path: "VA", CourseDeg: 250, AltitudeFt: 1000}, {Path: "DF", Fix: tukir, HasFix: true}}, true
}

// MissedApproach is I25's: straight out to 1,400 feet, then direct TUKIR
// climbing to 3,000.
func (*field) ApproachFrom(_, _, _, _ string) ([]Leg, bool) { return nil, false }

func (*field) MissedApproach(airport, name, _ string) ([]Leg, bool) {
	if airport != "CYOW" || name != "I25" {
		return nil, false
	}
	return []Leg{{Path: "CA", CourseDeg: 250, AltitudeFt: 1400}, {Path: "DF", Fix: tukir, HasFix: true, AltitudeFt: 3000}}, true
}
func (*field) HoldShort(_ string, route []Point, runways []string) []Point {
	if len(runways) == 0 || len(route) == 0 {
		return nil
	}
	return []Point{route[len(route)-1]}
}
func (*field) Variation(Point) float64 { return -13 }
func (*field) Exit(_, _ string, position Point, heading float64, _ Size) []Point {
	off := Destination(position, heading, 0.3)
	return []Point{off, Destination(off, Wrap360(heading+90), 0.1)}
}

func TestTheFlightDoesWhatItWasTold(t *testing.T) {
	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)
	f := Parked(stand, 160, 374, a320)
	twelve := contract.FeetOf(12000)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedAsFiled, Fix: "CYYZ", Procedure: "OTWA1", Altitude: &twelve}}, "CYOW", &field{})
	f.Obey([]contract.Element{{Kind: contract.ElementTaxi, Runway: "25", Route: []geo.Point{hold}, HoldShort: []string{"25"}}}, "CYOW", &field{})
	require.Equal(t, PhaseTaxiing, f.Phase)

	f.Obey([]contract.Element{contract.Actionless(contract.ElementHoldPosition)}, "CYOW", &field{})
	f.Advance(30)
	assert.Zero(t, f.State.GroundspeedKts, "holding position")
	f.Obey([]contract.Element{contract.Actionless(contract.ElementContinueTaxi)}, "CYOW", &field{})
	advance(f, 400, func(f *Flight) bool { return f.Holding() || f.Phase == PhaseStopped })

	f.Obey([]contract.Element{contract.OnRunway(contract.ElementLineUpAndWait, "25")}, "CYOW", &field{})
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseLinedUp })
	require.Equal(t, PhaseLinedUp, f.Phase)
	f.Advance(20)
	assert.Equal(t, PhaseLinedUp, f.Phase, "no take-off without a clearance")

	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "25")}, "CYOW", &field{})
	advance(f, 900, func(f *Flight) bool { return DistanceNM(f.State.Position, tukir) < 1 })
	assert.Less(t, DistanceNM(f.State.Position, tukir), 1.5, "flew the SID to TUKIR")
	assert.Greater(t, f.State.AltitudeFt, 9000.0, "climbing to the cleared twelve thousand")

	f.Obey([]contract.Element{contract.FlyHeading(90, contract.TurnEither)}, "CYOW", &field{})
	// Past ten thousand feet and speeding up, so the turn is a wide one.
	advance(f, 180, nil)
	assert.InDelta(t, 77, f.State.HeadingDeg, 0.5, "090 magnetic is 077 true with 13 west")
	f.Obey([]contract.Element{contract.Descend(contract.FeetOf(8000))}, "CYOW", &field{})
	advance(f, 300, nil)
	assert.InDelta(t, 8000, f.State.AltitudeFt, 1)
}

func TestNoLandingClearanceIsAGoAround(t *testing.T) {
	f := Airborne(State{Position: Destination(runway25.Threshold, 70, 6), AltitudeFt: 2300, HeadingDeg: 250, GroundspeedKts: 140}, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I25", Runway: "25"}}, "CYOW", &field{})
	require.Equal(t, PhaseFinal, f.Phase)
	advance(f, 600, func(f *Flight) bool { return f.Phase != PhaseFinal })
	assert.Equal(t, PhaseAirborne, f.Phase, "went around")
	assert.False(t, f.State.OnGround)
	// Off an ILS it flies the published missed approach: on toward TUKIR,
	// climbing to the 3,000 feet it publishes, not the runway heading.
	advance(f, 240, nil)
	assert.InDelta(t, 3000, f.State.AltitudeFt, 50, "the missed approach altitude")
	assert.InDelta(t, BearingDeg(f.State.Position, tukir), f.State.HeadingDeg, 5, "direct TUKIR")
	restored, err := Restore(f.Snapshot(), &field{})
	require.NoError(t, err)
	assert.Equal(t, f.Snapshot(), restored.Snapshot(), "the missed approach survives a handover")

	cleared := Airborne(State{Position: Destination(runway25.Threshold, 70, 6), AltitudeFt: 2300, HeadingDeg: 250, GroundspeedKts: 140}, a320)
	cleared.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I25", Runway: "25"}}, "CYOW", &field{})
	cleared.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedLand, "25")}, "CYOW", &field{})
	advance(cleared, 600, func(f *Flight) bool { return f.Phase != PhaseFinal })
	assert.Equal(t, PhaseRollout, cleared.Phase, "landed")

	advance(cleared, 300, func(f *Flight) bool { return f.Phase == PhaseStopped && f.State.GroundspeedKts < 1 })
	assert.Equal(t, PhaseStopped, cleared.Phase, "off the runway at the exit, and stopped")
	axis := Destination(runway25.Threshold, 250, 3)
	assert.Greater(t, CrossTrackNM(runway25.Threshold, axis, cleared.State.Position)*MetresPerNM, 150.0,
		"turned off to the right and clear of the runway")
}

// An aircraft taken over close in can be cleared to land with no approach
// clearance before it. The landing clearance names a runway to land on, and an
// aircraft with no final yet flies one to it.
func TestALandingClearanceWithNoApproachFliesTheFinal(t *testing.T) {
	f := Airborne(State{Position: Destination(runway25.Threshold, 70, 6), AltitudeFt: 2300, HeadingDeg: 250, GroundspeedKts: 140}, a320)
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedLand, "25")}, "CYOW", &field{})
	require.Equal(t, PhaseFinal, f.Phase, "on the final to the runway it was cleared onto")
	restored, err := Restore(f.Snapshot(), &field{})
	require.NoError(t, err)
	assert.Equal(t, f.Snapshot(), restored.Snapshot(), "the final survives a handover")

	advance(f, 600, func(f *Flight) bool { return f.Phase != PhaseFinal })
	assert.Equal(t, PhaseRollout, f.Phase, "landed, not gone around: the clearance was given")
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseStopped && f.State.GroundspeedKts < 1 })
	axis := Destination(runway25.Threshold, 250, 3)
	assert.Greater(t, CrossTrackNM(runway25.Threshold, axis, f.State.Position)*MetresPerNM, 150.0,
		"off the runway at the exit")
}

// Tower clears an aircraft for take-off at the hold short: it lines up and
// goes, without a line up and wait.
func TestATakeoffClearanceAtTheHoldShortLinesUpAndGoes(t *testing.T) {
	f := Parked(Destination(runway25.Threshold, 340, 0.1), 160, 374, a320)
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "25")}, "CYOW", &field{})
	advance(f, 400, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	assert.Equal(t, PhaseAirborne, f.Phase)
}

// A taxi instruction is the authority to move; it lifts a "hold position" given
// before it.
func TestATaxiClearanceAfterAHoldMoves(t *testing.T) {
	start := At(45.32, -75.66)
	f := Parked(start, 90, 374, a320)
	f.Obey([]contract.Element{contract.Actionless(contract.ElementHoldPosition)}, "CYOW", nil)
	f.Taxi([]Point{start, Destination(start, 90, 0.3)}, nil)
	advance(f, 30, nil)
	assert.Greater(t, DistanceNM(f.State.Position, start)*MetresPerNM, 50.0, "taxiing")
}

// midway is Ottawa with the hold short in the middle of the route, the way
// runway 32 lies across Bravo on the way to 07.
type midway struct{ field }

func (*midway) HoldShort(_ string, route []Point, runways []string) []Point {
	if len(runways) == 0 || len(route) < 3 {
		return nil
	}
	return []Point{route[len(route)/2]}
}

// "Continue taxi" after "hold position" resumes the taxi already given, hold
// shorts included; only a crossing clearance lifts one.
func TestContinueTaxiKeepsTheHoldShortAhead(t *testing.T) {
	start := At(45.32, -75.66)
	route := []geo.Point{Destination(start, 90, 0.2), Destination(start, 90, 0.4), Destination(start, 90, 0.6)}
	hold := route[1]
	f := Parked(start, 90, 374, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementTaxi, Runway: "07", Route: route, HoldShort: []string{"32"}}}, "CYOW", &midway{})
	advance(f, 20, nil)

	f.Obey([]contract.Element{contract.Actionless(contract.ElementHoldPosition)}, "CYOW", &midway{})
	f.Advance(30)
	require.Zero(t, f.State.GroundspeedKts, "holding position behind the traffic")
	require.Greater(t, DistanceNM(f.State.Position, hold)*MetresPerNM, 2*HoldShortStopM, "short of the hold line")

	f.Obey([]contract.Element{contract.Actionless(contract.ElementContinueTaxi)}, "CYOW", &midway{})
	advance(f, 400, func(f *Flight) bool { return f.Holding() || f.Phase == PhaseStopped })
	assert.True(t, f.Holding(), "stopped at the hold short of 32")
	assert.LessOrEqual(t, DistanceNM(f.State.Position, hold)*MetresPerNM, HoldShortStopM)

	f.Obey([]contract.Element{contract.OnRunway(contract.ElementCrossRunway, "32")}, "CYOW", &midway{})
	advance(f, 400, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Less(t, DistanceNM(f.State.Position, route[2])*MetresPerNM, 50.0, "crossed and taxied on")
}

// Told to hold position by an alert, it stands through "contact Tower" and goes on
// again only when Tower clears it across.
func TestAContactDoesNotEndAHoldPosition(t *testing.T) {
	start := At(45.32, -75.66)
	route := []geo.Point{Destination(start, 90, 0.2), Destination(start, 90, 0.4), Destination(start, 90, 0.6)}
	f := Parked(start, 90, 374, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementTaxi, Runway: "07", Route: route, HoldShort: []string{"32"}}}, "CYOW", &midway{})
	advance(f, 20, nil)
	f.Obey([]contract.Element{contract.Actionless(contract.ElementHoldPosition)}, "CYOW", &midway{})
	f.Obey([]contract.Element{contract.Contact("tower", 118300000)}, "CYOW", &midway{})
	f.Advance(30)
	require.Zero(t, f.State.GroundspeedKts)
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementCrossRunway, "32")}, "CYOW", &midway{})
	f.Advance(10)
	assert.Positive(t, f.State.GroundspeedKts)
}
