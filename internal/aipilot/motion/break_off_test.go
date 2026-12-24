package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Los Angeles on 8 December SKW5390 and DAL996 read back a climb away
// from each other and flew on down the final (#1403). The level is 400 feet
// below the aircraft in the second case, as a resolution above lower traffic
// can be.
func TestACancelledApproachIsLeftForTheLevelGiven(t *testing.T) {
	for _, level := range []int{5000, 3000} {
		f := Airborne(State{Position: Destination(runway25.Threshold, 70, 11), AltitudeFt: 3400, HeadingDeg: 250, GroundspeedKts: 170}, a320)
		f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I25", Runway: "25"}}, "CYOW", &field{})
		require.Equal(t, PhaseFinal, f.Phase)
		f.Advance(1)

		f.Obey([]contract.Element{contract.Actionless(contract.ElementCancelApproach), contract.Descend(contract.FeetOf(level))}, "CYOW", &field{})
		require.Equal(t, PhaseAirborne, f.Phase)
		advance(f, 120, nil)
		assert.InDelta(t, level, f.State.AltitudeFt, 50)
		assert.InDelta(t, 250, f.State.HeadingDeg, 5, "on its present heading until it is given another")

		f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I25", Runway: "25"}}, "CYOW", &field{})
		assert.Equal(t, PhaseFinal, f.Phase, "cleared again, it flies it again")
	}
}
