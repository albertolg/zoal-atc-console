package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose Spanish hears the position report acknowledged in Spanish,
// while the English text that every check reads is unchanged.
func TestAPositionReportIsAcknowledgedInThePilotsLanguage(t *testing.T) {
	h := working(t, judging("position_report", 0.95, map[string]string{
		"altitude_ft": "35000", "next_fix": "DOGAL",
	}))
	h.Speaking(contract.LanguageSpanish)

	result, err := h.Pilot(context.Background(), "gander, flight level three five zero, next DOGAL")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, position report received, report DOGAL.", result.Transmission.Text)
	assert.Equal(t, "TEST123, recibido, notificación de posición recibida, notifique DOGAL.",
		result.Transmission.Spoken)
	assert.Equal(t, contract.LanguageSpanish, result.Transmission.Language)
}
