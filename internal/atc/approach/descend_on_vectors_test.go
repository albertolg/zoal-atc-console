package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// vectoringFor is vectoring with a procedure of the test's own.
func vectoringFor(t *testing.T, model contract.LanguageModel, world contract.WorldView, ils contract.Procedure) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils}
	return vectoringAt(t, model, world, field)
}

// vectoringAt is vectoringFor at a field of the test's own.
func vectoringAt(t *testing.T, model contract.LanguageModel, world contract.WorldView, field contract.Airport) *scenario.Harness {
	t.Helper()
	return placedAndCheckedIn(t, at08R(model, field, threshold08R), world)
}

// Into Chengdu, re-sequenced after a go-around at the missed approach's 5,910
// feet, AC21 was turned 005, 115, 005: every base too high to turn in from,
// every extension back to a base, and never told to descend (A37). A heading
// on vectors given to an aircraft held above where the approach is joined
// brings it down to there.
func TestVectorsAfterAMissedApproachDescendToTheJoinAltitude(t *testing.T) {
	ils := ils08R
	ils.Segments = []contract.ProcedureSegment{{
		Kind: contract.SegmentFinal, Legs: append(append([]contract.ProcedureLeg{}, ils08R.Segments[0].Legs...),
			contract.ProcedureLeg{Fix: "MISSD", Path: "DF", AltitudeFt: 7000, AltitudeRule: "@"}),
	}}
	model := saying(judgementStub{Intent: "missed_approach", Confidence: 0.95})
	h := vectoringFor(t, model, relativeTo(17, -3, 99, 4000), ils)
	_, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)

	missed, err := h.Advance(flown).World(relativeTo(-1, 0, trueCourse08R, 1500)).
		Pilot(context.Background(), "missed approach")
	require.NoError(t, err)
	require.NotNil(t, missed.Transmission)
	require.Contains(t, missed.Transmission.Text, "climb and maintain seven thousand")
	_, err = h.Pilot(context.Background(), "climb and maintain seven thousand, test one two three")
	require.NoError(t, err)

	// On a base at the missed approach altitude, too high to turn in from
	// even coming down all the way to the join (A83): the extension brings it
	// down, so the next base is not too high too.
	turned, err := h.Advance(flown).World(relativeTo(16, 3.6, trueCourse08R+90, 7000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Contains(t, turned.Transmission.Text, "heading")
	assert.Contains(t, turned.Transmission.Text, "descend and maintain three thousand")
	assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)
}
