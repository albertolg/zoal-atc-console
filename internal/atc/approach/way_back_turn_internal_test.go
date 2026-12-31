package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// skw5348 is SKW5348 at a simulated Denver (kden/12, 30 December 2026), coming round to its
// right onto 305, the way back to 35R after a turn for traffic.
func skw5348(at placed, since time.Duration) *flownOn {
	a := denver35R(at.latitude, at.longitude, at.altitudeFt, at.track, at.knots)
	a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 10000}
	a.state.Assigned = &Assignment{ID: "last", AltitudeFt: 11000, LevelKept: true, HeadingDeg: 305, HeadingTrueDeg: 313.2, Turn: contract.TurnRight,
		At: a.input.OccurredAt.Add(-since), Heard: true, ReadBack: true}
	return a
}

// It was not cleared until 110 seconds after the way back, crossed 35R's final and 35L's,
// and passed 900 feet over SKW5634 on that one.
func TestTheWayBackIsTurnedOntoFinalInTheTurnWhereWaitingWouldCrossIt(t *testing.T) {
	intercept := func(a *flownOn) bool {
		t.Helper()
		require.True(t, settling(a.state, a.input), "in the turn")
		outcome, said, err := a.m.interceptInTheTurn(t.Context(), &recorder{}, a.state, a.input)
		require.NoError(t, err)
		if said {
			require.NotNil(t, outcome.Transmission)
			assert.Contains(t, outcome.Transmission.Text, "cleared ILS runway three five right approach")
		}
		return said
	}
	late := placed{39.400815, -104.589439, 11000, 267.6, 269.1}
	assert.True(t, intercept(skw5348(late, 80*time.Second)))
	assert.True(t, intercept(skw5348(placed{39.401271, -104.599072, 11000, 279, 269.1}, 86*time.Second)))

	room := late
	room.longitude += 6.0 / 46
	assert.False(t, intercept(skw5348(room, 80*time.Second)), "six miles further from the final there is room to roll out")

	away := skw5348(late, 80*time.Second)
	away.state.Vectoring.AwayAt, away.state.Vectoring.AwayFrom = away.input.OccurredAt.Add(-80*time.Second), "participant:other"
	assert.False(t, intercept(away), "turned for traffic it stays on that heading")

	near := late
	near.latitude += 18.0 / 60
	assert.False(t, intercept(skw5348(near, 80*time.Second)), "eight miles out is too close in to join from here")

	unanswered := skw5348(late, 20*time.Second)
	unanswered.state.Assigned.ReadBack = false
	assert.False(t, intercept(unanswered), "not read back")
}
