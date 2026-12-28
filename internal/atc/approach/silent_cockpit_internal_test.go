package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// swa1365 is SWA1365 at a simulated Denver, minute 104 of kden/5: on its downwind after a
// go-around, 13.8 miles out and 3.6 beside the final, at 9,000 feet. The cockpit played
// neither its base nor the one after it, and it flew on for 19 minutes with nothing said. It
// landed on 35L; the same place is put beside 34L here.
type swa1365 struct {
	*flownOn
	// plays is whether the cockpit says that what it was sent has played.
	plays bool
	said  []*contract.Transmission
	at    []time.Duration
}

func newSWA1365(t *testing.T) *swa1365 {
	t.Helper()
	a := denverArrival("34L", 39.851889-13.8/60, -104.6966+3.6/46.2, 9000, 182.3, 210)
	a.told(Assignment{AltitudeFt: 9000, HeadingDeg: 175, HeadingTrueDeg: 180.6, ReadBack: true, Heard: true,
		At: a.input.OccurredAt.Add(-4 * time.Minute)})
	a.state.Vectoring = &Vectoring{Runway: "34L", Ident: "I34L", AltitudeFt: 9000, Visual: true, Corrections: 1}
	a.state.SpeedKts, a.state.SpeedAt = 210, a.input.OccurredAt.Add(-4*time.Minute)
	return &swa1365{flownOn: a}
}

func (s *swa1365) reduce(t *testing.T, input contract.Input) contract.Outcome {
	t.Helper()
	outcome, err := s.m.dispatch(t.Context(), s.state, contract.Turn{Input: input})
	require.NoError(t, err)
	reduced, err := s.m.Reduce(encodeState(s.state), outcome.Events)
	require.NoError(t, err)
	s.state, err = decodeState(reduced)
	require.NoError(t, err)
	return outcome
}

// flies carries it straight on, a report every five seconds, and has word of what is
// said come with the next.
func (s *swa1365) flies(t *testing.T, from, until time.Duration) {
	t.Helper()
	start, begun := s.input.World.Ownship, s.input.OccurredAt
	for after := from; after <= until; after += 5 * time.Second {
		input := s.input
		input.Kind, input.OccurredAt = contract.InputWorldChanged, begun.Add(after)
		input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldPositionReport}
		here := geo.At(start.LatitudeDeg, start.LongitudeDeg)
		here = here.Ahead(start.GroundTrackDeg, start.GroundspeedKts, after)
		input.EventID = "report-" + after.String()
		input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg = here.LatitudeDeg, here.LongitudeDeg
		input.World.ObservedAt = input.OccurredAt
		outcome := s.reduce(t, input)
		if outcome.Transmission == nil {
			continue
		}
		s.said, s.at = append(s.said, outcome.Transmission), append(s.at, after)
		word := s.input
		word.Kind, word.OccurredAt = contract.InputDeliveryResult, begun.Add(after+4*time.Second)
		word.Delivery = &contract.DeliveryResult{TransmissionID: outcome.Transmission.ID, Delivered: s.plays}
		if !s.plays {
			word.Delivery.Reason = "aircraft_speech_unavailable"
		}
		s.reduce(t, word)
	}
}

func TestASilentCockpitIsTriedAgainOnceAMinute(t *testing.T) {
	s := newSWA1365(t)
	s.flies(t, 0, 10*time.Minute)
	require.GreaterOrEqual(t, len(s.said), 8, "it goes on being tried")
	for i := range s.said {
		assert.True(t, s.said[i].OwedSince.IsZero() || i < maxUnplayed, "behind everybody waiting")
		if i >= maxUnplayed {
			assert.GreaterOrEqual(t, s.at[i]-s.at[i-1], triedAgainAfter-5*time.Second, "one call a minute, no more")
		}
	}
	assert.False(t, s.state.Vectoring.Base, "nothing it was told stands")
	assert.Equal(t, 180.6, s.state.Assigned.HeadingTrueDeg)
}

// Once something plays there, it is worked as any other arrival.
func TestACockpitThatPlaysAgainIsWorkedAsBefore(t *testing.T) {
	s := newSWA1365(t)
	s.flies(t, 0, 90*time.Second)
	require.Len(t, s.said, maxUnplayed)
	require.True(t, s.state.silent())
	s.plays = true
	s.flies(t, 95*time.Second, 2*time.Minute)
	require.Len(t, s.said, maxUnplayed+1)
	assert.True(t, s.state.Vectoring.Base)
	assert.Zero(t, s.state.Unplayed)
	assert.Zero(t, s.state.TriedAt)
}

// The call to a cockpit that plays nothing is one the others wait for, so the turn onto
// final does not take its place ahead of them there.
func TestATryTakesNoPlaceAhead(t *testing.T) {
	a := denverArrival("34L", 39.5, -104.7, 9000, 90, 180)
	turnedOn := func() contract.Outcome {
		outcome, err := perishable(a.state, a.input, contract.Outcome{
			Events: []contract.DomainEvent{event(t, eventApproachCleared, approachCleared{
				Clearance: Clearance{ID: "on", Runway: "34L", Ident: "I34L", HeadingDeg: 20}})},
			Transmission: &contract.Transmission{ID: "on", Category: contract.CategoryClearance},
		})
		require.NoError(t, err)
		return outcome
	}
	a.state.Vectoring = &Vectoring{Runway: "34L", Ident: "I34L", Base: true}
	assert.False(t, turnedOn().Transmission.OwedSince.IsZero())
	a.state.Unplayed, a.state.OwedSince = maxUnplayed, a.input.OccurredAt.Add(-time.Minute)
	assert.True(t, turnedOn().Transmission.OwedSince.IsZero())
}

// Traffic is alerted at once, however lately the cockpit was tried.
func TestTrafficIsAlertedToASilentCockpitAtOnce(t *testing.T) {
	s := newSWA1365(t)
	s.state.Unplayed, s.state.TriedAt = maxUnplayed, s.input.OccurredAt
	own := s.input.World.Ownship
	ahead := geo.At(own.LatitudeDeg, own.LongitudeDeg)
	ahead = ahead.Destination(own.GroundTrackDeg, 4)
	s.input.World.Tracks = []contract.Track{{ID: "head-on", Class: contract.TrackParticipant, Motion: contract.MotionMoving,
		LatitudeDeg: ahead.LatitudeDeg, LongitudeDeg: ahead.LongitudeDeg, AltitudeFtMSL: 9000, GroundTrackDeg: own.GroundTrackDeg - 180, GroundspeedKts: 210}}
	s.input.Kind, s.input.WorldEvent = contract.InputWorldChanged, &contract.WorldEvent{Kind: contract.WorldPositionReport}
	outcome := s.reduce(t, s.input)
	require.NotNil(t, outcome.Transmission, outcome.NoActionReason)
	assert.Equal(t, contract.CategorySafetyAlert, outcome.Transmission.Category)
}

// Beyond the last base the turn is back toward where the final can be joined, and not
// square to it from there, for an arrival expecting the visual too.
func TestATurnBeyondTheLastBaseLeadsBack(t *testing.T) {
	s := newSWA1365(t)
	s.flies(t, 0, 8*time.Minute)
	assert.Contains(t, s.said[0].Text, "expect ILS runway three four left approach, turn right heading two eight zero")
	last := s.said[len(s.said)-1]
	assert.Contains(t, last.Text, "expect ILS runway three four left approach, turn right heading three six zero", "forty miles out")
}
