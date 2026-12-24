package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A handoff said again is decided again, from where the aircraft is and how
// high. Off Vancouver, Center sent ACA252 to Boundary Bay Departure at 5,000
// feet and, called again at 16,000, sent it to a terminal controller a second
// time.
func TestAHandoffSaidAgainIsDecidedFromWhereTheAircraftIsNow(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "20000"}})
	handed, err := h.World(flying(-74, 9000, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Ottawa Terminal")

	h.Advance(flown)
	h.World(flying(-82, 20000, 270))
	result, err := h.Pilot(context.Background(), "montreal center, test one two three, flight level two zero zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
}

// Still in the sky it was handed for, the handoff is the same one.
func TestAHandoffSaidAgainInTheSameSkyIsTheSame(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "8000"}})
	handed, err := h.World(flying(-74, 9000, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)

	h.World(flying(-74, 8000, 90))
	result, err := h.Pilot(context.Background(), "montreal center, test one two three, eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, handed.Transmission.Text, result.Transmission.Text)
}

// A handoff to a terminal whose sky is far behind is over. Off Vancouver,
// ACA252 checked in with Center at FL344 three hundred miles out and was told
// to contact Boundary Bay Departure, the handoff Center had made at 5,000 feet
// thirty-five minutes before.
func TestAHandoffToATerminalLongBehindIsOver(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "30000"}})
	handed, err := h.World(flying(-74, 9000, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Ottawa Terminal")

	h.Advance(flown)
	h.World(flying(-74, 30000, 90))
	result, err := h.Pilot(context.Background(), "montreal center, test one two three, flight level three zero zero")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, centerState(t, h).HandedTo)
}
