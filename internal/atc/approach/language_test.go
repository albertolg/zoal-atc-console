package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose Spanish is cleared for the visual in Spanish, and the
// English every check reads is unchanged.
func TestTheVisualIsClearedInThePilotsLanguage(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	h.Speaking(contract.LanguageSpanish)

	result, err := h.Pilot(context.Background(), "we have the field in sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared visual approach runway two five.", result.Transmission.Text)
	assert.Equal(t, "TEST123, autorizado aproximación visual pista dos cinco.", result.Transmission.Spoken)
}
