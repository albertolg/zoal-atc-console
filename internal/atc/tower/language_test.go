package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose Spanish is cleared for takeoff in Spanish, wind and all,
// and the English every check reads is unchanged.
func TestTakeoffIsClearedInThePilotsLanguage(t *testing.T) {
	h := departingWith(t, "", fixOff(60))
	h.World(holdingAs("A321"))
	h.Speaking(contract.LanguageSpanish)

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared for takeoff.",
		result.Transmission.Text)
	assert.Equal(t, "TEST123, pista dos cinco, viento dos cinco cero a ocho, autorizado a despegar.",
		result.Transmission.Spoken)
}

// Italian is ENAC's phraseology, which speaks to the crew in the plural.
func TestTakeoffIsClearedInItalian(t *testing.T) {
	h := departingWith(t, "", fixOff(60))
	h.World(holdingAs("A321"))
	h.Speaking(contract.LanguageItalian)

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared for takeoff.",
		result.Transmission.Text)
	assert.Equal(t, "TEST123, pista due cinque, vento due cinque zero gradi otto, autorizzati al decollo.",
		result.Transmission.Spoken)
}
