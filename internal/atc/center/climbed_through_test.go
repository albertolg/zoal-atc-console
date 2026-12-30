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

// checkingInUnder is UAL647 at Denver, 30 December 2026, calling Center at twelve
// thousand with FL340 still to come, and the arrival it met.
func checkingInUnder(t *testing.T, arrival contract.Track, arrivalFt int) *scenario.Harness {
	t.Helper()
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: arrival.FlightID, AltitudeFt: arrivalFt, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	centre := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel}
	everywhere := contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
		return centre, true, nil
	})
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: everywhere, Strips: departing(12000, 34000), Levels: book,
	}))
	require.NoError(t, err)
	h.Station(centre)
	h.Tune(centreChannel).World(contract.WorldView{
		Ownship: contract.AircraftState{LatitudeDeg: 39.701455, LongitudeDeg: -104.671894,
			AltitudeFtMSL: 12000, HeadingDeg: 209.3, GroundspeedKts: 336},
		Tracks: []contract.Track{arrival},
	})
	return h
}

// fft2818 is the arrival, at the place and the speed it was recorded with.
func fft2818() contract.Track {
	return contract.Track{
		ID: "participant:fft2818", FlightID: "fft2818", Class: contract.TrackParticipant, AircraftType: "A21N",
		LatitudeDeg: 39.550613, LongitudeDeg: -104.726057, AltitudeFtMSL: 12900,
		GroundTrackDeg: 7.4, GroundspeedKts: 295, Motion: contract.MotionMoving,
	}
}

// Center climbed UAL647 through FFT2818, coming the other way nine miles ahead at
// thirteen thousand: they passed at half a mile and 340 feet. The climb is owed
// until the arrival is by.
func TestAnAircraftIsNotClimbedThroughTheLevelOfTrafficItMeets(t *testing.T) {
	h := checkingInUnder(t, fft2818(), 13000)

	result, err := h.Pilot(context.Background(), "center, united six forty seven, one two thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.NotContains(t, result.Transmission.Text, "climb and maintain")
	assert.Equal(t, 34000, centerState(t, h).WantedFt, "owed, and given once the arrival is by")

	// The two have passed, and are nine miles apart going away.
	passed := contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: 39.55, LongitudeDeg: -104.76,
		AltitudeFtMSL: 12000, HeadingDeg: 200, GroundspeedKts: 336}}
	arrival := fft2818()
	arrival.LatitudeDeg, arrival.LongitudeDeg, arrival.AltitudeFtMSL = 39.70, -104.70, 13000
	passed.Tracks = []contract.Track{arrival}
	climbed, err := h.World(passed).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, climbed.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three four zero.", climbed.Transmission.Text)
}
