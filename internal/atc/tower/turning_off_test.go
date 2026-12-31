package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// leaving25 is turningOff25 headed straight away from the runway.
func leaving25(designator string, side float64) contract.WorldView {
	view := turningOff25(designator, side)
	view.Ownship.HeadingDeg = awayFrom25()
	return view
}

// SWA3428 and AAL2762 were sent around at Denver with the one ahead 60 metres off the
// centreline and still turning off.
func TestAnArrivalPastTheRunwayEdgeGivesTheRunwayBack(t *testing.T) {
	h := rollingOutBeside(t, 600, 440, readbackVerdict{})
	reportAfter(t, h.World(rolling(1100, 50)), time.Second)
	reportAfter(t, h.World(leaving25("B738", 35)), 5*time.Second)
	require.NotEmpty(t, towerState(t, h).HoldsPavement, "its tail is over the edge")

	assert.Nil(t, reportAfter(t, h.World(leaving25("B738", 60)), 2*time.Second).Transmission, "it is not at the line yet")
	assert.Empty(t, towerState(t, h).HoldsPavement)
	assert.Nil(t, reportAfter(t, h.World(leaving25("B738", 90)), 2*time.Second).Transmission)

	sent := reportAfter(t, h.World(leaving25("B738", 105)), 2*time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Ground")
	assert.Nil(t, reportAfter(t, h.World(leaving25("B738", 120)), 2*time.Second).Transmission, "once")
}

func TestAnArrivalThatMayNotGetPastTheLineKeepsTheRunway(t *testing.T) {
	behind := leaving25("B738", 60)
	ahead := besideRunway25(1200, 140)
	behind = stoppedAt(behind, [2]float64{ahead.LatitudeDeg, ahead.LongitudeDeg}, "JZA123")
	for name, view := range map[string]contract.WorldView{
		"another just past the line": behind,
		"along the runway":           turningOff25("B738", 60),
		"back to the runway":         leaving25("B738", -60),
		"a type unknown":             leaving25("", 60),
	} {
		t.Run(name, func(t *testing.T) {
			h := rollingOutBeside(t, 600, 440, readbackVerdict{})
			reportAfter(t, h.World(rolling(1100, 50)), time.Second)
			reportAfter(t, h.World(view), 5*time.Second)
			require.NotEmpty(t, towerState(t, h).HoldsPavement)
			reportAfter(t, h.World(leaving25("B738", 60)), 5*time.Second)
			assert.Empty(t, towerState(t, h).HoldsPavement, "nothing is in the way now")
		})
	}
}

// behindOneTurningOff is an arrival told to continue behind JZA123, at a field with a hold
// line 80 metres beside 25.
func behindOneTurningOff(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	surface, line := cyow(), besideRunway25(500, 80)
	surface.Nodes = append(surface.Nodes, contract.SurfaceNode{
		ID: "line", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: line.LatitudeDeg, LongitudeDeg: line.LongitudeDeg,
	})
	runways := newAuthority()
	runways.givenTo("JZA123", "07/25", "arrival")
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("inbound_report", 0.95, map[string]string{"runway": "25", "position": "final", "request": "full_stop"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
		Runways:  runways, Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Sizes: contract.AircraftSizesFunc(func(context.Context, string) (contract.AircraftSize, bool) {
			return contract.AircraftSize{LengthFt: 129.5}, true
		}),
	})
	said, err := h.World(aloneOn25(5)).Pilot(t.Context(), "five mile final runway two five")
	require.NoError(t, err)
	require.Contains(t, said.Transmission.Text, "continue")
	return h, runways
}

func TestAnArrivalIsClearedBehindOneThatIsClearOfTheRunway(t *testing.T) {
	h, runways := behindOneTurningOff(t)
	require.NoError(t, runways.Release(t.Context(), "CYOW", "07/25", "JZA123"))
	cleared := reportAfter(t, h.World(with(aloneOn25(0.95), 60, 15, awayFrom25())), time.Second)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared to land")
}

func TestAnArrivalWaitsToThreeQuartersOfAMileForOneThatWillBeClearInTime(t *testing.T) {
	for name, c := range map[string]struct {
		kts, course float64
		waits       bool
	}{
		"turning off":               {15, awayFrom25(), true},
		"turning too gently":        {8, awayFrom25() + 78, false},
		"still rolling down it":     {15, course25, false},
		"stopped with its tail on":  {0, awayFrom25(), false},
		"turning back over the end": {15, awayFrom25() + 180, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := behindOneTurningOff(t)
			view := with(aloneOn25(0.95), 30, c.kts, c.course)
			at := reportAfter(t, h.World(view), time.Second)
			if !c.waits {
				require.NotNil(t, at.Transmission)
				assert.Contains(t, at.Transmission.Text, "go around, traffic on the runway")
				return
			}
			assert.Nil(t, at.Transmission)
			sent := reportAfter(t, h.World(with(aloneOn25(0.7), 30, c.kts, c.course)), time.Second)
			require.NotNil(t, sent.Transmission)
			assert.Contains(t, sent.Transmission.Text, "go around, traffic on the runway")
		})
	}
}

func TestAClearedArrivalWaitsAsLongForOneTurningOff(t *testing.T) {
	h, runways := behindOneTurningOff(t)
	require.NoError(t, runways.Release(t.Context(), "CYOW", "07/25", "JZA123"))
	require.NotNil(t, reportAfter(t, h.World(aloneOn25(3)), time.Second).Transmission)
	assert.Nil(t, reportAfter(t, h.World(with(aloneOn25(0.95), 30, 15, awayFrom25())), time.Second).Transmission)
	sent := reportAfter(t, h.World(with(aloneOn25(0.7), 30, 15, awayFrom25())), time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "go around")
}
