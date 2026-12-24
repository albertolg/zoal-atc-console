package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// oncoming is an aircraft coming the other way beside 08R's final, level.
func oncoming(view contract.WorldView, outboundNM, leftNM, altitudeFt float64) contract.WorldView {
	other := relativeTo(outboundNM, leftNM, trueCourse08R+180, altitudeFt).Ownship
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "modes:088363", Callsign: "MU5470", AircraftType: "A321", Class: contract.TrackParticipant,
		LatitudeDeg: other.LatitudeDeg, LongitudeDeg: other.LongitudeDeg, AltitudeFtMSL: altitudeFt,
		GroundTrackDeg: trueCourse08R + 180, GroundspeedKts: 220, Motion: contract.MotionMoving,
	})
	return view
}

// Into Chengdu AC21, cleared for the ILS 20R and on its intercept heading,
// was projected across the final toward MU5470 coming the other way three
// miles beside it, and told to climb immediately; it joined the localizer
// and passed 3.4 miles apart (A38). Cleared and intercepting, it is predicted
// along the final course.
func TestAClearedAircraftIsPredictedAlongItsFinal(t *testing.T) {
	model := requestingTheILS()
	h := vectoring(t, model, relativeTo(17, -3, 99, 4000))
	cleared, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.Contains(t, cleared.Transmission.Text, "cleared ILS")

	// Just right of final, turning on at thirty degrees toward the left side,
	// with an A321 coming the other way 3.3 miles left of final, 800 feet
	// below and fifteen miles ahead.
	intercepting := oncoming(relativeTo(14, -0.7, trueCourse08R-30, 3000), 0, 3.3, 2200)
	result, err := h.Advance(flown).World(intercepting).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "traffic alert",
			"three miles abeam on its final is separated")
	}

	// A mile beside the final and four hundred feet below, the same aircraft
	// is inside the mile and a half and five hundred feet another aircraft
	// is kept from (7-9-4, A62), and is still worked.
	closing := oncoming(relativeTo(14, -0.7, trueCourse08R-30, 3000), 0, 1.0, 2600)
	alerted, err := h.World(closing).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alerted.Transmission)
	// Fourteen miles and two minutes away it is traffic, called; "traffic
	// alert" is for a loss inside a minute (2-1-6, A62).
	assert.Contains(t, alerted.Transmission.Text, "traffic, one o'clock, one four miles")
	assert.NotContains(t, alerted.Transmission.Text, "traffic alert")
}
