package flight_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// headingWest is an aircraft heading 270 and reporting it, wherever the wind
// carries it.
func headingWest(at time.Time, latitude, longitude float64) flight.Observation {
	return flight.Observation{
		FlightID: "ACA252", Callsign: "ACA252", ObservedAt: at, ActiveFrequencyHz: groundChannel,
		Ownship: contract.AircraftState{
			LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: 3000,
			GroundspeedKts: 250, HeadingDeg: 270,
		},
	}
}

// Into Toronto on 26 November ACA252's downwind ran two miles inside where it
// was planned, and Approach, which reads the heading, had no way to see the
// aircraft going anywhere but where its nose pointed (#1052). A radar sees the
// track: where the aircraft is against where it was a sweep ago (#1112). An
// aircraft heading west and drifting south has a track south of west.
func TestTheGroundTrackIsWhereTheAircraftWentNotWhereItPointed(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	start := time.Now()
	// 250 knots west and 30 south, a second at a time.
	west, south := 250.0/3600, 30.0/3600
	latitude, longitude := 43.6, -79.6
	for second := range 10 {
		require.NoError(t, projected.Observe(t.Context(), headingWest(start.Add(time.Duration(second)*time.Second),
			latitude-south*float64(second)/60, longitude-west*float64(second)/(60*math.Cos(latitude*math.Pi/180)))))
		record, found, err := flights.Get(t.Context(), "ACA252")
		require.NoError(t, err)
		require.True(t, found)
		if second < 4 {
			assert.False(t, record.Ownship.GroundTrackKnown, "no sweep yet at %ds", second)
			continue
		}
		require.True(t, record.Ownship.GroundTrackKnown, "a sweep at %ds", second)
		assert.InDelta(t, 270-math.Atan2(30, 250)*180/math.Pi, record.Ownship.GroundTrackDeg, 0.5)
		assert.InDelta(t, 270, record.Ownship.HeadingDeg, 1e-9)
	}
}

// After a gap the last track is not the aircraft's: a pilot back from a pause
// has none until the next sweep.
func TestAGapLosesTheTrack(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	start := time.Now()
	require.NoError(t, projected.Observe(t.Context(), headingWest(start, 43.6, -79.6)))
	require.NoError(t, projected.Observe(t.Context(), headingWest(start.Add(5*time.Second), 43.6, -79.61)))
	record, _, err := flights.Get(t.Context(), "ACA252")
	require.NoError(t, err)
	require.True(t, record.Ownship.GroundTrackKnown)

	require.NoError(t, projected.Observe(t.Context(), headingWest(start.Add(2*time.Minute), 43.6, -79.9)))
	record, _, err = flights.Get(t.Context(), "ACA252")
	require.NoError(t, err)
	assert.False(t, record.Ownship.GroundTrackKnown)
}

// An aircraft standing still is going nowhere, whatever way it faces.
func TestAnAircraftStandingStillHasNoTrack(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	start := time.Now()
	for second := range 6 {
		require.NoError(t, projected.Observe(t.Context(), headingWest(start.Add(time.Duration(second)*time.Second), 43.6, -79.6)))
	}
	record, _, err := flights.Get(t.Context(), "ACA252")
	require.NoError(t, err)
	assert.False(t, record.Ownship.GroundTrackKnown)
}
