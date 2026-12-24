package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "New flight" is a different journey, and a clearance from the last one is
// not this one's.
func TestANewFlightForgetsTheLastOne(t *testing.T) {
	h, _, _ := clearedForTakeoff(t)
	require.NotNil(t, towerState(t, h).Clearance)

	ended, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Nil(t, ended.Transmission)
	assert.Equal(t, "tower_flight_session_ended", ended.NoActionReason)
	assert.Nil(t, towerState(t, h).Clearance)
}

// A crossing is Tower working the aircraft again, whatever it handed off
// before. Out of Ottawa, a hand-back to Ground recorded from the last flight
// made "cross runway three two" end with the runway given back and nothing
// said; the same happens to a second crossing in one flight.
func TestASecondCrossingIsHandedBackToGroundToo(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.95, nil))
	cross := func() {
		t.Helper()
		_, err := h.Coordination(context.Background(), lentToCross("07", "14"))
		require.NoError(t, err)
		checksIn(t, h)
		_, err = h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		vacated, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		require.NotNil(t, vacated.Transmission, "handed back to Ground")
		assert.Contains(t, vacated.Transmission.Text, "contact Ground")
	}
	cross()
	require.Equal(t, string(contract.RoleGround), towerState(t, h).HandedTo)
	cross()
}

// As activation delivers it: no facility and no frequency. The runway the
// flight was cleared onto goes back at the airport Tower's record is about,
// rather than lapsing minutes later (#1085).
func TestAnEndedSessionGivesItsRunwayBack(t *testing.T) {
	h, runways, _ := clearedForTakeoff(t)
	_, held := runways.held("CYOW", "07/25")
	require.True(t, held)

	ended, err := h.SessionEnded(context.Background(), "ai_console_stopping")
	require.NoError(t, err)
	assert.Equal(t, "tower_flight_session_ended", ended.Outcome.NoActionReason)
	_, held = runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is free for the next aircraft")
}
