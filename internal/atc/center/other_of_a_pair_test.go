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

// aal686 is AAL686 at 16:19:50 in klax/10, climbing to flight level 350 with DAL782 a
// mile behind it and 991 feet above, climbing to 410. Both had left Los Angeles on DOTSS2
// and were worked by one position. This one answers a report with DAL782 there, at a
// height and to a level of its own.
func aal686(t *testing.T, dal782Ft float64, dal782To int) string {
	t.Helper()
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "a-dal782", AltitudeFt: dal782To, Role: contract.RoleCenter, Station: "CZUL_CTR",
		At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	centre := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "13000"}},
			requesting("35000"),
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}},
		}},
		Levels: book,
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return centre, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(centre)
	h.Tune(centreChannel)

	// It is given flight level 350 with nobody near.
	own := contract.AircraftState{LatitudeDeg: 33.643842, LongitudeDeg: -118.284097,
		AltitudeFtMSL: 13000, HeadingDeg: 88.5, GroundspeedKts: 350, VerticalSpeedFpm: 2000}
	h.World(contract.WorldView{Ownship: own})
	for _, said := range []string{"center, one three thousand", "request flight level three five zero",
		"climb and maintain flight level three five zero, test one two three"} {
		_, err = h.Pilot(context.Background(), said)
		require.NoError(t, err)
	}
	require.NotNil(t, centerState(t, h).Assigned)
	require.Equal(t, 35000, centerState(t, h).Assigned.AltitudeFt)

	own.AltitudeFtMSL = 14579
	result, err := h.World(contract.WorldView{Ownship: own, Tracks: []contract.Track{{
		ID: "participant:a-dal782", FlightID: "a-dal782", Class: contract.TrackParticipant, AircraftType: "A359",
		LatitudeDeg: 33.64323, LongitudeDeg: -118.300802, AltitudeFtMSL: dal782Ft,
		GroundTrackDeg: 87.4, GroundspeedKts: 356, VerticalSpeedFpm: 1800, Motion: contract.MotionMoving,
	}}}).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

// Of the two DAL782 was to be moved, being behind, and there was no level for it: every one
// above AAL686 was one AAL686 was about to climb through. Nobody asked AAL686, and they came
// to 827 feet.
func TestTheOtherOfAPairIsMovedWhereTheOneChosenWasNot(t *testing.T) {
	assert.Contains(t, aal686(t, 15570, 41000), "descend and maintain one three thousand")
}

// A pair that is not coming together is left alone, and so is one that only the final
// levels bring together, thousands of feet from here.
func TestTheOtherOfAPairIsNotMovedWithoutALossComing(t *testing.T) {
	assert.NotContains(t, aal686(t, 16700, 41000), "maintain", "2,121 feet apart and climbing together")
	assert.NotContains(t, aal686(t, 24000, 35000), "maintain", "the level is the other one's to give up, minutes from now")
}
