package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// denverFor is Ground at the whole of Denver for one flight, with the runway in use read
// afresh each time and the pavement shared with the others.
func denverFor(t *testing.T, callsign, destination string, inUse *string, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": destination}), Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: *inUse}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
		// As the FAA publishes them (internal/aircraft/faa_acd.tsv).
		Sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
			size, known := map[string]contract.AircraftSize{
				"A20N": {WingspanFt: 117.5, LengthFt: 123.3}, "B738": {WingspanFt: 117.4, LengthFt: 129.5},
				"E75L": {WingspanFt: 101.7, LengthFt: 106}, "CRJ7": {WingspanFt: 76.3, LengthFt: 106.6},
			}[designator]
			return size, known
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: callsign, Callsign: callsign})
	return h.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel}).Tune(groundChannel)
}

// standing is an aircraft standing still at a place, pointing this way.
func standing(latitudeDeg, longitudeDeg, headingDeg float64, tracks ...contract.Track) contract.WorldView {
	view := standingAt(latitudeDeg, longitudeDeg)
	view.Ownship.HeadingDeg, view.Tracks = headingDeg, tracks
	return view
}

func stopped(callsign string, latitudeDeg, longitudeDeg float64, seen time.Time) contract.Track {
	return contract.Track{
		ID: callsign, FlightID: callsign, Callsign: callsign, AircraftType: "B738", Actor: contract.ActorAircraft,
		LatitudeDeg: latitudeDeg, LongitudeDeg: longitudeDeg, OnGround: true, Motion: contract.MotionStopped, ObservedAt: seen,
	}
}

// holds reports a flight holding this segment, taxied this way.
func holds(t *testing.T, zones *authority, flightID, from, to string) bool {
	t.Helper()
	held, err := zones.Held(t.Context(), "KDEN", flightID)
	require.NoError(t, err)
	want := contract.Segment("KDEN", flightID, from, to)
	return slices.ContainsFunc(held, func(zone contract.SurfaceZone) bool {
		return zone.Key() == want.Key() && zone.Movement == want.Movement
	})
}

// At a simulated Denver UAL2806 stood in line for 34R, on Foxtrot, when the field turned to
// 25. Its new taxi could not go, for UAL2381 stood on it, so nothing was said and it kept
// the taxi it had. But trying gave back its pavement, on every report from then on. Twelve
// minutes later UAL652 was sent south to 25 over the same piece, and then eight more. Nobody
// could go either way for the two hours the flight still lasted. These are their positions.
func TestARunwayChangeThatCannotGoKeepsThePavement(t *testing.T) {
	zones, inUse := newAuthority(), "34R"
	h := denverFor(t, "UAL2806", "runway 34R", &inUse, zones)
	taxi := issuedTaxi(t, h, standing(39.860146, -104.679400, 270))
	require.Contains(t, taxi.Path, "n402")
	require.True(t, holds(t, zones, "UAL2806", "n597", "n402"))

	inUse = "25"
	for step := range 5 {
		h.Advance(time.Minute)
		seen := scenarioNow.Add(time.Duration(step+1) * time.Minute)
		_, err := h.World(standing(39.860183, -104.681728, 310, stopped("UAL2381", 39.859601, -104.681967, seen))).
			WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	require.Equal(t, "34R", groundState(t, h).Taxi.Destination, "the change could not go")
	assert.True(t, holds(t, zones, "UAL2806", "n597", "n402"), "and it is still on its old route")

	other := denverFor(t, "UAL652", "runway 25", &inUse, zones)
	_, err := other.World(standing(39.861967, -104.672360, 217)).Pilot(t.Context(), "Ground, request taxi")
	require.NoError(t, err)
	if given := groundState(t, other).Taxi; given != nil {
		at := slices.Index(given.Path, "n402")
		assert.False(t, at >= 0 && slices.Index(given.Path, "n597") == at+1, "nobody is sent against it: %v", given.Path)
	}
}

// UAL1521 asked for 34L at minute 32 and was held for others' pavement. The field turned to
// 25 at 59, and a minute later Ground sent it to 34L, which was shut. Four others were sent
// to 34L or 34R the same way. A runway that was not the one in use is the pilot's own choice.
func TestAHeldTaxiFollowsARunwayChange(t *testing.T) {
	for name, test := range map[string]struct{ asked, given, said string }{
		"the runway in use":   {"runway 34L", "25", "runway change, taxi to runway two five"},
		"one the pilot chose": {"runway 35L", "35L", "taxi to runway three five left"},
	} {
		t.Run(name, func(t *testing.T) {
			zones, inUse := newAuthority(), "34L"
			against := contract.Segment("KDEN", "coming", "j148", "j152")
			against.Purpose, against.Until = "taxi", scenarioNow.Add(time.Hour)
			zones.give(against)
			h := denverFor(t, "UAL1521", test.asked, &inUse, zones)
			here := standing(39.864735, -104.671984, 270.5)
			held, err := h.World(here).Pilot(t.Context(), "Ground, request taxi")
			require.NoError(t, err)
			require.NotNil(t, held.Transmission)
			require.Contains(t, held.Transmission.Text, "hold position")

			inUse = "25"
			h.Advance(10 * time.Second)
			require.NoError(t, zones.Release(t.Context(), "KDEN", "coming"))
			sent, err := h.World(here).WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, sent.Transmission)
			assert.Contains(t, sent.Transmission.Text, test.said)
			assert.Equal(t, test.given, groundState(t, h).Taxi.Destination)
		})
	}
}
