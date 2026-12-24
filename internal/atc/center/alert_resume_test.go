package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A safety alert's level is for one encounter. Once the traffic had passed
// nobody gave back the level the aircraft had, and the pilot sat at the
// resolution until they asked. The level it replaced is owed, and given back
// when the traffic is clear.
func TestTheLevelAnAlertReplacedIsGivenBackWhenTheTrafficHasPassed(t *testing.T) {
	h, alert := alertedAtFL360(t)
	require.Contains(t, alert.Transmission.Text, "traffic alert")
	state := centerState(t, h)
	require.Equal(t, 36000, state.WantedFt)
	require.NotNil(t, state.Assigned)
	resolution := float64(state.Assigned.AltitudeFt)
	require.Less(t, resolution, 36000.0)

	// Down at the resolution, the traffic gone: the encounter closes on one
	// report and the level comes back on the next.
	_, err := h.World(westbound(resolution)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	cleared, err := h.World(westbound(resolution)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three six zero.", cleared.Transmission.Text)
}

// The record carries on from one centre to the next, and so did the count of
// traffic advisories: after the third on a trip no centre called traffic again.
// A new centre identifying the aircraft is a new controller with its own.
func TestANewCentreCallsTrafficAfterThePreviousOneUsedItsAdvisories(t *testing.T) {
	h := separating(t, newLevelBook(), judgementStub{Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"altitude_ft": "36000"}})
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, test one two three, flight level three six zero")
	require.NoError(t, err)
	for _, id := range []string{"a", "b", "c"} {
		_, err = h.World(participant(westbound(36000), id, 300, 6, 37000, 270, 400)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	require.EqualValues(t, 3, centerState(t, h).TrafficCalled)

	// Into Toronto's sky, on Toronto's channel.
	toronto := flying(-81, 36000, 270)
	toronto.Ownship.GroundspeedKts = 400
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000})
	h.Tune(133400000).World(toronto)
	_, err = h.Pilot(context.Background(), "toronto center, test one two three, flight level three six zero")
	require.NoError(t, err)
	called, err := h.World(participant(toronto, "d", 300, 6, 37000, 270, 400)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, called.Transmission)
	assert.Contains(t, called.Transmission.Text, "traffic")
}

// Into Miami a replay climbed AC21 to FL360 for an A320 and five seconds later
// sent it back down through it: the encounter was judged over against the
// resolution, which is clear by construction. It is over when the level the
// aircraft is owed is clear, and until then that level is not given back.
func TestTheLevelIsNotGivenBackWhileTheTrafficIsStillThere(t *testing.T) {
	h, _ := alertedAtFL360(t)
	resolution := float64(centerState(t, h).Assigned.AltitudeFt)

	for i := range 3 {
		still, err := h.World(participant(westbound(resolution), "oncoming", 270, 10-float64(i), 36000, 90, 450)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if still.Transmission != nil {
			assert.NotContains(t, still.Transmission.Text, "climb and maintain", "the traffic is still there")
		}
	}
	assert.NotEmpty(t, centerState(t, h).AlertedTracks)
}

// alertedAtFL360 is an aircraft that asked for flight level 360, was given it
// and read it back, and was then alerted to traffic closing head-on there; and
// the alert.
func alertedAtFL360(t *testing.T) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	h := separating(t, newLevelBook(), requesting("36000"), judgementStub{Intent: "readback", Confidence: 0.95})
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three six zero")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request flight level three six zero")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "flight level three six zero, delta one fourteen")
	require.NoError(t, err)

	alert, err := h.World(participant(westbound(36000), "oncoming", 270, 12, 36000, 90, 450)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	return h, alert
}
