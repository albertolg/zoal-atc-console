package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

var clearedAt = time.Date(2026, 12, 25, 18, 17, 4, 0, time.UTC)

// noVectors is SKW5674 where the record has it on none, as UAL1005 was.
func noVectors() State {
	state := onItsBaseTo28C(clearedAt)
	state.Vectoring = nil
	return state
}

// flyingOn is the same aircraft some time later, having turned nowhere.
func flyingOn(after time.Duration) contract.AircraftState {
	ownship := onItsBase
	at := ownship.Ahead(after)
	ownship.LatitudeDeg, ownship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
	return ownship
}

// dropped is word that a transmission was out of date before its turn came, as
// handleDelivery records it.
func dropped(t *testing.T, state State, id string) State {
	t.Helper()
	require.NoError(t, state.apply(event(t, eventDeliveryRecorded, deliveryRecorded{TransmissionID: id, Reason: contract.DeliveryStale})))
	require.NoError(t, state.apply(event(t, eventUnsaid, unsaid{ID: id})))
	return state
}

func withdrawn(t *testing.T, state State) State {
	t.Helper()
	require.NoError(t, state.apply(event(t, eventApproachWithdrawn, approachWithdrawn{ID: state.Approach.ID, Reason: "no_delivery_result"})))
	require.Nil(t, state.Approach)
	return state
}

// on28CsFinal is an aircraft flying down 28C's final, that far out.
func on28CsFinal(miles float64) contract.AircraftState {
	ends := ohareRunways()["28C"]
	threshold := geo.At(ends[0].LatitudeDeg, ends[0].LongitudeDeg)
	course := threshold.BearingTo(geo.At(ends[1].LatitudeDeg, ends[1].LongitudeDeg))
	here := threshold.Destination(course+180, miles)
	ownship := onItsBase
	ownship.LatitudeDeg, ownship.LongitudeDeg = here.LatitudeDeg, here.LongitudeDeg
	ownship.HeadingDeg, ownship.GroundTrackDeg, ownship.GroundspeedKts = course, course, 170
	return ownship
}

func vfrAt(at time.Time) contract.Weather {
	return contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
		return contract.Observation{Station: "KORD", ObservedAt: at, VisibilityMeters: 16000}, true, nil
	})
}

// At a simulated O'Hare UAL1005 was turned onto final three times with no vectors on
// record, and heard each turn a minute and a half to three minutes later. The last,
// "turn right heading two four five", came when it was on the final.
func TestATurnOntoFinalGoesOutOfDateWithNoVectorsOnRecord(t *testing.T) {
	first, state := arrivalTo28C(t, noVectors(), clearedAt, onItsBase, nil)
	require.NotNil(t, first)
	require.Contains(t, first.Text, "heading")
	require.Contains(t, first.Text, "cleared ILS")
	require.Equal(t, clearedAt.Add(turnedOnFor), first.StaleAt)

	// Its turn on the channel comes too late. The next report turns it on from where
	// it has got to, in the first one's place.
	state = dropped(t, state, first.ID)
	require.Nil(t, state.Approach)
	later := 35 * time.Second
	again, _ := arrivalTo28C(t, state, clearedAt.Add(later), flyingOn(later), nil)
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "cleared ILS")
	assert.NotEqual(t, first.Text, again.Text, "the turn is from the other side of the final now")
	assert.False(t, again.OwedSince.After(clearedAt), "it keeps its place")
}

// One that has reached its final by then is cleared with no turn, and that stays true
// however late it is said. It is not left on the final with no clearance.
func TestAnArrivalOnItsFinalIsClearedForGoodWhenItsTurnIsNeverSaid(t *testing.T) {
	first, state := arrivalTo28C(t, noVectors(), clearedAt, onItsBase, nil)
	require.NotNil(t, first)
	state = dropped(t, state, first.ID)

	cleared, state := arrivalTo28C(t, state, clearedAt.Add(2*time.Minute), on28CsFinal(9), nil)
	require.NotNil(t, cleared)
	require.NotNil(t, state.Approach)
	assert.Contains(t, cleared.Text, "cleared ILS")
	assert.NotContains(t, cleared.Text, "heading")
	assert.True(t, cleared.StaleAt.IsZero())
}

// UAL2488 was turned onto final with the visual, and told the same heading again each
// time the clearance was taken back, for four miles. A turn is never said again as it
// was: it is worked out from where the aircraft is.
func TestAVisualWithATurnIsWorkedOutAgain(t *testing.T) {
	state := onItsBaseTo28C(clearedAt)
	state.FieldInSight = true
	first, state := arrivalTo28C(t, state, clearedAt, onItsBase, vfrAt(clearedAt))
	require.NotNil(t, first)
	require.Regexp(t, `heading .*cleared visual approach`, first.Text)

	state = withdrawn(t, state)
	assert.Nil(t, state.Withdrawn, "not to be said again as it was")

	// On its final it needs no turn, and what it is told stays true.
	joined, onIt := arrivalTo28C(t, state, clearedAt.Add(72*time.Second), on28CsFinal(13), vfrAt(clearedAt))
	require.NotNil(t, joined)
	require.NotNil(t, onIt.Approach)
	assert.Contains(t, joined.Text, "cleared visual approach")
	assert.NotContains(t, joined.Text, "heading")

	// Gone through it and flying away, it is brought round.
	gone, away := arrivalTo28C(t, state, clearedAt.Add(72*time.Second), flyingOn(72*time.Second), vfrAt(clearedAt))
	require.NotNil(t, gone)
	assert.Nil(t, away.Approach)
	assert.Contains(t, gone.Text, "vectors")
}

// In a line longer than the readback clock each clearance would be taken back before it
// was reached. The next one stands where the first did, unless the aircraft was told
// something else since.
func TestAClearanceTakenBackInLineKeepsItsPlace(t *testing.T) {
	for name, since := range map[string]bool{"nothing since": false, "a level since": true} {
		t.Run(name, func(t *testing.T) {
			_, state := arrivalTo28C(t, onItsBaseTo28C(clearedAt), clearedAt, onItsBase, nil)
			if since {
				at := clearedAt.Add(50 * time.Second)
				require.NoError(t, state.apply(event(t, eventRadarDecided, radarDecision{ID: "level", At: at, Since: at, Instructs: true})))
			}
			state = withdrawn(t, state)
			if since {
				assert.True(t, state.OwedSince.IsZero(), "it would be flown before the level")
				return
			}
			slow := onItsBase
			slow.LatitudeDeg += 0.01
			again, _ := arrivalTo28C(t, state, clearedAt.Add(72*time.Second), slow, nil)
			require.NotNil(t, again)
			assert.Equal(t, clearedAt, again.OwedSince)
		})
	}
}
