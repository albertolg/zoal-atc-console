package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Radar contact is said once. Replaying CYYZ-CYUL, Montreal Center answered
// "Montreal Centre, AC21 with you" with "radar contact" three times in a
// minute, and Toronto said it again five minutes after it first had.
func TestCheckingInAgainIsNotIdentifiedAgain(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95})

	again, err := h.Pilot(context.Background(), "montreal center, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.NotContains(t, again.Transmission.Text, "radar contact")
	assert.Equal(t, "TEST123, roger.", again.Transmission.Text)
	assert.True(t, centerState(t, h).Identified)
}

// Once per centre, not once per flight. Every centre a flight crosses shares
// one state, and the next one along still says radar contact when the aircraft
// checks in with it.
func TestTheNextCentreStillIdentifiesTheAircraft(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95})
	h.World(flying(-81, 23000, 270))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Center")

	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000,
	})
	h.Tune(133400000)
	result, err := h.Pilot(context.Background(), "toronto center, test one two three, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.Equal(t, "CZYZ_CTR", centerState(t, h).IdentifiedBy)
}
