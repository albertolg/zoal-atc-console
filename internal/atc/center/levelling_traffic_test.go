package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// c101UnderAAL599 is what C101, level at 7,000 feet, was told at 14:52:39 in kmia/3,
// with AAL599 crossing a mile and a half ahead on its way down at this altitude. Approach
// gave AAL599 this level, zero for none recorded.
func c101UnderAAL599(t *testing.T, aal599Ft float64, recordedFt int) string {
	t.Helper()
	book := newLevelBook()
	if recordedFt > 0 {
		require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
			FlightID: "aal599", AltitudeFt: recordedFt, Role: contract.RoleApproach, Station: "CYOW_APP",
			At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
		}))
	}
	centre := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{"altitude_ft": "7000"}), Levels: book,
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return centre, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(centre)
	own := contract.AircraftState{LatitudeDeg: 26.004212, LongitudeDeg: -80.191364,
		AltitudeFtMSL: 7000, HeadingDeg: 354, GroundspeedKts: 250}
	h.Tune(centreChannel).World(contract.WorldView{Ownship: own})
	_, err = h.Pilot(context.Background(), "center, charlie one zero one, seven thousand")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)

	result, err := h.World(contract.WorldView{Ownship: own, Tracks: []contract.Track{{
		ID: "participant:aal599", FlightID: "aal599", Class: contract.TrackParticipant, AircraftType: "A321",
		LatitudeDeg: 26.017004, LongitudeDeg: -80.155619, AltitudeFtMSL: aal599Ft,
		GroundTrackDeg: 242.6, GroundspeedKts: 237, VerticalSpeedFpm: -1683, Motion: contract.MotionMoving,
	}}}).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

// AAL599 was 95 feet above the 8,000 it had been given, and levelled there. Center took
// it to go on down for two minutes, and sent C101 to 4,000 for it.
func TestTrafficAboutToLevelIsNotTakenToGoOnThroughItsLevel(t *testing.T) {
	for _, feet := range []float64{8095, 8000, 7750} {
		said := c101UnderAAL599(t, feet, 8000)
		assert.NotContains(t, said, "descend", "traffic at %v", feet)
		assert.NotContains(t, said, "traffic alert", "traffic at %v", feet)
	}
}

// Traffic that has gone through its level, or has none recorded, is going on.
func TestTrafficThroughItsLevelOrWithNoneIsTakenToGoOn(t *testing.T) {
	assert.Contains(t, c101UnderAAL599(t, 7650, 8000), "traffic alert", "350 feet through its level")
	assert.Contains(t, c101UnderAAL599(t, 8095, 0), "descend and maintain", "nobody recorded giving it a level")
}

// The same on the way up. In kmia/2 ROU1642 was taken from flight level 360 to 350 for
// AAL1254, 66 feet short of levelling at 340.
func TestTrafficAboutToLevelOffAClimbIsNotTakenToGoOnThroughItsLevel(t *testing.T) {
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "aal1254", AltitudeFt: 34000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	h := separating(t, book)
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, flight level three six zero")
	require.NoError(t, err)

	result, err := h.World(climbing(participant(westbound(36000), "aal1254", 90, 3, 33934, 270, 400))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "flight level three", "it is level at 340, two thousand feet under")
	}
}
