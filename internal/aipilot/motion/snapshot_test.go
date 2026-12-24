package motion

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// twin is the flight as another console would fly it on: snapshotted, through
// JSON, and restored.
func twin(t *testing.T, f *Flight) *Flight {
	t.Helper()
	body, err := json.Marshal(f.Snapshot())
	require.NoError(t, err)
	var s Snapshot
	require.NoError(t, json.Unmarshal(body, &s))
	restored, err := Restore(s, &field{})
	require.NoError(t, err)
	return restored
}

// fliesOnTheSame advances a flight and its twin side by side and asserts they
// never part, then does the same with an instruction given to both.
func fliesOnTheSame(t *testing.T, f *Flight, seconds int, then []contract.Element) {
	t.Helper()
	g := twin(t, f)
	for i := range seconds {
		f.Advance(1)
		g.Advance(1)
		require.Equal(t, f.State, g.State, "second %d", i)
		require.Equal(t, f.Phase, g.Phase, "second %d", i)
		if i == seconds/2 && then != nil {
			f.Obey(then, "CYOW", &field{})
			g.Obey(then, "CYOW", &field{})
		}
	}
}

func TestATaxiHeldShortFliesOnTheSame(t *testing.T) {
	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)
	f := Parked(stand, 160, 374, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementTaxi, Runway: "25", Route: []geo.Point{hold}, HoldShort: []string{"25"}}}, "CYOW", &field{})
	advance(f, 400, func(f *Flight) bool { return f.Holding() })
	require.True(t, f.Holding())
	// Released after the snapshot: the twin's steerer must be its own taxi.
	fliesOnTheSame(t, f, 120, []contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "25")})
	assert.NotEqual(t, PhaseTaxiing, f.Phase)
}

func TestATaxiMidwayFliesOnTheSame(t *testing.T) {
	start := At(45.32, -75.66)
	f := Parked(start, 90, 374, a320)
	f.Taxi([]Point{start, Destination(start, 90, 0.3), Destination(Destination(start, 90, 0.3), 180, 0.3)}, nil)
	advance(f, 40, nil)
	fliesOnTheSame(t, f, 200, []contract.Element{contract.Actionless(contract.ElementHoldPosition)})
}

func TestAPushbackFliesOnTheSame(t *testing.T) {
	start := At(45.32, -75.66)
	f := Parked(start, 0, 374, a320)
	f.Pushback([]Point{start, Destination(start, 180, 0.05), Destination(Destination(start, 180, 0.05), 270, 0.05)}, 90)
	advance(f, 20, nil)
	require.Equal(t, PhasePushback, f.Phase)
	fliesOnTheSame(t, f, 200, nil)
}

func TestADepartureOnItsSIDFliesOnTheSame(t *testing.T) {
	f := Parked(Destination(runway25.Threshold, 340, 0.1), 160, 374, a320)
	twelve := contract.FeetOf(12000)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedAsFiled, Fix: "CYYZ", Procedure: "OTWA1", Altitude: &twelve}}, "CYOW", &field{})
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "25")}, "CYOW", &field{})
	advance(f, 90, nil)
	fliesOnTheSame(t, f, 300, []contract.Element{contract.Descend(contract.FeetOf(8000))})
}

func TestADirectWithLegsBehindItFliesOnTheSame(t *testing.T) {
	f := Airborne(State{Position: At(45.6, -75.9), AltitudeFt: 9000, HeadingDeg: 200, GroundspeedKts: 280}, a320)
	f.Fly([]Leg{
		{Path: "TF", Fix: tukir, HasFix: true},
		{Path: "HM", Fix: tukir, HasFix: true, CourseDeg: 90},
	})
	advance(f, 60, nil)
	fliesOnTheSame(t, f, 600, nil)
}

func TestAFinalAndItsExitFlyOnTheSame(t *testing.T) {
	f := Airborne(State{Position: Destination(runway25.Threshold, 70, 6), AltitudeFt: 2300, HeadingDeg: 250, GroundspeedKts: 140}, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I25", Runway: "25"}}, "CYOW", &field{})
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedLand, "25")}, "CYOW", &field{})
	advance(f, 30, nil)
	g := twin(t, f)
	for i := range 600 {
		f.Advance(1)
		g.Advance(1)
		require.Equal(t, f.State, g.State, "second %d", i)
	}
	assert.Equal(t, PhaseStopped, g.Phase, "landed, rolled out and turned off at the exit")
}

func TestAnUnknownSteererIsRefused(t *testing.T) {
	_, err := Restore(Snapshot{Phase: PhaseAirborne, Steerer: &SteererSnapshot{Kind: "spiral"}}, nil)
	assert.Error(t, err)
}
