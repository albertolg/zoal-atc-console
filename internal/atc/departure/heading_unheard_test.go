package departure_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A heading in line behind an alert that only climbs the aircraft is never said. The
// alert's level stands, the heading does not, and its turn is given again.
func TestAHeadingOverruledByAnAlertThatOnlyClimbsIsGivenAgain(t *testing.T) {
	ground := overland(400, 1500)
	h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn(), {Intent: "readback", Confidence: 0.95}}},
		Airports: vectorSID(), Airspace: terminal(), Fixes: fixes(), Strips: filedOverTheRidge(5000, 0), Terrain: ground})
	h.World(out(8, 226, 3200))
	require.Contains(t, says(t, h, "Ottawa departure, AC21 with you"), "climb and maintain five thousand, fly heading")
	never := departureState(t, h).Vector.ID
	ground.at = func(geo.Point) int { return 5300 }
	ground.ground = func(geo.Point) float64 { return 3000 }
	alert := transmitted(t, h, out(8, 226, 3200))
	require.Contains(t, alert.Text, "climb and maintain six thousand")
	require.Equal(t, never, departureState(t, h).Vector.ID, "the alert changes only the level")

	word(t, h, never, false)
	state := departureState(t, h)
	assert.Nil(t, state.Vector, "the aircraft is not on it")
	require.NotNil(t, state.Climb)
	assert.Equal(t, alert.ID, state.Climb.ID)
	assert.Nil(t, overdue(t, h, time.Minute, never).Transmission, "no readback of it is waited for")

	word(t, h, alert.ID, true)
	require.Empty(t, says(t, h, "climbing six thousand, test one two three"))
	assert.Contains(t, report(t, h, out(9, 226, 6000)), "fly heading")
	assert.Equal(t, "TUKIR", departureState(t, h).Vector.Toward)
}

func TestATurnOffTheFieldNeverSaidIsGivenAgain(t *testing.T) {
	h, said := over(t, ridge(westOfField, 1000), filedOverTheRidge(5000, 0), out(4, 45, 2500),
		judgementStub{Intent: "readback", Confidence: 0.95})
	require.Equal(t, climbAndVector, said)
	word(t, h, departureState(t, h).Vector.ID, false)
	assert.Nil(t, departureState(t, h).Vector)
	for miles := 5.0; miles < 7; miles += 0.5 {
		if text := report(t, h, out(miles, 45, 3000)); text != "" {
			assert.Contains(t, text, "fly heading two four")
			assert.Equal(t, "TUKIR", departureState(t, h).Vector.Toward)
			return
		}
	}
	t.Fatal("the turn was never given again")
}

func TestADirectNeverSaidLeavesTheVectorAndIsGivenAgain(t *testing.T) {
	h := vectoredAndReadBack(t, vectorsOnlySID(), "CYOW4", "")
	vector := *departureState(t, h).Vector
	const direct = "TEST123, proceed direct TUKIR, resume own navigation."
	require.Equal(t, direct, report(t, h, out(8, 230, 4800)))

	word(t, h, departureState(t, h).Vector.ID, false)
	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, vector.ID, state.Vector.ID, "it is still flying the vector")
	assert.True(t, state.Vector.ReadBack)
	assert.Equal(t, direct, report(t, h, out(8.5, 230, 4800)))
}

func TestAVectorForSpacingNeverSaidIsDecidedAgain(t *testing.T) {
	h := overtakingJet(t)
	const turn = "TEST123, turn left heading zero three zero, vector for spacing."
	require.Equal(t, turn, report(t, h, blocked(closingOn(180, 6))))
	word(t, h, departureState(t, h).Vector.ID, false)
	assert.Nil(t, departureState(t, h).Vector)
	assert.Equal(t, turn, report(t, h, blocked(closingOn(180, 6))))
}

func TestResumeOwnNavigationNeverSaidLeavesTheTurnAndIsSaidAgain(t *testing.T) {
	h := separatedDeparture(t, &levelBook{}, judgementStub{Intent: "readback", Confidence: 0.95})
	require.Contains(t, report(t, h, oncoming(out(6, 45, 5000), 5000)), "turn right heading")
	require.Empty(t, says(t, h, "turn right heading, test one two three"))
	turn := *departureState(t, h).Vector
	gone := out(8, 45, 5000)
	report(t, h, gone)
	resumed := transmitted(t, h, gone)
	require.NotNil(t, resumed)
	require.Contains(t, resumed.Text, "resume own navigation")
	require.Nil(t, departureState(t, h).Vector)

	word(t, h, resumed.ID, false)
	require.NotNil(t, departureState(t, h).Vector)
	assert.Equal(t, turn.ID, departureState(t, h).Vector.ID)
	assert.Equal(t, resumed.Text, report(t, h, gone))
}
