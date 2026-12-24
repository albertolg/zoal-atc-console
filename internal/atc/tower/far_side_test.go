package tower_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Washington National on 17 December, as X-Plane draws it. Positions are where
// the aircraft were.
var national = map[string][2]float64{
	"juliett line for 15": {38.856109, -77.039617},
	"on 15":               {38.857527, -77.039759},
	// N87ME, 37 metres past 15's centreline, where it stopped for half an hour.
	"stopped on 15": {38.858126, -77.039813},
	// AAL601 behind AAL909: past the pavement and short of the far line.
	"short of the far line": {38.858715, -77.039862},
	"past the far line":     {38.859029, -77.039648},
	"19 line":               {38.859185, -77.039373},
	"on 19":                 {38.859500, -77.038580},
	"kilo line for 15":      {38.857176, -77.040470},
	"elsewhere":             {38.850311, -77.039652},
}

func washingtonTower(t *testing.T, model contract.LanguageModel) (*scenario.Harness, *authority) {
	t.Helper()
	body, err := os.ReadFile("testdata/kdca_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	runways := newAuthority()
	return working(t, "KDCA", "KDCA_TWR", tower.Dependencies{
		Model: model,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
		Runways: runways, Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 190, SpeedKts: 7}),
	}), runways
}

func atNational(where string, knots float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: national[where][0], LongitudeDeg: national[where][1],
		GroundspeedKts: knots, OnGround: true,
	}}
}

func standing(view contract.WorldView, where, callsign string) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "track-" + callsign, Class: contract.TrackParticipant, FlightID: "flight-" + callsign, Callsign: callsign,
		LatitudeDeg: national[where][0], LongitudeDeg: national[where][1],
		OnGround: true, Motion: contract.MotionStopped,
	})
	return view
}

// AAL909 crossed 15 for 19 and stopped at the 19 hold line, 138 metres from
// 15's centreline. Off a runway meant 150, so it was crossing for half an hour
// and never offered "ready for departure" (T61). Now the crossing ends past the
// far hold line and the aircraft is this position's to depart.
func TestACrossingEndsAtTheHoldLineOfAnIntersectingDepartureRunway(t *testing.T) {
	h, runways := washingtonTower(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("15", "19"))
	require.NoError(t, err)
	crossed := checksIn(t, h.World(atNational("juliett line for 15", 0)))
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway one five, hold short of runway one niner.", crossed.Transmission.Text)

	watched := func(where string, knots float64) []contract.CoordinationEffect {
		result, err := h.World(atNational(where, knots)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission, "nothing to say at %s", where)
		return result.Coordination
	}
	watched("on 15", 15)
	assert.Empty(t, watched("short of the far line", 15), "its tail is still inside the line")
	_, held := runways.held("KDCA", "15/33")
	assert.True(t, held)

	sent := watched("past the far line", 12)
	require.Len(t, sent, 1)
	assert.Equal(t, "tower.taxi_complete", sent[0].Kind)
	_, held = runways.held("KDCA", "15/33")
	assert.False(t, held, "15 is free for the next one")
	state := towerState(t, h)
	assert.Nil(t, state.Crossing)
	assert.Equal(t, "19", state.ExpectedRunway)

	ready, err := h.World(atNational("19 line", 0)).Press(context.Background(), "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, ready.Transmission)
	assert.Contains(t, ready.Transmission.Text, "runway one niner")
	assert.Contains(t, ready.Transmission.Text, "cleared for takeoff")
}

// Seen next at the 19 line, with every report in between missed, it is across
// all the same.
func TestACrossingIsOverWhenTheAircraftIsSeenOnTheOtherSide(t *testing.T) {
	h, runways := washingtonTower(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("15", "19"))
	require.NoError(t, err)
	checksIn(t, h.World(atNational("juliett line for 15", 0)))

	_, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, held := runways.held("KDCA", "15/33")
	assert.True(t, held, "still waiting at the near line")

	_, err = h.World(atNational("19 line", 0)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, held = runways.held("KDCA", "15/33")
	assert.False(t, held)
}

// N87ME was cleared across 15 with AAL601 stopped just past the runway, and
// stopped on it (T62). It is held until there is room, and cleared without
// asking again when there is.
func TestACrossingWaitsForRoomOnTheFarSide(t *testing.T) {
	for _, where := range []string{"short of the far line", "past the far line", "19 line"} {
		t.Run(where, func(t *testing.T) {
			h, runways := washingtonTower(t, judging("contact", 0.95, nil))
			_, err := h.Coordination(context.Background(), lentToCross("15", "19"))
			require.NoError(t, err)

			held := checksIn(t, h.World(standing(atNational("juliett line for 15", 0), where, "AAL601")))
			require.NotNil(t, held.Transmission)
			assert.Equal(t, "TEST123, hold short of runway one five, traffic on the far side.", held.Transmission.Text)
			_, taken := runways.held("KDCA", "15/33")
			assert.False(t, taken, "the runway is not taken for it")

			waiting, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			assert.Nil(t, waiting.Transmission)

			cleared, err := h.World(atNational("juliett line for 15", 0)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, cleared.Transmission)
			assert.Contains(t, cleared.Transmission.Text, "cross runway one five")
		})
	}
}

// What is not in the way holds nobody: the next aircraft in the queue on this
// side, one lined up on 19, and one a kilometre off.
func TestTrafficNotOnTheWayAcrossDoesNotHoldACrossing(t *testing.T) {
	for _, where := range []string{"kilo line for 15", "on 19", "elsewhere"} {
		t.Run(where, func(t *testing.T) {
			h, _ := washingtonTower(t, judging("contact", 0.95, nil))
			_, err := h.Coordination(context.Background(), lentToCross("15", "19"))
			require.NoError(t, err)
			crossed := checksIn(t, h.World(standing(atNational("juliett line for 15", 0), where, "SWA1770")))
			require.NotNil(t, crossed.Transmission)
			assert.Contains(t, crossed.Transmission.Text, "cross runway one five")
		})
	}
}

// An aircraft stopped on the runway is the reason it always was.
func TestAnAircraftOnTheRunwayIsStillTrafficOnTheRunway(t *testing.T) {
	h, _ := washingtonTower(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("15", "19"))
	require.NoError(t, err)
	held := checksIn(t, h.World(standing(atNational("juliett line for 15", 0), "stopped on 15", "N87ME")))
	require.NotNil(t, held.Transmission)
	assert.Equal(t, "TEST123, hold short of runway one five, traffic on the runway.", held.Transmission.Text)
}
