package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A safety alert's level is for one encounter. The level it replaced is still
// owed, and is given back when the traffic is clear.
func TestTheLevelAnAlertReplacedIsGivenBackWhenTheTrafficHasPassed(t *testing.T) {
	h, alert := alertedAtFL360(t)
	require.Contains(t, alert.Transmission.Text, "traffic alert")
	state := centerState(t, h)
	require.Equal(t, 36000, state.WantedFt)
	require.NotNil(t, state.Assigned)
	resolution := float64(state.Assigned.AltitudeFt)
	require.Less(t, resolution, 36000.0)

	// The aircraft is down at the resolution and the traffic is gone: the
	// encounter closes on one report and the level comes back on the next, once
	// the stop has stood its minute.
	h.Advance(time.Minute)
	_, err := h.World(westbound(resolution)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	cleared, err := h.World(westbound(resolution)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three six zero.", cleared.Transmission.Text)
}

// Controller state carries over from one centre to the next, but the limit on
// traffic advisories does not: a new centre identifying the aircraft starts its
// own count.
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

	// Now in Toronto's airspace, on Toronto's channel.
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

// The encounter is over when the level the aircraft is owed is clear. The
// resolution level is clear by construction, so judging against it would send
// the aircraft back into the traffic.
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

// A stop for traffic stands for a minute, however clear the sky looks after it.
// Two aircraft stopped short of each other each looked clear because of the
// other's stop, and were sent on and stopped again ten times in a minute.
func TestAStopForTrafficIsNotTakenBackOnTheNextReport(t *testing.T) {
	h, _ := alertedAtFL360(t)
	resolution := float64(centerState(t, h).Assigned.AltitudeFt)
	for range 10 {
		h.Advance(4 * time.Second)
		result, err := h.World(westbound(resolution)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission)
	}
	assert.NotEmpty(t, centerState(t, h).AlertedTracks)
}

// alertedAtFL360 is an aircraft that asked for flight level 360, was given it
// and read it back, and was then alerted to traffic closing head-on there. It
// also returns the alert.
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

// Told something about traffic after being handed on, a pilot says it back, and
// it is heard. Ignored, it stayed owed: one pilot read the same level back nine
// times over two minutes before leaving for the new frequency.
func TestAPressedReadbackIsHeardAfterTheHandoff(t *testing.T) {
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	handedToApproach(t, h)
	h.Advance(20 * time.Second).World(participant(near(36, 14000), "conflict", 180, 4, 14000, 0, 300))
	alert, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	require.NoError(t, h.Played(context.Background()))

	key, offered := h.ReadbackKey(context.Background())
	require.True(t, offered)
	_, err = h.Press(context.Background(), key)
	require.NoError(t, err)
	assert.True(t, centerState(t, h).Assigned.ReadBack)
}
