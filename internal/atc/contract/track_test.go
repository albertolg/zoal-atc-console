package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The zero value of every evidence field is the cautious one, because a track
// written without these fields decodes to it.
func TestATrackWithNoEvidenceClaimsNothing(t *testing.T) {
	var track contract.Track
	now := time.Now()

	assert.False(t, track.Observed(), "a track with no observation time does not claim one")
	assert.Zero(t, track.Age(now), "and reports no age rather than a confident zero")
	assert.False(t, track.Fresh(now, time.Minute), "unknown age is never recent age")
	assert.False(t, track.Identified(), "and an unidentified return is not an aircraft")
	assert.Equal(t, contract.MotionUnknown, track.Motion)
	assert.Equal(t, contract.SourceUnrecorded, track.Source)
	assert.Equal(t, contract.AccuracyUnknown, track.Accuracy)
	assert.Equal(t, contract.ActorUnknown, track.Actor)
}

func TestAgeAndFreshnessReadTheTracksOwnObservationTime(t *testing.T) {
	now := time.Now()
	track := contract.Track{ObservedAt: now.Add(-90 * time.Second)}

	assert.True(t, track.Observed())
	assert.Equal(t, 90*time.Second, track.Age(now))
	assert.True(t, track.Fresh(now, 2*time.Minute))
	assert.False(t, track.Fresh(now, time.Minute))
	// Clocks on different consoles disagree, and a time in the future must not
	// give a negative age.
	assert.Zero(t, (&contract.Track{ObservedAt: now.Add(time.Minute)}).Age(now))
}

func TestOnlyReportedAndCorrelatedIdentitiesAreIdentified(t *testing.T) {
	for identification, identified := range map[contract.TrackIdentification]bool{
		contract.IdentificationNone:       false,
		contract.IdentificationReported:   true,
		contract.IdentificationCorrelated: true,
		// The identity it carries may belong to the other candidate.
		contract.IdentificationAmbiguous: false,
	} {
		assert.Equal(t, identified, (&contract.Track{Identification: identification}).Identified(),
			"identification %q", identification)
	}
}

func TestStoppedAndMovingAreDecidedByAMeasuredSpeed(t *testing.T) {
	assert.Equal(t, contract.MotionStopped, contract.MotionOf(0))
	assert.Equal(t, contract.MotionStopped, contract.MotionOf(0.4), "sensor jitter is not taxiing")
	assert.Equal(t, contract.MotionMoving, contract.MotionOf(4),
		"an aircraft creeping toward a hold line is moving")
}
