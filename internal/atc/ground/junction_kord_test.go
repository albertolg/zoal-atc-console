package ground_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareYankee is Ground at O'Hare for one aircraft, without the pavement that the routes of that
// evening did not use and this diagram prefers.
func ohareYankee(t *testing.T, zones contract.SurfaceZones, callsign, runway string) *scenario.Harness {
	t.Helper()
	surface, unused := ohare(t), []string{"n319", "n4", "n243", "n235"}
	surface.Edges = slices.DeleteFunc(surface.Edges, func(edge contract.SurfaceEdge) bool {
		return slices.Contains(unused, edge.From) || slices.Contains(unused, edge.To)
	})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": "runway " + runway}), Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
		// As the FAA publishes them (internal/aircraft/faa_acd.tsv).
		Sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
			size, known := map[string]contract.AircraftSize{
				"A319": {WingspanFt: 117.5, LengthFt: 111}, "CRJ7": {WingspanFt: 76.3, LengthFt: 106.6},
			}[designator]
			return size, known
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: callsign, Callsign: callsign})
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// boundForYankee is AAL873 on Golf Golf and GJS4613 on November at a simulated O'Hare, with the
// taxis they were given. AAL873 was told to give way to DAL2251 where the two join, and DAL2251
// was long through. They stopped 35 and 33 metres short, and 42 departures stood behind them for
// two and a half hours.
func boundForYankee(t *testing.T) (american, lindbergh *bound) {
	t.Helper()
	zones := newAuthority()
	for _, zone := range contract.ZonesAlong("KORD", "DAL2251", "taxi", scenarioNow.Add(time.Hour), []string{"n273", "n272", "n321", "n248", "n244", "n245", "n246", "n688", "n700", "n702", "n706"}) {
		zones.give(zone)
	}
	reported := func(callsign, kind string, latitudeDeg, longitudeDeg float64) contract.Track {
		track := stopped(callsign, latitudeDeg, longitudeDeg, scenarioNow)
		track.AircraftType, track.Identification = kind, contract.IdentificationReported
		return track
	}
	american = &bound{callsign: "AAL873", kind: "A319", h: ohareYankee(t, zones, "AAL873", "28R")}
	lindbergh = &bound{callsign: "GJS4613", kind: "CRJ7", h: ohareYankee(t, zones, "GJS4613", "22L")}
	first := issuedTaxi(t, american.h, standing(41.977854, -87.894332, 180, reported("DAL2251", "BCS3", 41.972616, -87.897431)))
	require.Contains(t, first.Phrase.Text, "give way to the BCS3")
	second := issuedTaxi(t, lindbergh.h, standing(41.973098, -87.901881, 180,
		reported("DAL2251", "BCS3", 41.972045, -87.89682), reported("AAL873", "A319", 41.977854, -87.894332)))
	require.Contains(t, second.Phrase.Text, "follow the BCS3")
	require.NoError(t, zones.Release(t.Context(), "KORD", "DAL2251"))
	heard(t, american.h, first.ID)
	heard(t, lindbergh.h, second.ID)
	american.flight = motion.Parked(geo.At(41.971271, -87.890704), 178, 14, motion.Performance{})
	lindbergh.flight = motion.Parked(geo.At(41.970347, -87.893895), 126, 14, motion.Performance{})
	american.flight.Taxi(first.Taxi.Route, nil)
	american.flight.GiveWay(*first.Taxi.GiveWayAt)
	lindbergh.flight.Taxi(second.Taxi.Route, nil)
	american.flight.State.GroundspeedKts, lindbergh.flight.State.GroundspeedKts = 15, 15
	return american, lindbergh
}

// AAL873 was told to hold 117 metres before the junction. It was too late for it to stop with
// room for the other, and it would have been through 14 seconds before.
func TestOneTooNearToStopGoesFirstThoughItGivesWay(t *testing.T) {
	american, lindbergh := boundForYankee(t)
	nearest := taxiOn(t, 6, nobody, american, lindbergh)
	for _, words := range american.words {
		assert.NotContains(t, words, "hold position")
	}
	junction := geo.At(41.970217, -87.890666)
	for _, b := range []*bound{american, lindbergh} {
		assert.Greater(t, junction.SurfaceMeters(b.flight.State.Position), 300.0, "%s is through: %v", b.callsign, b.words)
	}
	assert.Greater(t, nearest, 50.0)
}

// Where they stood GJS4613 had room to pass the nose of AAL873: 18.1 metres, and half its own
// wing and the FAA's clearance are 17.7. It had been told to wait for 0.6 metres more.
func TestOneLockedAtAJunctionGoesPastTheNoseOfTheOther(t *testing.T) {
	american, lindbergh := boundForYankee(t)
	american.stopsAt(41.970532, -87.890677, 178)
	lindbergh.stopsAt(41.970214, -87.891068, 90)
	standAt(t, 5, american, lindbergh)
	require.Len(t, lindbergh.words, 2, "%v", lindbergh.words)
	assert.Contains(t, lindbergh.words[1], "continue taxi")
	assert.Len(t, american.words, 1, "%v", american.words)
	assert.Equal(t, []string{"AAL873"}, groundState(t, lindbergh.h).Passes)
}
