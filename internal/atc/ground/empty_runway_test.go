package ground_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "Contact Tower" says that a runway waits for it only where nobody is on the runway or
// about to land on it.
func TestContactTowerSaysWhenAnEmptyRunwayWaitsForIt(t *testing.T) {
	runway := contract.Runway{Ends: []contract.RunwayEnd{
		{LatitudeDeg: 39.000533, LongitudeDeg: -104.005100}, // 07
		{LatitudeDeg: 39.015633, LongitudeDeg: -103.972700}, // 25
	}}
	far, threshold := runway.Ends[0].Position(), runway.Ends[1].Position()
	course := threshold.BearingTo(far)
	middle := threshold.Destination(course, threshold.DistanceNM(far)/2)
	final := threshold.Destination(course+180, 2)
	flying := func(track contract.Track, trackDeg float64) contract.Track {
		track.OnGround, track.Motion, track.GroundTrackDeg, track.GroundspeedKts = false, contract.MotionMoving, trackDeg, 140
		return track
	}
	for name, given := range map[string]struct {
		tracks []contract.Track
		waits  bool
	}{
		"nobody":            {nil, true},
		"one on the runway": {[]contract.Track{stopped("OTHER1", middle.LatitudeDeg, middle.LongitudeDeg, scenarioNow)}, false},
		"one landing": {[]contract.Track{
			flying(stopped("OTHER1", final.LatitudeDeg, final.LongitudeDeg, scenarioNow), course)}, false},
		"one climbing out": {[]contract.Track{
			flying(stopped("OTHER1", final.LatitudeDeg, final.LongitudeDeg, scenarioNow), course+180)}, true},
		"one flying across": {[]contract.Track{
			flying(stopped("OTHER1", final.LatitudeDeg, final.LongitudeDeg, scenarioNow), course+90)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := acrossToTwoFive(t, judgementStub{
				Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"},
			})
			world := at("hold25")
			world.Tracks = given.tracks
			h.World(world)
			_, err := h.Pilot(t.Context(), "holding short runway two five, test one two three")
			require.NoError(t, err)
			sent, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "25"))
			require.NoError(t, err)
			require.NotNil(t, sent.Transmission)
			assert.Equal(t, given.waits, sent.Transmission.RunwayWaits)
		})
	}
}
