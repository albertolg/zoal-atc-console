package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level said with a heading, and one said again to an aircraft that stopped
// above it, are said as every other level is: a flight level over the transition
// altitude, and "descend to" where the state says it (A95). Into Zurich FL116 was
// "descend and maintain one one thousand six hundred".
func TestALevelOnVectorsIsSaidAsTheFieldSaysLevels(t *testing.T) {
	zurich := cyow
	zurich.Country, zurich.TransitionAltitudeFt = "CHE Switzerland", 2500
	zurich.Procedures = []contract.Procedure{ils08R}

	at := relativeTo(-10, 4, 250, 8000)
	h := vectoringAt(t, requestingTheILS(), at, zurich)
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	readBack(t, h)
	assigned := *approachState(t, h).Assigned
	require.Equal(t, 3000, assigned.AltitudeFt)

	// Stopped two thousand feet above it.
	stopped := at
	stopped.Ownship.HeadingDeg, stopped.Ownship.AltitudeFtMSL = assigned.HeadingTrueDeg, 5000
	var said *contract.Transmission
	for range 3 {
		if said = reported(t, h, 30*time.Second, stopped); said != nil {
			break
		}
	}
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "check altitude, descend to flight level zero three zero")
}

// And with the extension of an aircraft climbed on a missed approach (A37).
func TestALevelWithAnExtensionIsSaidAsTheFieldSaysLevels(t *testing.T) {
	ils := ils08R
	ils.Segments = []contract.ProcedureSegment{{
		Kind: contract.SegmentFinal, Legs: append(append([]contract.ProcedureLeg{}, ils08R.Segments[0].Legs...),
			contract.ProcedureLeg{Fix: "MISSD", Path: "DF", AltitudeFt: 7000, AltitudeRule: "@"}),
	}}
	zurich := cyow
	zurich.Country, zurich.TransitionAltitudeFt = "CHE Switzerland", 2500
	zurich.Procedures = []contract.Procedure{ils}
	h := vectoringAt(t, saying(judgementStub{Intent: "missed_approach", Confidence: 0.95}), relativeTo(17, -3, 99, 4000), zurich)
	_, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	_, err = h.Advance(flown).World(relativeTo(-1, 0, trueCourse08R, 1500)).Pilot(context.Background(), "missed approach")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "climb flight level seven zero, test one two three")
	require.NoError(t, err)

	turned := reported(t, h, flown, relativeTo(16, 3.6, trueCourse08R+90, 7000))
	require.NotNil(t, turned)
	assert.Contains(t, turned.Text, "heading")
	assert.Contains(t, turned.Text, "descend to flight level zero three zero")
}
