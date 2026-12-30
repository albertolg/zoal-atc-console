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

// rollingOutBeside is an arrival on the ground on 25, landed at a field with a parallel
// this far to its side whose hold line is gap metres past the one of 25.
func rollingOutBeside(t *testing.T, side, gap float64, verdict readbackVerdict) *scenario.Harness {
	t.Helper()
	surface := cyow()
	ident := func(along, off float64) contract.RunwayEnd {
		at := besideRunway25(along, off)
		return contract.RunwayEnd{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
	}
	near, far := ident(0, side), ident(2000, side)
	near.Ident, far.Ident = "25R", "07L"
	surface.Runways = append(surface.Runways, contract.Runway{Ends: []contract.RunwayEnd{near, far}})
	for i, line := range []struct {
		runway string
		off    float64
	}{{"25", 80}, {"25R", 80 + gap}} {
		at := besideRunway25(1200, line.off)
		surface.Nodes = append(surface.Nodes, contract.SurfaceNode{ID: []string{"own", "other"}[i], Kind: contract.SurfaceRunwayHold,
			Runway: line.runway, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg})
	}
	model := &speaking{readback: verdict, turns: []judgementStub{
		{Intent: "inbound_report", Confidence: 0.95, Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"}},
		{Intent: "readback", Confidence: 0.95}, {Intent: "readback", Confidence: 0.95},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Runways: newAuthority(), Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
		Weather:  reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
			feet, known := map[string]float64{"B738": 129.5, "B77W": 242.3}[designator]
			return contract.AircraftSize{LengthFt: feet}, known
		}),
	})
	h.World(at("fivemile25", false))
	_, err := h.Pilot(t.Context(), "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Clearance)
	return h
}

// rolling is the arrival this far down 25, straight down the middle.
func rolling(along, kts float64) contract.WorldView {
	own := besideRunway25(along, 0)
	own.HeadingDeg, own.GroundTrackDeg, own.GroundspeedKts = course25, course25, kts
	return contract.WorldView{Ownship: own}
}

// ENY3453 and SKW5434 landed at Northwest Arkansas and were over the hold line of the
// parallel before anybody had said anything about it.
func TestAnArrivalIsToldToHoldShortOfTheRunwayBesideItsOwn(t *testing.T) {
	h := rollingOutBeside(t, 180, 22, readbackVerdict{Verdict: "correct", Confidence: 0.95})
	_, err := h.Pilot(t.Context(), "cleared to land runway two five, test one two three")
	require.NoError(t, err)
	assert.Nil(t, reportAfter(t, h.World(rolling(400, 120)), time.Second).Transmission, "not just after touchdown")

	said := reportAfter(t, h.World(rolling(900, 50)), 10*time.Second)
	require.NotNil(t, said.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five right.", said.Transmission.Text)
	assert.Nil(t, reportAfter(t, h.World(rolling(950, 40)), 2*time.Second).Transmission, "once")

	back, err := h.Pilot(t.Context(), "hold short runway two five right, test one two three")
	require.NoError(t, err)
	assert.Nil(t, back.Transmission)
	assert.Equal(t, "tower_hold_short_beside_read_back", back.NoActionReason)
}

func TestAHoldShortThatNeverPlayedIsSaidAgain(t *testing.T) {
	h := rollingOutBeside(t, 180, 22, readbackVerdict{})
	reportAfter(t, h.World(rolling(400, 120)), time.Second)
	said := reportAfter(t, h.World(rolling(900, 50)), 10*time.Second)
	require.NotNil(t, said.Transmission)
	dropped(t, h, said.Transmission.ID)
	again := reportAfter(t, h.World(rolling(1000, 40)), 2*time.Second)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "hold short of runway two five right")
}

func TestAnArrivalWithRoomBetweenTheRunwaysIsToldNothing(t *testing.T) {
	h := rollingOutBeside(t, 400, 240, readbackVerdict{})
	reportAfter(t, h.World(rolling(400, 120)), time.Second)
	assert.Nil(t, reportAfter(t, h.World(rolling(900, 50)), 10*time.Second).Transmission)
}

// The readback of a hold short is asked for when it does not come, once, and not of a
// pilot who is already on the way to Ground.
func TestTheReadbackOfTheHoldShortBesideIsAskedForOnce(t *testing.T) {
	h := rollingOutBeside(t, 180, 22, readbackVerdict{Verdict: "correct", Confidence: 0.95})
	_, err := h.Pilot(t.Context(), "cleared to land runway two five, test one two three")
	require.NoError(t, err)
	reportAfter(t, h.World(rolling(400, 120)), time.Second)
	said := reportAfter(t, h.World(rolling(900, 50)), 10*time.Second)
	require.NotNil(t, said.Transmission)
	delivered(t, h, said.Transmission.ID, true)
	assert.Nil(t, reportAfter(t, h.World(rolling(950, 40)), 4*time.Second).Transmission, "time to answer")
	asked := reportAfter(t, h.World(rolling(1000, 30)), 5*time.Second)
	require.NotNil(t, asked.Transmission)
	assert.Equal(t, "TEST123, verify readback. hold short of runway two five right.", asked.Transmission.Text)
	assert.Nil(t, reportAfter(t, h.World(rolling(1020, 20)), 20*time.Second).Transmission, "once")
}
