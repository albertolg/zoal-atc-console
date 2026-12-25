package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A climb via the SID with no level given is a climb to the top altitude the
// SID publishes.
func TestAClimbViaTheSIDWithNoLevelClimbsToTheSIDsTop(t *testing.T) {
	f := Parked(Destination(runway25.Threshold, 340, 0.1), 160, 374, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedAsFiled, Fix: "CYYZ", Procedure: "OTWA1"}}, "CYOW", &field{})
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "25")}, "CYOW", &field{})
	advance(f, 600, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	advance(f, 120, nil)
	assert.InDelta(t, 1000, f.State.AltitudeFt, 60, "the top of OTWA1, its 1,000 feet")
}

// With no SID and no level there is nothing published to climb to, and the
// aircraft climbs to a default height rather than fly at the runway's
// elevation.
func TestATakeoffWithNoLevelAtAllClimbsAwayFromTheGround(t *testing.T) {
	f := Parked(Destination(runway25.Threshold, 340, 0.1), 160, 374, a320)
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "25")}, "CYOW", &field{})
	advance(f, 600, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	advance(f, 180, nil)
	assert.InDelta(t, 374+NoLevelClimbFt, f.State.AltitudeFt, 60)
}
