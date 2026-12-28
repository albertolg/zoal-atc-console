package approach

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// noted is what one report writes down about not turning this arrival, and its record
// after. Nothing is written for no change.
func (a *flownOn) noted(t *testing.T) (*turnsNoted, State) {
	t.Helper()
	outcome, err := a.m.observe(t.Context(), a.state, a.input)
	require.NoError(t, err)
	raw, err := a.m.Reduce(encodeState(a.state), outcome.Events)
	require.NoError(t, err)
	state, err := decodeState(raw)
	require.NoError(t, err)
	var noted *turnsNoted
	for _, event := range outcome.Events {
		if event.Kind != eventTurnsNoted {
			continue
		}
		require.Nil(t, noted, "written twice")
		payload, err := contract.DecodeEvent[turnsNoted](contract.RoleApproach, event)
		require.NoError(t, err)
		noted = &payload
	}
	return noted, state
}

// In 8 of the 12 severe pairs of a simulated O'Hare where a moment to turn was open,
// nobody could say why neither was turned.
func TestWhyAnArrivalIsNotTurnedIsWrittenDown(t *testing.T) {
	for reason, change := range map[string]func(p *turnPair, own *flownOn){
		notTurnedCleared:   func(_ *turnPair, own *flownOn) { own.cleared() },
		notTurnedLately:    func(_ *turnPair, own *flownOn) { own.state.TurnedAt = own.input.OccurredAt.Add(-2 * time.Minute) },
		notTurnedOften:     func(_ *turnPair, own *flownOn) { own.state.TurnsAway = mostTurnsAway },
		notTurnedLeftFinal: func(_ *turnPair, own *flownOn) { own.state.LeftFinalAt = own.input.OccurredAt.Add(-time.Minute) },
		notTurnedEmergency: func(_ *turnPair, own *flownOn) { own.state.Emergency = &Emergency{} },
		notTurnedAlerted: func(p *turnPair, own *flownOn) {
			own.state.AlertedTracks, own.state.UrgentTracks = []string{p.id(0)}, []string{p.id(0)}
			own.state.AlertedAt = own.input.OccurredAt
		},
		notTurnedNotApproachs: func(p *turnPair, own *flownOn) {
			own.m.levels = recordedLevels{p.id(0): {FlightID: p.id(0), AltitudeFt: 4000, Role: contract.RoleDeparture}}
		},
	} {
		t.Run(reason, func(t *testing.T) {
			p := convergingPair()
			own := p.flown[1]
			change(p, own)
			noted, state := own.noted(t)
			require.NotNil(t, noted)
			require.Len(t, noted.Pairs, 1)
			assert.Equal(t, p.id(0), noted.Pairs[0].TrackID)
			assert.Equal(t, reason, noted.Pairs[0].Reason)
			assert.Equal(t, []notTurned{{TrackID: p.id(0), Reason: reason}}, state.NotTurned)
		})
	}
}

// The other of the pair says that it is not the one to turn.
func TestTheArrivalThatIsNotTheOneToTurnSaysSo(t *testing.T) {
	noted, _ := convergingPair().flown[0].noted(t)
	require.NotNil(t, noted)
	assert.Equal(t, notTurnedTheirs, noted.Pairs[0].Reason)
}

func TestWhatShutEveryHeadingIsWrittenDown(t *testing.T) {
	p := convergingPair()
	own := p.flown[1]
	around := own.input.World.Ownship.Position()
	for bearing := 0; bearing < 360; bearing += 45 {
		at := around.Destination(float64(bearing), 5)
		own.input.World.Tracks = append(own.input.World.Tracks, contract.Track{ID: fmt.Sprint("ring", bearing), LatitudeDeg: at.LatitudeDeg,
			LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: 4000, GroundTrackDeg: float64(bearing), GroundspeedKts: 100,
			Class: contract.TrackParticipant, Motion: contract.MotionMoving})
	}
	noted, state := own.noted(t)
	require.NotNil(t, noted)
	for _, pair := range noted.Pairs {
		if pair.TrackID == p.id(0) {
			assert.Equal(t, notTurnedNoHeading, pair.Reason)
			require.NotNil(t, pair.Headings)
			assert.Equal(t, 8, pair.Headings.Final+pair.Headings.Traffic+pair.Headings.Ground, "every heading tried")
			assert.Positive(t, pair.Headings.Traffic)
		}
	}
	assert.LessOrEqual(t, len(state.NotTurned), mostNotTurned)
}

// One reason is one event, however many reports it lasts, and the end is another.
func TestAReasonIsWrittenDownOnlyWhenItChanges(t *testing.T) {
	p := convergingPair()
	own := p.flown[1]
	own.state.TurnsAway = mostTurnsAway
	noted, state := own.noted(t)
	require.NotNil(t, noted)
	for range 5 {
		own.state.NotTurned, own.input.OccurredAt = state.NotTurned, own.input.OccurredAt.Add(time.Second)
		noted, state = own.noted(t)
		assert.Nil(t, noted)
	}

	own.state.NotTurned = state.NotTurned
	own.state.TurnsAway, own.state.TurnedAt = 1, own.input.OccurredAt.Add(-time.Minute)
	noted, state = own.noted(t)
	require.NotNil(t, noted)
	assert.Equal(t, notTurnedLately, noted.Pairs[0].Reason)

	own.state.NotTurned, own.input.World.Tracks = state.NotTurned, nil
	noted, state = own.noted(t)
	require.NotNil(t, noted)
	assert.Equal(t, []string{p.id(0)}, noted.Over)
	assert.Empty(t, noted.Pairs)
	assert.Empty(t, state.NotTurned)
}

// Turned at last, the pair is over.
func TestAPairThatIsTurnedIsOver(t *testing.T) {
	p := convergingPair()
	own := p.flown[1]
	own.state.NotTurned = []notTurned{{TrackID: p.id(0), Reason: notTurnedLater}}
	noted, state := own.noted(t)
	require.NotNil(t, noted)
	assert.Equal(t, uint8(1), state.TurnsAway)
	assert.Equal(t, []string{p.id(0)}, noted.Over)
	assert.Empty(t, state.NotTurned)
}

// The record holds so many pairs and no more, and is quiet about the rest.
func TestTheReasonsKeptAreBounded(t *testing.T) {
	var w turnsWithheld
	for i := range 3 * mostNotTurned {
		w.because(otherAircraft{Track: contract.Track{ID: fmt.Sprint(i)}}, encounter{}, notTurnedLater)
	}
	var state State
	noted, changed := w.changed(state, time.Time{})
	require.True(t, changed)
	state.noteTurns(noted)
	assert.Len(t, state.NotTurned, mostNotTurned)
	_, changed = w.changed(state, time.Time{})
	assert.False(t, changed)
}
