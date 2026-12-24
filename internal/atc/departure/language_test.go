package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose French is identified in French, with the same position,
// and the English every check reads is unchanged.
func TestCheckInIsIdentifiedInThePilotsLanguage(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{
		"passing_altitude_ft": "2000", "altitude_ft": "5000",
	}))
	h.World(out(4, 45, 2500))
	h.Speaking(contract.LanguageFrench)

	result, err := h.Pilot(context.Background(), "ottawa departure, passing two thousand for five thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact, four miles northeast of Ottawa.", result.Transmission.Text)
	assert.Equal(t, "TEST123, contact radar, à quatre nautiques au nord-est de Ottawa.", result.Transmission.Spoken)
}
