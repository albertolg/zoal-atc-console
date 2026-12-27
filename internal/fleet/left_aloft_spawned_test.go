package fleet

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// spawnedInbound is a flight fifty miles west of West at noon, bound for East at
// 420 knots: over West seven minutes later.
func spawnedInbound(id int64) worldFlight {
	f := spawnedAloft(id, worldWest, 21000)
	f.Track = nil
	for after := 0; after <= 3600; after += 60 {
		// 420 knots is 9.9 degrees of longitude an hour here.
		longitude := -76.2 + 9.9*float64(after-1800)/3600
		f.Track = append(f.Track, []any{after, 45.0, longitude, 21000, 420, 90, 0, 21000})
	}
	return f
}

// later moves the timetable on, and everything that waits with it.
func (r *spawnedRig) later(t *testing.T, by time.Duration) {
	t.Helper()
	r.shift += by
	for id, l := range r.left {
		l.At = l.At.Add(-by)
		r.left[id] = l
	}
	for id, at := range r.refused {
		r.refused[id] = at.Add(-by)
	}
	key := r.client.Key("traffic-flown", "*")
	keys, err := r.client.Raw().Keys(t.Context(), key).Result()
	require.NoError(t, err)
	for _, k := range keys {
		left, err := r.client.Raw().PTTL(t.Context(), k).Result()
		require.NoError(t, err)
		require.NoError(t, r.client.Raw().PExpire(t.Context(), k, left-by).Err())
	}
}

// heardThenLetGo is an inbound flight caught because a pilot at West listens to
// its centre, and let go as that pilot changes channel: AAL2771 of kord/22,
// caught 178 NM from O'Hare and gone six minutes later at 135.
func heardThenLetGo(t *testing.T) (r *spawnedRig, flightID string) {
	t.Helper()
	r = spawnedOver(t, spawnedNoon, spawnedInbound(1))
	r.pilotAt(worldWest, true, worldCentre)
	require.NoError(t, r.tick(t.Context()))
	flightID = r.flying(1)
	require.NotEmpty(t, flightID)
	r.pilotAt(worldWest, true, 121_900_000)
	require.NoError(t, r.tick(t.Context()))
	require.Empty(t, r.cockpit.Aboard())
	return r, flightID
}

// An arrival let go far out comes back where the timetable has it once it is
// near the pilot, as the one aircraft it was.
func TestAnArrivalLetGoFarOutComesBackNearThePilot(t *testing.T) {
	r, flightID := heardThenLetGo(t)
	r.later(t, awayFor)
	require.NoError(t, r.tick(t.Context()))
	assert.Equal(t, []string{flightID}, r.cockpit.Aboard())
	assert.Equal(t, []string{flightID}, r.fleet.IDs())
	state, _ := r.fleet.Position(flightID)
	assert.InDelta(t, -75.375, state.Position.LongitudeDeg, 0.02, "where it is by then")
	assert.True(t, r.claimed(t, flightID), "and no other console flies it")
	assert.Empty(t, r.left)

	require.NoError(t, r.tick(t.Context()))
	assert.Len(t, r.cockpit.Aboard(), 1)
}

// It stays away for awayFor, so one at the edge does not go in and out, and a
// console that takes the fleet meanwhile leaves it away as long.
func TestAFlightLetGoInTheAirStaysAwayForAWhile(t *testing.T) {
	for name, handedOver := range map[string]bool{"the same console": false, "the next console": true} {
		t.Run(name, func(t *testing.T) {
			r, flightID := heardThenLetGo(t)
			if handedOver {
				r.reset()
			}
			r.later(t, awayFor-20*time.Second)
			require.NoError(t, r.tick(t.Context()))
			assert.Empty(t, r.cockpit.Aboard())
			r.later(t, refusedFor)
			require.NoError(t, r.tick(t.Context()))
			assert.Equal(t, []string{flightID}, r.cockpit.Aboard())
		})
	}
}

// Being heard is what let it go, so being heard does not bring it back: it would
// check in with the centre again and again.
func TestAFlightLetGoInTheAirDoesNotComeBackToBeHeard(t *testing.T) {
	r, _ := heardThenLetGo(t)
	r.later(t, awayFor)
	r.pilotAt(motion.At(45, -74.2), true, worldCentre) // 50 miles from it, on its channel
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.cockpit.Aboard())
}

// A flight let go comes back only at a place it can have flown to.
func TestAFlightComesBackOnlyWhereItCanHaveFlown(t *testing.T) {
	now := time.Now()
	left := leftAloft{Position: motion.At(45, -76), At: now.Add(-6 * time.Minute)}
	mile := 1 / motion.DistanceNM(motion.At(45, -76), motion.At(45, -75))
	for name, c := range map[string]struct {
		miles float64
		want  bool
	}{
		"on its way":              {42, true},
		"at the most":             {59, true},
		"further than it can fly": {61, false},
		"behind where it was":     {-5, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, left.canBe(motion.At(45, -76+c.miles*mile), worldEast, now))
		})
	}
}

// One whose end Redis did not take may still be on a controller's list, so it
// is not flown a second time.
func TestAFlightThatCouldNotLeaveDoesNotComeBack(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedInbound(1))
	r.pilotAt(worldWest, true, worldCentre)
	require.NoError(t, r.tick(t.Context()))
	require.NotEmpty(t, r.flying(1))
	unheard, cancel := context.WithCancel(t.Context())
	cancel()
	r.letGo(unheard, []realPilot{{Position: worldWest, Channel: contract.FrequencyHz(121_900_000)}}, time.Now())
	assert.Empty(t, r.flying(1))
	assert.Empty(t, r.left)
	assert.True(t, r.flown[1])
}
