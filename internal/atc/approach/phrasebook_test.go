package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
)

// Configured to vary, a sentence that carries no instruction is said the ways
// the phrasebook allows, one per transmission. Off, which is how every other
// test here runs, it is said as written.
func TestARadioCheckIsAnsweredTheWaysThePhrasebookAllows(t *testing.T) {
	allowed := map[string]bool{
		"TEST123, readability five.":           true,
		"TEST123, loud and clear.":             true,
		"TEST123, reading you loud and clear.": true,
	}
	for _, varied := range []bool{false, true} {
		h := working(t, approach.Dependencies{
			VariedPhrasing: varied, Model: judging("radio_check", 0.95, nil), Airports: airports(), Stations: stations(), Weather: vfr(),
		})
		said := map[string]bool{}
		for range 12 {
			result, err := h.Pilot(context.Background(), "approach, how do you read")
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
