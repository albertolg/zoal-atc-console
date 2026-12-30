package approach_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// checkedInOnFinal is an arrival identified on 08R's final, where the glidepath
// is at the 3,000 feet it is joined at nine miles out, and the first thing it
// is told after that.
func checkedInOnFinal(t *testing.T, outNM, altitudeFt float64, then ...judgementStub) (*scenario.Harness, contract.WorldView) {
	t.Helper()
	world := relativeTo(outNM, 0, trueCourse08R, altitudeFt)
	turns := append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, then...)
	return vectoring(t, &speaking{turns: turns}, world), world
}

// An aircraft lined up on final is cleared for the approach with no heading,
// but not one far too high to come down for it.
func TestAnAircraftOnFinalIsClearedOnlyWhereItCanComeDown(t *testing.T) {
	for name, c := range map[string]struct {
		outNM, altitudeFt float64
		cleared           bool
	}{
		"on the glidepath":                   {6, 2200, true},
		"a little above it":                  {9.8, 3400, true},
		"level at the altitude it is joined": {8, 3000, true},
		"at that altitude and too near":      {4, 3000, false},
		"five thousand feet above it":        {9.8, 8000, false},
		"four miles out and just as high":    {4, 7000, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := checkedInOnFinal(t, c.outNM, c.altitudeFt)
			// A descent given with the identification is read back first, or not.
			text := ""
			for range 6 {
				result, err := h.Advance(10*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
				require.NoError(t, err)
				if result.Transmission != nil {
					text = result.Transmission.Text
					break
				}
			}
			if c.cleared {
				assert.Contains(t, text, "cleared ILS runway zero eight right approach")
				return
			}
			assert.NotContains(t, text, "cleared ILS")
			assert.Contains(t, text, "heading", "something to do instead")
			assert.NotNil(t, approachState(t, h).Vectoring)
		})
	}
}

// Reporting established is answered the same way.
func TestAReportOfEstablishedFarTooHighIsAnsweredWithVectors(t *testing.T) {
	h, _ := checkedInOnFinal(t, 9.8, 8000, judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "ils", "runway": "08R", "established": "yes"}})
	text := pilotSays(t, h, "established ILS runway zero eight right")
	assert.NotContains(t, text, "cleared ILS")
	assert.Contains(t, text, "heading")
}

// It is not sent round for ever: whether it comes down as told or never does,
// it is turned in and cleared, after two extensions and one three-sixty at most.
func TestAnAircraftTooHighOnFinalIsClearedInTheEnd(t *testing.T) {
	for name, descends := range map[string]bool{"it comes down": true, "it never comes down": false} {
		for _, altitudeFt := range []float64{5000, 6500, 8000, 10000, 13000} {
			t.Run(name, func(t *testing.T) {
				h, world := checkedInOnFinal(t, 9.8, altitudeFt)
				if !descends {
					world.Ownship.AltitudeFtMSL = altitudeFt
				}
				said := flyVectorsAt(t, h, world, 45, descends)
				require.NotEmpty(t, said)
				t.Logf("from %.0f: %q", altitudeFt, said)
				assert.Contains(t, said[len(said)-1], "cleared ILS runway zero eight right approach")
				circles := 0
				for _, text := range said {
					if strings.Contains(text, "three-sixty") {
						circles++
					}
				}
				assert.LessOrEqual(t, circles, 1)
				assert.LessOrEqual(t, len(said), 12)
			})
		}
	}
}
