package oceanic

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The next fix is what a pilot reads off their plan and says to this position,
// so it is the first filed point ahead of them: within ninety degrees of the
// heading they are flying, and far enough ahead to be worth reporting.
func TestTheNextFixIsTheFirstFiledPointAhead(t *testing.T) {
	east := contract.AircraftState{LatitudeDeg: 51, LongitudeDeg: -45, HeadingDeg: 90}
	fixes := []contract.Fix{
		{Ident: "  ", LatitudeDeg: 51, LongitudeDeg: -44},
		{Ident: "PASSED", LatitudeDeg: 51, LongitudeDeg: -50},
		{Ident: "ON TOP", LatitudeDeg: 51, LongitudeDeg: -45},
		{Ident: "AHEAD", LatitudeDeg: 51, LongitudeDeg: -40},
		{Ident: "FURTHER", LatitudeDeg: 51, LongitudeDeg: -30},
	}
	assert.Equal(t, "AHEAD", nextFix(fixes, east),
		"a point behind, one with no name and one the aircraft is on are all passed over")

	west := contract.AircraftState{LatitudeDeg: 51, LongitudeDeg: -45, HeadingDeg: 270}
	assert.Equal(t, "", nextFix([]contract.Fix{{Ident: "AHEAD", LatitudeDeg: 51, LongitudeDeg: -40}}, west),
		"the same point is behind an aircraft flying the other way")
	assert.Equal(t, "", nextFix(nil, east))
}

// A level as a pilot writes it in a call, and the same level as the menu draws
// it. Below the transition it is feet, which is rare out here but not never.
func TestALevelIsWrittenTheWayAPilotSaysItAndTheWayAMenuDrawsIt(t *testing.T) {
	for _, one := range []struct {
		feet   int
		called string
		label  string
	}{
		{35000, "flight level 350", "FL350"},
		{18000, "flight level 180", "FL180"},
		{12000, "12000 feet", "12000 ft"},
	} {
		assert.Equal(t, one.called, pilotLevel(one.feet))
		assert.Equal(t, one.label, levelLabel(one.feet))
	}
}
