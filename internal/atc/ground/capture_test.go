package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestGroundDoesNotCreateAuthorityFromUnreadableCapture(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.98,
		map[string]string{"destination": "runway 07"}))
	h.World(at("gate12")).Heard(0.2)

	result, err := h.Pilot(context.Background(), "...taxi...zero...seven...")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "unreadable")
	assert.Nil(t, groundState(t, h).Taxi)
}

func TestGroundStillAnswersAnEmergencyOnPoorAudio(t *testing.T) {
	h := complexGround(t, judging("distress", 0.98,
		map[string]string{"problem": "fire"}))
	h.Heard(0.2)

	result, err := h.Pilot(context.Background(), "...mayday...fire...")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
}

func TestGroundRadioCheckOnlyClaimsWhatCaptureSupports(t *testing.T) {
	h := complexGround(t, judging("radio_check", 0.98, nil))
	h.Heard(0.2)

	result, err := h.Pilot(context.Background(), "radio check")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, you are unreadable.", result.Transmission.Text)
}
