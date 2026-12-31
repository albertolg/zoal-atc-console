package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// finalTo08R is an arrival this many miles from Miami's 08R.
func finalTo08R(miles float64) contract.WorldView {
	const course = 87.3
	threshold := geo.At(25.8007005, -80.3014304)
	at := threshold.Destination(course+180, miles)
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: 320 * miles,
		HeadingDeg: course, GroundTrackDeg: course, GroundspeedKts: 142, VerticalSpeedFpm: -750,
	}}
}

// landedOn08R gives the runway to an arrival that is still leaving it.
func landedOn08R(t *testing.T) *authority {
	t.Helper()
	runways := newAuthority()
	_, taken, err := runways.Hold(t.Context(), contract.RunwayHold{
		Facility: "KMIA", Runway: "8R/26L", FlightID: "ARR1", Purpose: "arrival", Until: noon.Add(time.Hour)})
	require.NoError(t, err)
	require.True(t, taken)
	return runways
}

func vacates(t *testing.T, runways *authority, flight string) {
	t.Helper()
	require.NoError(t, runways.Release(t.Context(), "KMIA", "8R/26L", flight))
}

// callsInbound is the next arrival, calling this far out after so long.
func callsInbound(t *testing.T, runways *authority, miles float64, after time.Duration) (*scenario.Harness, string) {
	t.Helper()
	h := miamiTower(t, runways, "ARR2", "inbound_report").World(finalTo08R(miles))
	h.Advance(after)
	result, err := h.Pilot(t.Context(), "miami tower, on final, runway eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

// AAL1313 had all it needed to cross Denver's 35L but the runway, and lost it twice to an
// arrival cleared to land five miles out as the one before it vacated.
func TestACrossingThatIsReadyGoesBeforeAnArrivalFiveMilesOut(t *testing.T) {
	runways := landedOn08R(t)
	crosser := refusedFor(t, runways, "CROSS1", seenFrom(inTheLine), 10*time.Second)
	arrival, said := callsInbound(t, runways, 5.5, 10*time.Second)
	assert.Contains(t, said, "continue")

	vacates(t, runways, "ARR1")
	waits := reportAfter(t, arrival.World(finalTo08R(5.3)), 5*time.Second)
	assert.Nil(t, waits.Transmission)
	assert.Equal(t, "tower_continuing_arrival_crossing_goes_first", waits.NoActionReason)

	given := reportAfter(t, crosser, 5*time.Second)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "cross runway zero eight right")
	_, ready := runways.held("KMIA crossing ready", "8R/26L")
	assert.False(t, ready)

	vacates(t, runways, "CROSS1")
	cleared := reportAfter(t, arrival.World(finalTo08R(4.5)), 5*time.Second)
	require.NotNil(t, cleared.Transmission, "without calling again")
	assert.Contains(t, cleared.Transmission.Text, "cleared to land")
}

func TestAnArrivalDoesNotWaitLongForACrossing(t *testing.T) {
	t.Run("four miles out it is cleared", func(t *testing.T) {
		runways := landedOn08R(t)
		refusedFor(t, runways, "CROSS1", seenFrom(inTheLine), 10*time.Second)
		vacates(t, runways, "ARR1")
		_, said := callsInbound(t, runways, 3.9, 10*time.Second)
		assert.Contains(t, said, "cleared to land")
	})
	t.Run("the crossing stopped reporting", func(t *testing.T) {
		runways := landedOn08R(t)
		refusedFor(t, runways, "CROSS1", seenFrom(inTheLine), 10*time.Second)
		vacates(t, runways, "ARR1")
		_, said := callsInbound(t, runways, 5.5, 30*time.Second)
		assert.Contains(t, said, "cleared to land")
	})
}

func TestACrossingWithMoreToWaitForIsNotReady(t *testing.T) {
	for name, view := range map[string]contract.WorldView{
		"a departure on the runway": on08R(inTheLine, 100),
		"behind another":            seenFrom(eny3640, n74vz),
	} {
		t.Run(name, func(t *testing.T) {
			runways := landedOn08R(t)
			refusedFor(t, runways, "CROSS1", view, 10*time.Second)
			_, ready := runways.held("KMIA crossing ready", "8R/26L")
			assert.False(t, ready)
		})
	}
}

// Ground answers in seconds where the way beyond is free. Where it is not, the arrivals do
// not wait for it.
func TestACrossingAskingForTheWayBeyondIsReadyForTwentySeconds(t *testing.T) {
	runways := landedOn08R(t)
	h := miamiTower(t, runways, "CROSS1", "crossing_request")
	lent := lentToCross("8R", "gate")
	lent.FromStation = "KMIA_GND"
	_, err := h.Coordination(t.Context(), lent)
	require.NoError(t, err)
	require.Contains(t, checksIn(t, h.World(seenFrom(inTheLine))).Transmission.Text, "hold short")
	keepsReporting(t, h, time.Minute)
	require.NotNil(t, towerState(t, h).Crossing.Way, "it has given the way beyond back")

	vacates(t, runways, "ARR1")
	keepsReporting(t, h, 20*time.Second)
	_, ready := runways.held("KMIA crossing ready", "8R/26L")
	assert.True(t, ready)
	keepsReporting(t, h, 10*time.Second)
	_, ready = runways.held("KMIA crossing ready", "8R/26L")
	assert.False(t, ready)
}

func TestAnArrivalInAnEmergencyDoesNotWaitForACrossing(t *testing.T) {
	runways := landedOn08R(t)
	refusedFor(t, runways, "CROSS1", seenFrom(inTheLine), 10*time.Second)
	vacates(t, runways, "ARR1")
	h := working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "distress", Confidence: 0.95, Slots: map[string]string{"problem": "medical"}},
			{Intent: "inbound_report", Confidence: 0.95, Slots: map[string]string{"runway": "8R"}},
		}},
		Runways: runways, Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return linesFor08R(), true, nil
		}),
	}).Flight(contract.FlightView{ID: "ARR2", Callsign: "ARR2"}).Tune(towerChannel)
	h.Advance(10 * time.Second)
	_, err := h.World(finalTo08R(5.5)).Pilot(t.Context(), "mayday")
	require.NoError(t, err)
	result, err := h.Pilot(t.Context(), "on final, runway eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared to land")
}
