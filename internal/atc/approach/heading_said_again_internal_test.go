package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "Fly heading zero niner five, reduce speed to one eight zero", to an arrival already
// given zero niner five, went out with the speed alone. A simulated pilot flies what is
// sent, and a cockpit that never heard the first call has only this one to go by.
func TestAHeadingSaidAgainIsSentAgain(t *testing.T) {
	a := denverArrival("26", 39.873, -104.78, 11000, 341, 250)
	previous := &Assignment{HeadingDeg: 95}
	said := a.m.assignmentElements(t.Context(), a.input, Assignment{HeadingDeg: 95, SpeedKts: 180}, previous)
	require.Len(t, said, 2)
	assert.Equal(t, contract.ElementFlyHeading, said[0].Kind)

	kept := a.m.assignmentElements(t.Context(), a.input, Assignment{HeadingDeg: 95, HeadingKept: true, SpeedKts: 180}, previous)
	require.Len(t, kept, 1)
	assert.Equal(t, contract.ElementSpeed, kept[0].Kind)
}
