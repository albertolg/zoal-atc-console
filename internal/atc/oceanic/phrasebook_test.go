package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
)

// Configured to vary, a sentence that carries no instruction is said one of the
// ways the phrasebook allows, and the same transmission always the same way.
// Off, which is how every other test here runs, it is said as written.
//
// Nothing a pilot acts on is in the book, so no level, no channel and no fix
// ever comes back differently.
func TestASentenceThatInstructsNothingIsSaidTheWaysTheBookAllows(t *testing.T) {
	allowed := map[string]bool{
		"TEST123, readability five.":           true,
		"TEST123, loud and clear.":             true,
		"TEST123, reading you loud and clear.": true,
	}
	for _, varied := range []bool{false, true} {
		h, err := scenarioFor(oceanic.Dependencies{
			VariedPhrasing: varied, Model: judging("radio_check", 0.95, nil), Airspace: areas(),
		})
		require.NoError(t, err)
		said := map[string]bool{}
		for range 12 {
			result, err := h.Pilot(context.Background(), "gander, how do you read")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			said[result.Transmission.Text] = true
		}
		for text := range said {
			assert.True(t, allowed[text], "%q is not in the book", text)
		}
		if varied {
			assert.Greater(t, len(said), 1, "a varied position says it more than one way")
		} else {
			assert.Equal(t, map[string]bool{"TEST123, readability five.": true}, said)
		}
	}
}

// A level is not in the book, so varying the phrasing does not touch it. The
// words a pilot acts on are said only in the state's own wording.
func TestVariedPhrasingLeavesALevelAlone(t *testing.T) {
	h, err := scenarioFor(oceanic.Dependencies{
		VariedPhrasing: true,
		Model:          judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}),
		Airspace:       areas(),
	})
	require.NoError(t, err)

	issued, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three seven zero.", issued.Transmission.Text)
}
