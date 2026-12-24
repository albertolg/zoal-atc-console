package fleet

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// The span a stand is kept for is its code letter's upper limit in Annex 14
// Table 1-1, and a narrow-body's where the field publishes no letter.
func TestAStandIsKeptForTheWidestWingOfItsCodeLetter(t *testing.T) {
	for letter, span := range map[string]float64{"A": 15, "B": 24, "C": 36, "D": 52, "E": 65, "F": 80,
		" e ": 65, "": defaultSpanM, "G": defaultSpanM, "CD": defaultSpanM} {
		assert.InDelta(t, span, spanOfWidth(letter), 1e-9, "%q", letter)
	}
}

// A stand already given keeps the room of the widest aircraft it takes, so
// how near the next one may be follows the letter it publishes: 55 m clears a
// narrow-body beside a narrow-body and not beside an A380's stand.
func TestAGivenStandKeepsItsRoomFromTheNext(t *testing.T) {
	at := motion.At(45, -75)
	beside := motion.Destination(at, 90, 55/motion.MetresPerNM)
	for letter, free := range map[string]bool{"C": true, "F": false} {
		stands := []navdata.Stand{{Name: "given", LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, Width: letter},
			{Name: "next", LatitudeDeg: beside.LatitudeDeg, LongitudeDeg: beside.LongitudeDeg, Width: "C"}}
		got := freeStand(stands, map[string]bool{"given": true}, nil, need("C", 35.9), "x")
		assert.Equal(t, free, got != nil, "beside a code %s stand", letter)
	}
}

// A stand whose field says which kinds it takes takes those and no others.
func TestAStandTakesTheKindsItsFieldPublishes(t *testing.T) {
	jet, heavy, prop := standNeed{letter: "C", class: "jets"}, standNeed{letter: "E", class: "jets"}, standNeed{letter: "B", class: "turboprops"}
	assert.True(t, takesClass([]string{"turboprops", "Jets"}, jet))
	assert.False(t, takesClass([]string{"turboprops"}, jet))
	assert.True(t, takesClass([]string{"heavy"}, heavy), "a heavy jet is heavy as much as it is jets")
	assert.False(t, takesClass([]string{"heavy"}, jet), "a narrow-body is not")
	assert.False(t, takesClass([]string{"heavy", "jets"}, prop))
	assert.True(t, takesClass(nil, jet), "a field that does not say takes any")
	assert.True(t, takesClass([]string{"heavy"}, standNeed{letter: "C"}), "a kind nobody publishes is taken")

	stands := []navdata.Stand{{Name: "props", Kind: "gate", Classes: []string{"turboprops"}},
		{Name: "jets", LatitudeDeg: 1, Kind: "tie_down", Classes: []string{"jets"}}}
	got := freeStand(stands, nil, nil, jet, "x")
	require.NotNil(t, got)
	assert.Equal(t, "jets", got.Name, "a gate it may not use does not come before a tie-down it may")
}

// Between two gates it fits, an airliner is given the airline's rather than
// the cargo one, whatever the flight and however snug the other is.
func TestAnAirlineGateComesBeforeAnotherOperators(t *testing.T) {
	stands := []navdata.Stand{{Name: "cargo", Kind: "gate", Operation: "cargo", Width: "C"},
		{Name: "airline", LatitudeDeg: 1, Kind: "gate", Operation: "airline", Width: "E"}}
	for _, flight := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		got := freeStand(stands, nil, nil, need("C", 35.9), flight)
		require.NotNil(t, got)
		assert.Equal(t, "airline", got.Name)
	}
}

// An operator who names a stand is given that one or none; one who names none
// is given the first nobody is standing on.
func TestAnOperatorIsGivenTheStandNamedOrTheFirstFree(t *testing.T) {
	stands := []navdata.Stand{{Name: "Gate 1", LatitudeDeg: 1}, {Name: "Gate 2", LatitudeDeg: 2}, {Name: "Gate 3", LatitudeDeg: 3}}
	onGateOne := func(p motion.Point) bool { return p.LatitudeDeg == 1 }

	got, ok := chooseStand(stands, " gate 3 ", onGateOne)
	assert.True(t, ok)
	assert.Equal(t, "Gate 3", got.Name)
	_, ok = chooseStand(stands, "Gate 9", nil)
	assert.False(t, ok, "never another in place of the one named")

	got, ok = chooseStand(stands, "", onGateOne)
	assert.True(t, ok)
	assert.Equal(t, "Gate 2", got.Name)
	got, ok = chooseStand(stands, "", nil)
	assert.True(t, ok)
	assert.Equal(t, "Gate 1", got.Name, "nothing known of who is parked")
	_, ok = chooseStand(stands, "", func(motion.Point) bool { return true })
	assert.False(t, ok, "every stand is taken")
}

// A departure is tuned to the first position in the order asked that has a
// channel, not the first the field lists, and to none where no such position
// has one.
func TestTheFirstPositionAskedForThatHasAChannelIsTuned(t *testing.T) {
	stations := []contract.StationView{{Role: contract.RoleTower, FrequencyHz: 118_800_000}, {Role: contract.RoleDelivery},
		{Role: contract.RoleGround, FrequencyHz: 121_900_000}}
	assert.Equal(t, contract.FrequencyHz(121_900_000),
		firstOf(stations, contract.RoleDelivery, contract.RoleGround, contract.RoleTower))
	assert.Zero(t, firstOf(stations, contract.RoleDelivery, contract.RoleApproach))
}
