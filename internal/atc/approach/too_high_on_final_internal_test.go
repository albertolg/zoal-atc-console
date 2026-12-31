package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UAL631 was on the final of 35R at Denver, nine miles out, when a traffic alert took it back up
// to 10,000 feet. It was cleared for the approach again at 9,755, fifteen hundred feet over the
// glidepath, and went around 860 feet over the threshold (kden/13, 18:45:12).
func TestOneOnItsFinalAboveTheGlidepathIsNotCleared(t *testing.T) {
	turned := func(altitudeFt float64) (cleared bool, amended bool) {
		a := sectored(39.684364, -104.643566, altitudeFt, 0.5, 225.6)
		a.told(Assignment{AltitudeFt: 10000})
		a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 10900}
		rec := &recorder{}
		_, _, err := a.m.turnOntoFinal(t.Context(), rec, a.state, a.input)
		require.NoError(t, err)
		for _, happened := range rec.Events {
			cleared = cleared || happened.Kind == eventApproachCleared
			amended = amended || happened.Kind == eventVectorsAmended
		}
		return cleared, amended
	}
	cleared, amended := turned(9755)
	assert.False(t, cleared)
	assert.True(t, amended, "it is sent out to come down")
	cleared, _ = turned(8300)
	assert.True(t, cleared, "at the glidepath it is")
}
