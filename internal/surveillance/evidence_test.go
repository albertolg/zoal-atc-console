package surveillance_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

func TestAParticipantCarriesTheEvidenceOfItsOwnReport(t *testing.T) {
	now := time.Now()
	tracks := surveillance.Tracks([]surveillance.Participant{{
		FlightID: "flight-a", Callsign: "ACA123", AircraftType: "B738",
		LatitudeDeg: 43.67, LongitudeDeg: -79.63, GroundspeedKts: 12,
		GroundTrackDeg: 270, OnGround: true, ObservedAt: now,
	}})

	require.Len(t, tracks, 1)
	track := tracks[0].Track
	assert.Equal(t, "participant:flight-a", track.ID)
	assert.Equal(t, contract.SourceReported, track.Source, "the aircraft said this about itself")
	assert.Equal(t, contract.AccuracyPrecise, track.Accuracy, "over its own link")
	assert.Equal(t, contract.IdentificationReported, track.Identification)
	assert.True(t, track.Identified())
	assert.Equal(t, contract.ActorAircraft, track.Actor)
	assert.Equal(t, contract.MotionMoving, track.Motion)
	assert.Equal(t, 270.0, track.GroundTrackDeg)
	assert.True(t, track.OnGround, "weight on wheels reaches the controller")
	assert.Equal(t, now, track.ObservedAt)
}

// An AI aircraft is on the picture exactly as a real pilot is: from what it
// does, marked simulated and nothing else.
func TestAnAIAircraftIsOneMoreParticipant(t *testing.T) {
	tracks := surveillance.Tracks([]surveillance.Participant{
		{FlightID: "real", ObservedAt: time.Now()},
		{FlightID: "ai:tt:1:1", ObservedAt: time.Now(), Stale: true},
	})
	require.Len(t, tracks, 2)
	assert.Equal(t, "participant:ai:tt:1:1", tracks[0].ID, "in ID order")
	assert.True(t, tracks[0].Simulated)
	assert.Equal(t, contract.TrackStaleParticipant, tracks[0].Class, "gone quiet, not gone")
	assert.False(t, tracks[1].Simulated)
	assert.Equal(t, contract.TrackParticipant, tracks[1].Class)
}
