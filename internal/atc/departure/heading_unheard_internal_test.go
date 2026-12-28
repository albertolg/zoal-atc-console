package departure

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Two headings decided before word of either: whichever is reported lost first, the one
// before both is what is left, and one heard stands.
func TestHeadingsLostInAnyOrderLeaveTheOneBeforeThem(t *testing.T) {
	first := &Vector{ID: "first", Heard: true}
	given := func() State {
		state := State{Vector: first}
		state.keepHeading("second", "", false)
		state.Vector = &Vector{ID: "second", Toward: "TUKIR"}
		state.keepHeading("third", "leader", false)
		state.Vector = &Vector{ID: "third", Spacing: "leader"}
		state.SpacedTracks = []string{"leader"}
		return state
	}
	for _, order := range [][]string{{"second", "third"}, {"third", "second"}} {
		state := given()
		for _, id := range order {
			state.headingUnsaid(id)
		}
		require.NotNil(t, state.Vector, order)
		assert.Equal(t, "first", state.Vector.ID, order)
		assert.Empty(t, state.Headings)
		assert.Empty(t, state.SpacedTracks)
	}
	state := given()
	state.headingHeard(deliveryRecorded{TransmissionID: "second", Delivered: true})
	state.headingUnsaid("third")
	assert.Equal(t, "second", state.Vector.ID)
	assert.True(t, state.Vector.Heard)
}

// A turn for traffic decided on top of a heading nobody heard goes back past it.
func TestATurnForTrafficOnTopOfALostHeadingGoesBackPastIt(t *testing.T) {
	for _, order := range [][]string{{"routine", "traffic"}, {"traffic", "routine"}} {
		state := State{}
		state.keepHeading("routine", "", false)
		state.Vector = &Vector{ID: "routine"}
		state.separationDecided(separationDecision{ID: "traffic", TrackID: "other", Vector: state.Vector})
		state.Vector = &Vector{ID: "traffic", Alert: true}
		for _, id := range order {
			state.separationUnsaid(id)
			state.headingUnsaid(id)
		}
		assert.Nil(t, state.Vector, order)
	}
}
