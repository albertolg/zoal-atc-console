package fleet

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// spawnedCatch has the spawner catch a flight at a place at noon, half an hour
// after it took off, and returns the flight ID it would be flown under.
func spawnedCatch(t *testing.T, r *spawnedRig, at motion.Point, heardOn contract.FrequencyHz, with *aloft) (timetable.Flight, string) {
	t.Helper()
	altitude, speed, track, selected := 9000, 420, 90, 19000
	f := spawnedAloft(1, at, altitude).Flight
	if r.field != nil {
		f.STAR, f.Route = "BRAVO1", f.Route+" BRAVO1"
	}
	p := timetable.Point{LatDeg: at.LatitudeDeg, LonDeg: at.LongitudeDeg, AltFt: &altitude, GroundspeedKts: &speed,
		TrackDeg: &track, SelectedAltFt: &selected}
	now := time.Now().UTC()
	r.flyAirborne(t.Context(), f, p, now, heardOn, with)
	since := ((r.timeOfDay(now)-f.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
	return f, timetableFlightID(f, now, -since)
}

func spawnedClearSky() *aloft { return &aloft{onChannel: map[contract.FrequencyHz]int{}} }

var spawnedEnroute = motion.At(45, -74.76)

// A flight caught aloft is flown as its crew was flying it: where it was, on
// the centre's channel, squawking a code of the shared pool's, climbing to the
// altitude it had set, with the clearance it was given on the board.
func TestAFlightCaughtAloftFliesOnAsItWas(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon)
	with := spawnedClearSky()
	_, flightID := spawnedCatch(t, r, spawnedEnroute, 0, with)
	require.Equal(t, flightID, r.flying(1))
	radio, ok := r.cockpit.Radio(flightID)
	require.True(t, ok)
	assert.Equal(t, worldCentre, radio.Tuned)
	assert.Equal(t, 1, with.onChannel[worldCentre], "the next flight finds it on the channel")
	assert.Len(t, with.arrivals, 1, "the next arrival is spaced from it")

	code, held, err := r.pool.Held(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, held)
	assert.Equal(t, codeValue(code), radio.Squawk)

	state, _ := r.fleet.state(flightID)
	assert.Equal(t, motion.PhaseAirborne, state.Flight.Phase)
	was := state.Flight.State
	assert.Equal(t, spawnedEnroute, was.Position)
	assert.Equal(t, []float64{9000, 90, 420}, []float64{was.AltitudeFt, was.HeadingDeg, was.GroundspeedKts})
	r.change(flightID, func(f *flown) { f.flight.Advance(30) })
	climbing, _ := r.fleet.Position(flightID)
	assert.Greater(t, climbing.AltitudeFt, 9000.0)

	strip, found, err := r.cleared.Strip(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 19000, strip.AltitudeFt)
	assert.Equal(t, 21000, strip.CruiseAltitudeFt)
	assert.Equal(t, code, strip.SquawkCode)
	assert.Zero(t, strip.DepartureFrequencyHz, "it left its departure position behind")
}

// One still inside its origin's terminal airspace is on that field's departure
// position, and its strip says which.
func TestAFlightCaughtClimbingOutIsOnItsDeparturePosition(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon)
	r.data = spawnedWiderWorld(t)
	_, flightID := spawnedCatch(t, r, spawnedEnroute, 0, spawnedClearSky())
	require.Equal(t, flightID, r.flying(1))
	const departure = contract.FrequencyHz(124_500_000)
	assert.Equal(t, departure, r.cockpit.Tuned(flightID))
	strip, found, err := r.cleared.Strip(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, departure, strip.DepartureFrequencyHz)
}

// A flight with no gap to land in, or whose channel is full, waits to be asked
// about again; one nobody works is not flown at all. None of them is claimed.
func TestAFlightWithNoRoomForItIsLeftOut(t *testing.T) {
	nearEast := motion.At(45, -73.5)
	full := spawnedClearSky()
	full.onChannel[worldCentre] = channelCap
	for _, c := range []struct {
		name  string
		at    motion.Point
		with  *aloft
		waits bool
	}{
		{"behind another arrival", nearEast, &aloft{onChannel: map[contract.FrequencyHz]int{},
			arrivals: []arrival{{Field: "EAST", Runway: "25", ToGoNM: motion.DistanceNM(nearEast, worldEast) + 2}}}, true},
		// UAL1558 at O'Hare (kord/23, minute 84.8), 5.1 miles out at 2,050 feet.
		{"on its final", motion.Destination(worldEast, 270, 5.1), spawnedClearSky(), true},
		{"on a full channel", spawnedEnroute, full, true},
		{"outside every controller's airspace", motion.At(55, -75), spawnedClearSky(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := spawnedOver(t, spawnedNoon)
			f, flightID := spawnedCatch(t, r, c.at, 0, c.with)
			assert.Empty(t, r.fleet.IDs())
			assert.False(t, r.claimed(t, flightID))
			_, held, err := r.pool.Held(t.Context(), flightID)
			require.NoError(t, err)
			assert.False(t, held, "no code is spent on it")
			assert.Equal(t, c.waits, r.waits(f.ID, time.Now()))
		})
	}
}

// An arrival put in the air is one the next is spaced from.
func TestAnArrivalCaughtAloftTakesItsPlaceInTheStream(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	at := motion.At(45, -73.5)
	with := spawnedClearSky()
	_, flightID := spawnedCatch(t, r, at, 0, with)
	require.Equal(t, flightID, r.flying(1))
	assert.Equal(t, []arrival{{Field: "EAST", Runway: "25", ToGoNM: motion.DistanceNM(at, worldEast)}}, with.arrivals)
}

// One with no gap on the runway the field gives it, that could as well have
// another, is flown for that one and files it, so its controllers give it that.
func TestAnArrivalIsFlownForTheOtherRunwayWhereThatHasRoom(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	r.field = &parallels{}
	at := motion.At(45, -73.5)
	toGo := motion.DistanceNM(at, worldEast)
	with := spawnedClearSky()
	with.arrivals = []arrival{{Field: "EAST", Runway: "24R", ToGoNM: toGo + 2}}
	_, flightID := spawnedCatch(t, r, at, 0, with)
	require.Equal(t, flightID, r.flying(1))
	assert.Equal(t, arrival{Field: "EAST", Runway: "24L", ToGoNM: toGo}, with.arrivals[1])
	plan, found, err := r.plans.Get(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "24L", plan.ArrivalRunway)
	assert.Equal(t, "24L", r.landingRunway(t.Context(), flightID))
}

// parallels is a field that gives an arrival the parallel it filed, and otherwise
// 24R, or as well 24L.
type parallels struct{}

func (*parallels) InUse(_ context.Context, _ string, q contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	if q.Runway == "24L" || q.Runway == "24R" {
		return contract.RunwayInUse{Runway: q.Runway}, true, nil
	}
	return contract.RunwayInUse{Runway: "24R", Others: []string{"24L"}}, true, nil
}

// A flight chosen because a pilot would hear it, which turns out to be on
// another channel once it is refitted to the runways in use, is heard by
// nobody: it is not flown, and the channel it is really on is remembered.
func TestAFlightNobodyWouldHearAfterAllIsNotFlown(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	f, flightID := spawnedCatch(t, r, spawnedEnroute, 119_100_000, spawnedClearSky())
	assert.Empty(t, r.fleet.IDs())
	assert.False(t, r.claimed(t, flightID))
	altitude := 9000
	outside := timetable.Point{LatDeg: 55, LonDeg: -75, AltFt: &altitude}
	assert.Equal(t, worldCentre, r.tunedTo(t.Context(), f, outside, time.Now()), "not worked out again for a minute")
}

// A flight that could not be boarded gives its code back, unless another
// console is flying it: that aircraft squawks the same code under the same
// flight ID.
func TestTheCodeOfAFlightThatIsNotFlownGoesBack(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	plans := r.plans
	r.plans = redisstore.NewFlightPlanStore(r.lost(t), 0)
	with := spawnedClearSky()
	f, flightID := spawnedCatch(t, r, spawnedEnroute, 0, with)
	_, held, err := r.pool.Held(t.Context(), flightID)
	require.NoError(t, err)
	assert.False(t, held, "nobody squawks it")
	assert.False(t, r.claimed(t, flightID))
	assert.Zero(t, with.onChannel[worldCentre])
	r.plans = plans

	won, err := r.claims.Claim(t.Context(), flightID, "console-b")
	require.NoError(t, err)
	require.True(t, won)
	spawnedCatch(t, r, spawnedEnroute, 0, with)
	assert.Empty(t, r.fleet.IDs())
	assert.True(t, r.elsewhere(f.ID, time.Now()))
	_, held, err = r.pool.Held(t.Context(), flightID)
	require.NoError(t, err)
	assert.True(t, held, "the other console's aircraft squawks it")
	_, posted, err := r.cleared.Strip(t.Context(), flightID)
	require.NoError(t, err)
	assert.False(t, posted)
}

// With the code pool and the clearance board out of reach a flight is flown
// on the code derived for it, and one that cannot be boarded either still
// gives back its claim.
func TestAFlightIsCaughtAloftWithoutThePoolOrTheBoard(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	lost := r.lost(t)
	r.codes, r.strips = redisstore.NewBeaconStore(lost), redisstore.NewStripStore(lost)
	plans := r.plans
	r.plans = redisstore.NewFlightPlanStore(lost, 0)
	_, flightID := spawnedCatch(t, r, spawnedEnroute, 0, spawnedClearSky())
	assert.Empty(t, r.fleet.IDs())
	assert.False(t, r.claimed(t, flightID))

	r.plans = plans
	_, flightID = spawnedCatch(t, r, spawnedEnroute, 0, spawnedClearSky())
	require.Equal(t, flightID, r.flying(1))
	radio, _ := r.cockpit.Radio(flightID)
	assert.Equal(t, codeValue(derivedSquawk(flightID)), radio.Squawk)
}

// The speed it was recorded at is not one it was assigned: caught climbing out
// at 166 knots, a flight flew all the way to its destination at that.
func TestAFlightCaughtClimbingSpeedsUpToItsCruise(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		verticalFPM, at, to, speed, after int
	}{
		"climbing":    {1500, 5000, 9000, 166, 250},
		"coming down": {-1500, 9000, 5000, 166, 156},
		// As SWA4578 was, which still had 442 knots at 13,500 feet.
		"coming down from high up": {-1800, 31000, 23000, 442, 383},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := spawnedOver(t, spawnedNoon)
			altitude, speed, track, selected := tc.at, tc.speed, 90, tc.to
			f := spawnedAloft(1, spawnedEnroute, altitude).Flight
			now := time.Now().UTC()
			r.flyAirborne(t.Context(), f, timetable.Point{LatDeg: spawnedEnroute.LatitudeDeg, LonDeg: spawnedEnroute.LongitudeDeg,
				AltFt: &altitude, GroundspeedKts: &speed, TrackDeg: &track, SelectedAltFt: &selected,
				VerticalSpeedFPM: &tc.verticalFPM}, now, 0, spawnedClearSky())
			flightID := r.flying(1)
			r.change(flightID, func(f *flown) {
				for range 600 {
					f.flight.Advance(0.5)
				}
			})
			state, _ := r.fleet.state(flightID)
			assert.InDelta(t, tc.after, state.Flight.State.GroundspeedKts, 1)
		})
	}
}
