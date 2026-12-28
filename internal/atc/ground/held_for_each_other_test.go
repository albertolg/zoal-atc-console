package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// denverArrival is Ground at the whole of Denver with one aircraft off 34L on Delta,
// asking to taxi to its gate.
func denverArrival(t *testing.T, zones contract.SurfaceZones, callsign, gate string) *scenario.Harness {
	t.Helper()
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": gate}), Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "34L"}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: callsign, Callsign: callsign})
	h.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// At a simulated Denver SWA189 stood on Delta 42 metres in front of VOI760, both
// facing south, with more than a kilometre clear ahead. The charted place nearest to SWA189
// is behind it, beside VOI760, so each was held for the other, for the 13 minutes left,
// and 34L was shut behind them. These are the positions at minute 167.
func TestOfTwoHeldForEachOtherTheOneInFrontGoes(t *testing.T) {
	swa189 := parked{"SWA189", 39.873030, -104.694224, 179}
	voi760 := parked{"VOI760", 39.873405, -104.694252, 163}
	swa1241 := parked{"SWA1241", 39.875333, -104.694184, 184}
	// view is what one of them sees of the others.
	view := func(at time.Time, own parked, others ...parked) contract.WorldView {
		world := standingAt(own.lat, own.lon)
		world.Ownship.HeadingDeg = own.faces
		for _, other := range others {
			world.Tracks = append(world.Tracks, contract.Track{
				ID: other.callsign, FlightID: other.callsign, Callsign: other.callsign, AircraftType: "B738",
				Class: contract.TrackParticipant, Actor: contract.ActorAircraft, Identification: contract.IdentificationReported,
				Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise, ObservedAt: at,
				LatitudeDeg: other.lat, LongitudeDeg: other.lon, GroundTrackDeg: other.faces, OnGround: true, Motion: contract.MotionStopped,
			})
		}
		return world
	}
	zones := newAuthority()
	for _, zone := range contract.ZonesAlong("KDEN", "SWA1241", "taxi", time.Time{}, []string{"n176", "n9", "n177", "n178", "n65", "n181", "n161"}) {
		zones.give(zone)
	}

	behind := denverArrival(t, zones, "VOI760", "Gate C28")
	heldAt(t, behind, view(scenarioNow, voi760, swa189, swa1241))

	backing := swa189
	backing.faces = 350
	heldAt(t, denverArrival(t, newAuthority(), "SWA189", "Gate C27"), view(scenarioNow, backing, voi760, swa1241))

	front := denverArrival(t, zones, "SWA189", "Gate C27")
	issued, err := front.World(view(scenarioNow, swa189, voi760, swa1241)).Pilot(t.Context(), "Ground, request taxi to the gate")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	assert.Contains(t, issued.Transmission.Text, "SWA189, taxi to Gate C27 via Delta, Delta five")
	assert.NotContains(t, issued.Transmission.Text, "follow")
	assert.NotContains(t, issued.Transmission.Text, "give way")

	// The one behind follows it, unasked.
	behind.Advance(4 * time.Second)
	next, err := behind.World(view(scenarioNow.Add(4*time.Second), voi760, swa189, swa1241)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, next.Transmission)
	assert.Contains(t, next.Transmission.Text, "VOI760, taxi to Gate C28 via Delta, Delta five")
	assert.Contains(t, next.Transmission.Text, "follow the B738")
}
