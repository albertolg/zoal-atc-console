package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose French is refused a wrong-direction level and given the
// right one in French, and the English every check reads is unchanged.
func TestAWrongDirectionLevelIsRefusedInThePilotsLanguage(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "34000"},
	})
	h.Speaking(contract.LanguageFrench)

	result, err := h.Pilot(context.Background(), "request flight level three four zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable flight level three four zero, wrong direction altitude, "+
		"climb and maintain flight level three three zero.", result.Transmission.Text)
	assert.Equal(t, "TEST123, impossible niveau trois quatre zéro, niveau de sens contraire, "+
		"montez et maintenez niveau trois trois zéro.", result.Transmission.Spoken)
}
