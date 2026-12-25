//go:build xplane

// The TRACON bound against the simulator's own files.
package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// atc.dat files a "TRACON" for Gran Canaria over the whole Canaries centre. The
// sky there at cruise is Canarias Centre's.
func TestTheCanariesAtCruiseAreTheCentresNotGranCanariaApproach(t *testing.T) {
	facilities, _ := liveTowerSplit(t)

	owner, found := smallestAt(facilities, 30.09, -12.73, 34000)
	require.True(t, found)
	assert.Equal(t, contract.RoleCenter, owner.Role, "owner is %s %s", owner.FacilityID, owner.Published)
	assert.Equal(t, "GCCC", owner.FacilityID)
}

// TODO(#1265): the reach bound is lateral only, so TRACON volumes inside it can
// still rise to cruise levels (Athens to FL460, Tripoli to 66,000 feet). They
// are listed, not asserted, until that is decided.
func TestTraconsStillFiledToCruiseLevels(t *testing.T) {
	facilities, _ := liveTowerSplit(t)
	for _, facility := range facilities {
		if facility.Published != "tracon" {
			continue
		}
		for _, volume := range facility.Airspace {
			if volume.CeilingFt > 30000 {
				t.Logf("%s %q keeps %.0f-%.0f ft", facility.FacilityID, facility.Name, volume.FloorFt, volume.CeilingFt)
			}
		}
	}
}
