package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UAL1047 was cleared for the approach from its arrival at 15,285 ft, 19 miles of track
// from the final approach fix, and crossed the runway at 10,000. The others cleared there
// were at 12,000 or below, and landed.
func TestAnArrivalTooHighForTheApproachIsNotClearedFromItsRoute(t *testing.T) {
	for name, c := range map[string]struct {
		altitudeFt float64
		cleared    bool
	}{"UAL1047": {15285, false}, "as high as any other": {12000, true}, "at the level it is joined at": {9000, true}} {
		t.Run(name, func(t *testing.T) {
			a := denver35R(39.4514, -104.6135, c.altitudeFt, 312.7, 250)
			a.told(Assignment{AltitudeFt: int(c.altitudeFt)})
			field, issue := a.m.field(t.Context(), a.input)
			require.Empty(t, issue)
			procedure := field.Approaches("35R")[0]
			f, drawn := a.m.finalFor(t.Context(), a.input, "35R", procedure)
			require.True(t, drawn)
			_, joins := a.m.joinsFromArrival(t.Context(), a.input, field, "35R", procedure, "CLASH5")
			require.True(t, joins, "it is on its arrival")
			rec := &recorder{}
			outcome, _, err := a.m.vectorToFinal(t.Context(), rec, a.state, a.input, f, procedure, "35R", nil, false)
			require.NoError(t, err)
			text := ""
			if outcome.Transmission != nil {
				text = outcome.Transmission.Text
			}
			if c.cleared {
				assert.Contains(t, text, "until PURRL, cleared ILS runway three five right approach")
				return
			}
			assert.NotContains(t, text, "cleared ILS")
			assert.NotEmpty(t, text, "it is vectored, and comes down on the way")
		})
	}
}
