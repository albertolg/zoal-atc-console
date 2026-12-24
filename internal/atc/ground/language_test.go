package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose French is given the taxi route in French, hold short and
// all, and the English every check reads — the readback check above all — is
// unchanged.
func TestTheTaxiRouteIsGivenInThePilotsLanguage(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	h.Speaking(contract.LanguageFrench)

	result, err := h.Pilot(context.Background(), "ottawa ground, test one two three, gate twelve, taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.",
		result.Transmission.Text)
	assert.Equal(t,
		"TEST123, roulez vers piste zéro sept via Charlie, Alpha, maintenez avant la piste zéro sept.",
		result.Transmission.Spoken)
}

// The readback button says the taxi back the way the pilot heard it, and
// sends the English, which is what the readback is checked against.
func TestTheReadbackButtonSaysTheTaxiBackInThePilotsLanguage(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	h.Speaking(contract.LanguageFrench)
	_, err := h.Pilot(context.Background(), "ottawa ground, test one two three, gate twelve, taxi runway zero seven")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()))

	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)
	var found bool
	for _, item := range menu.Items {
		if !item.Readback {
			continue
		}
		found = true
		assert.Contains(t, item.Sentence, "taxi to runway zero seven")
		assert.Contains(t, item.Said, "roulez vers piste zéro sept")
		assert.Contains(t, item.Said, "TEST123")
	}
	assert.True(t, found, "a readback is offered")
}
