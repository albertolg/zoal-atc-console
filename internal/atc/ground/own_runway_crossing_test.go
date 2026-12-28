package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// denverTo35L is Ground at the whole of Denver, departing 35L, with SWA1471 on Mike where it
// was when the field turned round. The pilot says what these judge.
func denverTo35L(t *testing.T, zones contract.SurfaceZones, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "35L"}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: "SWA1471", Callsign: "SWA1471"})
	return h.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel}).Tune(groundChannel)
}

// offered is the runway and purpose Ground is offering the aircraft to Tower for.
func offered(t *testing.T, h *scenario.Harness) [2]string {
	t.Helper()
	state := groundState(t, h)
	return [2]string{state.OfferedToTower, state.OfferedPurpose}
}

// At a simulated Denver the field turned round to 35L with SWA1471, SWA874, SWA1603 and
// FFT3219 northbound on Mike. Their way back to the end of 35L went round its north end,
// over it on Echo Alpha and down Mike. Ground handed each to Tower for departure at Echo
// Alpha, and they crossed with no clearance to. These are SWA1471's positions.
func TestADepartureThatCrossesItsOwnRunwayIsLentForTheCrossingFirst(t *testing.T) {
	h := denverTo35L(t, newAuthority(), judging("taxi_request", 0.95, map[string]string{"destination": "runway 35L"}))
	start := standingAt(39.834667, -104.662622)
	start.Ownship.HeadingDeg = 1
	taxi := issuedTaxi(t, h, start)
	require.Equal(t, "n211", taxi.DestinationNode)
	east, west := slices.Index(taxi.Path, "n254"), slices.Index(taxi.Path, "n213")
	require.Positive(t, east, "%v", taxi.Path)
	require.Greater(t, west, east)
	assert.Equal(t, "35L", taxi.HoldShort)
	assert.Equal(t, "n254", taxi.HoldLine, "it stops where it goes over the runway")
	assert.Equal(t, "n254", taxi.ReservedTo, "and holds nothing past there")

	_, err := h.Pilot(t.Context(), "Hold short of 35L, SWA1471")
	require.NoError(t, err)

	report(t, h, standingAt(39.832252, -104.659249))
	assert.Equal(t, [2]string{"35L", "crossing"}, offered(t, h))
	sent, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "35L"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	state := groundState(t, h)
	assert.Equal(t, "35L", state.AwayAtTower, "lent")
	assert.False(t, state.HandedToTower, "and not given")

	h.World(standingAt(39.83227, -104.66185))
	back, err := h.Coordination(t.Context(), *towerSays("tower.handoff", "35L"))
	require.NoError(t, err)
	require.NotNil(t, back.Transmission)
	assert.Contains(t, back.Transmission.Text, "hold short")
	state = groundState(t, h)
	assert.Empty(t, state.AwayAtTower)
	assert.Equal(t, "n211", state.Taxi.HoldLine)

	assert.Empty(t, report(t, h, standingAt(39.83227, -104.66185)), "not offered at the line it came off over")
	assert.Empty(t, groundState(t, h).AlertedRunway, "nor told to stop")

	report(t, h, standingAt(39.82932, -104.66195))
	assert.Equal(t, [2]string{"35L", "departure"}, offered(t, h))
	sent, err = h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "35L"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.True(t, groundState(t, h).HandedToTower, "and given to Tower for the take-off")
}

// The pilot saying it is holding short is taken the same way as being seen there.
func TestReportingHoldingShortOfItsOwnRunwayAtTheCrossingIsNotReadyToDepart(t *testing.T) {
	h := denverTo35L(t, newAuthority(), &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 35L"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "35L"}},
	}})
	start := standingAt(39.834667, -104.662622)
	start.Ownship.HeadingDeg = 1
	issuedTaxi(t, h, start)
	_, err := h.World(standingAt(39.832252, -104.659249)).Pilot(t.Context(), "Holding short 35L")
	require.NoError(t, err)
	assert.Equal(t, [2]string{"35L", "crossing"}, offered(t, h))
}

// An intersection departure at the same line ends there, so it is ready to depart.
func TestAnIntersectionDepartureAtThatLineIsStillGivenForDeparture(t *testing.T) {
	h := denverTo35L(t, newAuthority(), judging("taxi_request", 0.95,
		map[string]string{"destination": "runway 35L at EA"}))
	start := standingAt(39.834667, -104.662622)
	start.Ownship.HeadingDeg = 1
	taxi := issuedTaxi(t, h, start)
	require.Equal(t, "n254", taxi.DestinationNode, "%v", taxi.Path)
	_, err := h.Pilot(t.Context(), "Hold short of 35L, SWA1471")
	require.NoError(t, err)
	report(t, h, standingAt(39.832252, -104.659249))
	assert.Equal(t, [2]string{"35L", "departure"}, offered(t, h))
}
