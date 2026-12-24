package redis_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// westbound is a reporter heading 270 and saying so, at a place and a time.
func westbound(at time.Time, latitude, longitude float64, onGround bool) surveillance.Report {
	return surveillance.Report{FacilityID: "N42W080", Participant: surveillance.Participant{
		FlightID: "ACA252", LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: 3000,
		GroundTrackDeg: 270, GroundspeedKts: 250, OnGround: onGround, ObservedAt: at,
	}}
}

// Every aircraft on the picture used to carry its heading as its track, because
// the client sends no track, and every role projecting another aircraft along it
// projected it where its nose pointed rather than where the wind took it
// (#1116). A radar's track is where the aircraft went between sweeps: one
// heading west and drifting south is tracking south of west.
func TestAnAirborneReportersTrackIsWhereItWent(t *testing.T) {
	store := worldStore(t)
	start := time.Now().UTC().Truncate(time.Millisecond)
	west, south := 250.0/3600, 30.0/3600
	latitude, longitude := 43.6, -79.6
	var last time.Time
	for second := range 10 {
		last = start.Add(time.Duration(second) * time.Second)
		_, recorded, err := store.Record(t.Context(), westbound(last,
			latitude-south*float64(second)/60, longitude-west*float64(second)/(60*math.Cos(latitude*math.Pi/180)), false),
			time.Minute)
		require.NoError(t, err)
		require.True(t, recorded)
		participants, err := store.Participants(t.Context(), "N42W080", last, time.Minute)
		require.NoError(t, err)
		require.Len(t, participants, 1, "the track is kept beside the report, not as a reporter")
		if second < 4 {
			assert.InDelta(t, 270, participants[0].GroundTrackDeg, 1e-9, "the heading until a sweep has passed")
			continue
		}
		assert.InDelta(t, 270-math.Atan2(30, 250)*180/math.Pi, participants[0].GroundTrackDeg, 0.5)
	}
}

// On the surface the heading is the track, and it is there at once: Tower reads
// which way an aircraft holding on the runway points before it has moved.
func TestOnTheGroundTheHeadingIsTheTrack(t *testing.T) {
	store := worldStore(t)
	start := time.Now().UTC().Truncate(time.Millisecond)
	for second := range 6 {
		_, _, err := store.Record(t.Context(), westbound(start.Add(time.Duration(second)*time.Second),
			43.6-float64(second)*0.0002, -79.6, true), time.Minute)
		require.NoError(t, err)
	}
	participants, err := store.Participants(t.Context(), "N42W080", start.Add(6*time.Second), time.Minute)
	require.NoError(t, err)
	require.Len(t, participants, 1)
	assert.InDelta(t, 270, participants[0].GroundTrackDeg, 1e-9)
}

// After a gap the radar's last track is not the aircraft's, and the heading
// stands until the next sweep.
func TestAReporterBackFromAGapHasItsHeadingUntilTheNextSweep(t *testing.T) {
	store := worldStore(t)
	start := time.Now().UTC().Truncate(time.Millisecond)
	_, _, err := store.Record(t.Context(), westbound(start, 43.6, -79.6, false), time.Minute)
	require.NoError(t, err)
	_, _, err = store.Record(t.Context(), westbound(start.Add(5*time.Second), 43.59, -79.6, false), time.Minute)
	require.NoError(t, err)
	participants, err := store.Participants(t.Context(), "N42W080", start.Add(5*time.Second), time.Minute)
	require.NoError(t, err)
	require.Len(t, participants, 1)
	require.InDelta(t, 180, participants[0].GroundTrackDeg, 0.5, "moving south")

	back := start.Add(50 * time.Second)
	_, _, err = store.Record(t.Context(), westbound(back, 43.5, -79.6, false), time.Minute)
	require.NoError(t, err)
	participants, err = store.Participants(t.Context(), "N42W080", back, time.Minute)
	require.NoError(t, err)
	require.Len(t, participants, 1)
	assert.InDelta(t, 270, participants[0].GroundTrackDeg, 1e-9)
}

// A reporter that coasts out takes its track with it.
func TestACoastedReporterLeavesNoTrackBehind(t *testing.T) {
	store := worldStore(t)
	start := time.Now().UTC().Truncate(time.Millisecond)
	_, _, err := store.Record(t.Context(), westbound(start, 43.6, -79.6, false), time.Minute)
	require.NoError(t, err)
	participants, err := store.Participants(t.Context(), "N42W080", start.Add(2*time.Minute), time.Minute)
	require.NoError(t, err)
	assert.Empty(t, participants)
	_, _, err = store.Record(t.Context(), westbound(start.Add(2*time.Minute), 43.0, -79.6, false), time.Minute)
	require.NoError(t, err)
	participants, err = store.Participants(t.Context(), "N42W080", start.Add(2*time.Minute), time.Minute)
	require.NoError(t, err)
	require.Len(t, participants, 1)
	assert.InDelta(t, 270, participants[0].GroundTrackDeg, 1e-9, "no track across the time it was gone")
}
