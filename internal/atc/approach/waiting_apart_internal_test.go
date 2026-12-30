package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// SKW5105 was waiting at 5,000 feet at a simulated O'Hare when RPA4768, on another
// position, was brought down to the same level. They passed 0.07 miles apart.
func TestTwoWaitingArrivalsAreNotBroughtDownToOneLevel(t *testing.T) {
	downTo := func(state State, ownFt, milesAway float64, given contract.LevelAssignment, more ...contract.LevelAssignment) int {
		input := ohareWith([2]float64{14, 6}, [2]float64{14 + milesAway, 6}, ownFt, 5000, 90, 90)
		levels := recordedLevels{"other": given}
		for _, each := range more {
			levels[each.FlightID] = each
			track := input.World.Tracks[0]
			track.ID, track.FlightID = each.FlightID, each.FlightID
			input.World.Tracks = append(input.World.Tracks, track)
		}
		return (&Module{levels: levels}).freeOfWaiting(t.Context(), state, input, 5000)
	}
	at := func(flight string, feet int) contract.LevelAssignment {
		return contract.LevelAssignment{FlightID: flight, AltitudeFt: feet, Role: contract.RoleApproach}
	}
	departing := at("other", 5000)
	departing.Role = contract.RoleDeparture

	assert.Equal(t, 6000, downTo(State{}, 9000, 6, at("other", 5000)), "the next one up")
	assert.Equal(t, 7000, downTo(State{}, 9000, 6, at("other", 5000), at("third", 6000)), "and the next")
	assert.Equal(t, 5000, downTo(State{}, 9000, 6, at("other", 4000)), "a thousand feet apart already")
	assert.Equal(t, 6000, downTo(State{}, 9000, 12, at("other", 5000)), "twelve miles off, and closing")
	assert.Equal(t, 5000, downTo(State{}, 9000, 22, at("other", 5000)), "far away")
	assert.Equal(t, 5000, downTo(State{}, 9000, 6, departing), "no arrival of Approach's")
	assert.Equal(t, 5000, downTo(State{}, 5100, 6, at("other", 5000)), "nobody is climbed for this")
	assert.Equal(t, 5000, downTo(State{}, 12000, 6, at("other", 5000), at("a", 6000), at("b", 7000), at("c", 8000)), "nor kept up without end")
	assert.Equal(t, 5000, downTo(withBase(State{}, true), 9000, 6, at("other", 5000)), "on its base it comes down")
	assert.Equal(t, 5000, downTo(State{Approach: &Clearance{}}, 9000, 6, at("other", 5000)))
	assert.Equal(t, 5000, downTo(State{Emergency: &Emergency{}}, 9000, 6, at("other", 5000)))
}

// Where every level is somebody's, the one whose holder is farthest away is taken.
func TestAWaitingArrivalSharesALevelWithTheFarthest(t *testing.T) {
	input := ohareWith([2]float64{14, 6}, [2]float64{17, 6}, 12000, 5000, 90, 90)
	levels := recordedLevels{"other": {FlightID: "other", AltitudeFt: 5000, Role: contract.RoleApproach}}
	for flight, away := range map[string]struct {
		feet  int
		miles float64
	}{"a": {6000, 8}, "b": {7000, 15}, "c": {8000, 5}} {
		track := ohareWith([2]float64{14, 6}, [2]float64{14 + away.miles, 6}, 12000, float64(away.feet), 90, 90).World.Tracks[0]
		track.ID, track.FlightID = flight, flight
		input.World.Tracks = append(input.World.Tracks, track)
		levels[flight] = contract.LevelAssignment{FlightID: flight, AltitudeFt: away.feet, Role: contract.RoleApproach}
	}
	assert.Equal(t, 7000, (&Module{levels: levels}).freeOfWaiting(t.Context(), State{}, input, 5000))
}

// SKW5105 was given a base across the final in front of UAL1617, on another position and
// level with it, and passed 0.08 miles from it.
func TestABaseWaitsWhereItLeadsIntoAnotherArrival(t *testing.T) {
	waits := func(state State, out, otherFt float64) bool {
		// The other flies down the final toward the point the base crosses it at.
		input := ohareWith([2]float64{out, 5}, [2]float64{out + 5, 0}, 5000, otherFt, 90, 270)
		m := ohareApproach(givenRunway{"own": "27C", "other": "28C"})
		m.levels = recordedLevels{"other": {FlightID: "other", AltitudeFt: int(otherFt), Role: contract.RoleApproach}}
		return m.baseWaits(t.Context(), state, input, ohareFinal("27C"))
	}
	assert.True(t, waits(State{}, 14, 5000))
	assert.False(t, waits(State{}, 14, 7000), "two thousand feet above")
	assert.False(t, waits(State{}, interceptMaxNM, 5000), "a downwind is not carried past where final can be joined")
	assert.False(t, waits(State{Emergency: &Emergency{}}, 14, 5000))
}
