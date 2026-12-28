package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level said with a heading is sent as data too, though a call still waiting assigned
// it first: a cockpit that never hears that one has only this one to go by.
func TestALevelSaidAgainIsSentAgain(t *testing.T) {
	a := denverArrival("26", 39.873, -104.78, 11000, 341, 250)
	previous := &Assignment{AltitudeFt: 10000}
	said := a.m.assignmentElements(t.Context(), a.input, Assignment{AltitudeFt: 10000, HeadingDeg: 5, Turn: contract.TurnLeft}, previous)
	require.Len(t, said, 2)
	assert.Equal(t, contract.ElementDescend, said[0].Kind)
	kept := a.m.assignmentElements(t.Context(), a.input, Assignment{AltitudeFt: 10000, LevelKept: true, HeadingDeg: 5, Turn: contract.TurnLeft}, previous)
	assert.Len(t, kept, 1)
}
