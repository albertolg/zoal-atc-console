package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// restingAirframe is the aircraft the tests below fly in and out again.
const restingAirframe = 0xa1b2c3

// restingArrival is a flight from East that lands at West at five past noon, in the
// air beside it at noon.
func restingArrival(id int64, modeS uint32) worldFlight {
	f := spawnedAloft(id, motion.At(45, -74.5), 9000)
	f.Origin, f.Destination, f.Takeoff, f.ModeS = "EAST", "WEST", spawnedNoon-55*time.Minute, modeS
	f.DepartureRunway, f.ArrivalRunway, f.Route = "", "", ""
	return f
}

// restingNext is a flight out of West by an aircraft.
func restingNext(id int64, takeoff time.Duration, modeS uint32) worldFlight {
	f := spawnedDeparture(id, takeoff)
	f.ModeS = modeS
	return f
}

// restingRig is a spawner with a pilot at West.
func restingRig(t *testing.T, flights ...worldFlight) *spawnedRig {
	t.Helper()
	r := spawnedOver(t, spawnedNoon, flights...)
	r.pilotAt(worldWest, true, 0)
	return r
}

// gate is one of West's stands.
func (r *spawnedRig) gate(t *testing.T, name string) navdata.Stand {
	t.Helper()
	west, _, err := r.data.dataset.Airport(t.Context(), "WEST")
	require.NoError(t, err)
	stand, found := chooseStand(west.Stands, name, nil)
	require.True(t, found)
	return stand
}

// parkAt puts a flight in the air at a gate of West, landed and taxied in, and lets its
// two minutes there pass. It answers what it then rests as.
func (r *spawnedRig) parkAt(t *testing.T, id int64, gate string) string {
	t.Helper()
	flightID := r.flying(id)
	require.NotEmpty(t, flightID)
	stand := r.gate(t, gate)
	r.change(flightID, func(f *flown) {
		f.flight.State.Position = motion.At(stand.LatitudeDeg, stand.LongitudeDeg)
		f.trajectory = motion.Trajectory{}
	})
	r.stand(t, flightID, true)
	here := []realPilot{{Position: worldWest}}
	now := time.Now().UTC()
	r.letGo(t.Context(), here, now.Add(-parkedFor))
	r.letGo(t.Context(), here, now)
	require.NotContains(t, r.cockpit.Aboard(), flightID, "its flight is over")
	return restingID(flightID)
}

// An aircraft that has landed and parked does not disappear: its flight ends, and
// the aircraft stands on at the gate, with nobody aboard.
func TestAnArrivalsAircraftStaysAtItsStand(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe))
	require.NoError(t, r.tick(t.Context()))
	came := r.roster.aircraft()[r.flying(1)]
	id := r.parkAt(t, 1, "Gate 2")

	require.Equal(t, []string{id}, r.cockpit.Aboard())
	assert.Equal(t, []string{"ai_parked"}, spawnedEndings(t, r.console.streams), "the controllers let the flight go")
	aircraft := r.roster.aircraft()[id]
	assert.Equal(t, aipilot.Aircraft{FlightID: id, Callsign: came.Callsign, ICAOType: came.ICAOType, ModeS: came.ModeS, Unattended: true}, aircraft)
	state, found := r.fleet.Position(id)
	require.True(t, found)
	stand := r.gate(t, "Gate 2")
	assert.Less(t, motion.DistanceNM(motion.At(stand.LatitudeDeg, stand.LongitudeDeg),
		motion.NoseGear(state, motion.PerformanceOf(came.ICAOType)))*motion.MetresPerNM, 0.01, "its nose gear on the stand's point")
	assert.Zero(t, r.cockpit.Tuned(id))
	_, filed, err := r.plans.Get(t.Context(), id)
	require.NoError(t, err)
	assert.False(t, filed)

	require.NoError(t, r.tick(t.Context()))
	assert.Equal(t, []string{id}, r.cockpit.Aboard(), "nothing for it to fly: it stays")
	r.people.records = nil
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.cockpit.Aboard(), "nobody is left to see it")
}

// The aircraft flies out again as its next flight: the same one, from the stand it is
// on, under the new callsign, calling when the timetable has it call.
func TestTheSameAircraftFliesItsNextFlight(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe), restingNext(2, spawnedNoon+time.Hour, restingAirframe))
	require.NoError(t, r.tick(t.Context()))
	came := r.roster.aircraft()[r.flying(1)]
	id := r.parkAt(t, 1, "Gate 2")
	require.Equal(t, int64(2), r.rests[id].Next)
	leaves := time.Now().Add(time.Hour)
	require.NoError(t, r.tick(t.Context()))
	assert.Equal(t, []string{id}, r.cockpit.Aboard(), "an hour before it leaves is too soon")

	at := time.Now().UTC().Add(11 * time.Minute)
	r.flyOn(t.Context(), at, roomAfter([]motion.Point{worldWest}, 0))
	flightID := r.flying(2)
	require.NotEmpty(t, flightID)
	assert.Equal(t, []string{flightID}, r.cockpit.Aboard())
	assert.Equal(t, "ai:tt:2:"+leaves.UTC().Format("20060102"), flightID)
	assert.Equal(t, aipilot.Aircraft{FlightID: flightID, Callsign: "ACA2", ICAOType: came.ICAOType, ModeS: came.ModeS},
		r.roster.aircraft()[flightID])
	assert.Equal(t, [2]string{"WEST", "Gate 2"}, r.standOf[flightID])
	assert.True(t, r.stands["WEST"]["Gate 2"])
	held, isHeld := r.heldBy(t, "Gate 2")
	require.True(t, isHeld)
	assert.Equal(t, flightID, held.FlightID)
	assert.Equal(t, contract.FrequencyHz(121_300_000), r.cockpit.Tuned(flightID))
	mind, found := r.pilots.Snapshot(flightID)
	require.True(t, found)
	assert.WithinDuration(t, leaves.Add(-25*time.Minute), mind.ReadyAt, 5*time.Second)
	assert.Empty(t, r.overdue, "it is on time")
	plan, filed, err := r.plans.Get(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, filed)
	assert.Equal(t, "EAST", plan.Destination)
	assert.Equal(t, 1, r.working())
}

// While the aircraft is in the air or on the ground, its next flight is not put at
// another stand, and no other flight of it is put in the air.
func TestAnAircraftIsNeverFlownTwice(t *testing.T) {
	t.Parallel()
	elsewhere := spawnedAloft(3, motion.At(45, -74.45), 9000)
	elsewhere.ModeS = restingAirframe
	r := restingRig(t, restingArrival(1, restingAirframe), restingNext(2, spawnedNoon+45*time.Minute, restingAirframe), elsewhere)
	for range 2 {
		require.NoError(t, r.tick(t.Context()))
		require.Len(t, r.cockpit.Aboard(), 1)
	}
	require.NotEmpty(t, r.flying(1))
	id := r.parkAt(t, 1, "Gate 2")
	for i := range fleetCap {
		r.fleet.add(restingFiller(i), motion.Airborne(motion.State{Position: worldEast}, motion.PerformanceOf("BCS3")), "", "", nil, wire.TelemetrySnapshot{})
	}
	require.NoError(t, r.tick(t.Context()))
	assert.Equal(t, []string{id}, r.cockpit.Aboard(), "waiting for room in the fleet")
	r.fleet.remove(restingFiller(0))
	require.NoError(t, r.tick(t.Context()))
	assert.Equal(t, []string{r.flying(2)}, r.cockpit.Aboard())
}

func restingFiller(i int) string { return "ai:op:FILL" + string(rune('A'+i)) }

// An aircraft whose next flight leaves from another field, or was flown by nobody
// says which aircraft, has none from here, and stays.
func TestAnAircraftWithNoNextFlightFromHereHasNone(t *testing.T) {
	away := restingNext(2, spawnedNoon+20*time.Minute, restingAirframe)
	away.Origin, away.Destination = "EAST", "WEST"
	for name, flights := range map[string][]worldFlight{
		"no other flight":             {restingNext(2, spawnedNoon+time.Hour, 0)},
		"one before it landed":        {restingNext(2, spawnedNoon+4*time.Minute, restingAirframe)},
		"the next from another field": {away, restingNext(3, spawnedNoon+2*time.Hour, restingAirframe)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := restingRig(t, append(flights, restingArrival(1, restingAirframe))...)
			f, found, err := r.day.Flight(t.Context(), 1)
			require.NoError(t, err)
			require.True(t, found)
			next, _, err := r.nextFlight(t.Context(), f, time.Now())
			require.NoError(t, err)
			assert.Zero(t, next)
		})
	}
}

// An aircraft known by its registration alone is followed by that.
func TestARegistrationNamesAnAircraftWithNoAddress(t *testing.T) {
	in, out := restingArrival(1, 0), restingNext(2, spawnedNoon+time.Hour, 0)
	in.Registration, out.Registration = "C-FABC", "C-FABC"
	r := restingRig(t, in, out)
	f, _, err := r.day.Flight(t.Context(), 1)
	require.NoError(t, err)
	next, _, err := r.nextFlight(t.Context(), f, time.Now())
	require.NoError(t, err)
	assert.Equal(t, int64(2), next)
}

// One that came in too late for its next flight is turned round first: the flight
// leaves late, and does not call before the aircraft can be ready.
func TestALateArrivalLeavesLate(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe), restingNext(2, spawnedNoon+20*time.Minute, restingAirframe))
	require.NoError(t, r.tick(t.Context()))
	r.parkAt(t, 1, "Gate 1")
	parked := time.Now().Add(-parkedFor)
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(2)
	require.NotEmpty(t, flightID)
	mind, _ := r.pilots.Snapshot(flightID)
	assert.WithinDuration(t, parked.Add(turnround-callBefore), mind.ReadyAt, 5*time.Second)
	assert.Contains(t, r.overdue, flightID, "others are spaced from it")
}

// A departure's stand is free once it has pushed back from it, not when it is thirty-five
// miles away: the aircraft that parks there next could not stay on it.
func TestAStandIsFreeOnceItsDepartureHasLeftIt(t *testing.T) {
	t.Parallel()
	r, first, second := spawnedPair(t)
	stand := r.standOf[first][1]
	here := []realPilot{{Position: worldWest}}
	r.letGo(t.Context(), here, time.Now())
	require.True(t, r.stands["WEST"][stand])
	r.change(first, func(f *flown) { f.flight.Phase = motion.PhaseTaxiing })
	r.letGo(t.Context(), here, time.Now())
	assert.False(t, r.stands["WEST"][stand])
	_, held := r.heldBy(t, stand)
	assert.False(t, held)
	assert.True(t, r.stands["WEST"][r.standOf[second][1]])
}

// An aircraft with nowhere published to stand leaves when its flight ends, as every
// arrival did.
func TestAnAircraftOffItsStandDoesNotStay(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe))
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(1)
	r.stand(t, flightID, true)
	r.change(flightID, func(f *flown) { f.trajectory = motion.Trajectory{} })
	now := time.Now()
	r.letGo(t.Context(), []realPilot{{Position: worldWest}}, now)
	r.letGo(t.Context(), []realPilot{{Position: worldWest}}, now.Add(parkedFor))
	assert.Empty(t, r.cockpit.Aboard())
}

// restingThree is West with an aircraft resting on each of its three jet gates: at Gate 1
// one with a next flight, at Gates 2 and 3 two with none, the one at Gate 3 there longest.
func restingThree(t *testing.T, more ...worldFlight) (r *spawnedRig, ids [3]string) {
	t.Helper()
	r = restingRig(t, append(more, restingArrival(1, 1), restingArrival(2, 2), restingArrival(3, 3), restingNext(4, spawnedNoon+3*time.Hour, 1))...)
	r.pilotAt(worldWest, true, 0)
	now := time.Now()
	r.flyAll(t, 1, 2, 3)
	for i, gate := range []string{"Gate 1", "Gate 2", "Gate 3"} {
		ids[i] = r.parkAt(t, int64(i+1), gate)
	}
	longest := r.rests[ids[2]]
	longest.Since = now.Add(-time.Hour)
	r.rests[ids[2]] = longest
	return r, ids
}

// flyAll puts arrivals in the air whatever their spacing.
func (r *spawnedRig) flyAll(t *testing.T, ids ...int64) {
	t.Helper()
	now := time.Now().UTC()
	for _, id := range ids {
		f, found, err := r.day.Flight(t.Context(), id)
		require.NoError(t, err)
		require.True(t, found)
		fl := motion.Airborne(motion.State{Position: motion.At(45, -74.76), AltitudeFt: 9000}, motion.PerformanceOf(f.ICAOType))
		require.True(t, r.board(t.Context(), f, timetableFlightID(f, now, f.Takeoff-r.timeOfDay(now)), fl, nil,
			wire.TelemetrySnapshot{COM1FreqMHz: 118.8, ActiveCOM: 1}, 0, now))
	}
}

// A departure with no gate gets one of a resting aircraft: of the ones with no next
// flight, the one that has been there longest.
func TestADepartureTakesTheStandOfTheLongestParked(t *testing.T) {
	t.Parallel()
	r, ids := restingThree(t, restingNext(9, spawnedNoon+40*time.Minute, 9))
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(9)
	require.NotEmpty(t, flightID)
	assert.Equal(t, [2]string{"WEST", "Gate 3"}, r.standOf[flightID])
	assert.ElementsMatch(t, []string{ids[0], ids[1], flightID}, r.cockpit.Aboard())
}

// An aircraft that must go although it has a next flight takes nothing with it: that
// flight is a departure like any other again.
func TestTheNextFlightOfAnAircraftSentAwayIsStillFlown(t *testing.T) {
	t.Parallel()
	r, ids := restingThree(t)
	at := r.clock(time.Now())
	leaving := func() []timetableID {
		var out []timetableID
		for _, f := range r.departures(t.Context(), []motion.Point{worldWest}, at.Add(150*time.Minute)) {
			if !r.airframeAboard(f) {
				out = append(out, f.ID)
			}
		}
		return out
	}
	assert.Empty(t, leaving())
	r.sendAway(t.Context(), ids[0], "stand_needed")
	assert.Equal(t, []timetableID{4}, leaving())
}

type timetableID = int64

// An arrival on its way in finds a gate: one is made free before it lands, and only as
// many as are needed. A pilot who loads in on a resting aircraft's stand has it alone.
func TestAnArrivalFindsAGate(t *testing.T) {
	t.Parallel()
	t.Run("one of the fleet's", func(t *testing.T) {
		t.Parallel()
		r, ids := restingThree(t, restingArrival(9, 9))
		r.clearStands(t.Context(), time.Now())
		require.Len(t, r.rests, 3, "nobody is coming")
		r.flyAll(t, 9)
		for range 2 {
			r.clearStands(t.Context(), time.Now())
			assert.Len(t, r.rests, 2)
			assert.NotContains(t, r.rests, ids[2])
		}
	})
	t.Run("a real pilot's", func(t *testing.T) {
		t.Parallel()
		r, ids := restingThree(t)
		r.people.records = []flight.Record{{ID: "real", AircraftType: "A320", ObservedAt: time.Now(),
			Ownship: contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -74.8, AltitudeFtMSL: 6000}}}
		r.descending = map[string]string{"real": "WEST"}
		r.clearStands(t.Context(), time.Now())
		assert.NotContains(t, r.rests, ids[2])
		assert.Len(t, r.rests, 2)
	})
	t.Run("a pilot loading in", func(t *testing.T) {
		t.Parallel()
		r, ids := restingThree(t)
		stand := r.gate(t, "Gate 1")
		r.pilotAt(motion.At(stand.LatitudeDeg, stand.LongitudeDeg), true, 0)
		r.clearStands(t.Context(), time.Now())
		assert.NotContains(t, r.rests, ids[0])
		assert.Len(t, r.rests, 2)
	})
}

// Aircraft at rest use up none of the fleet's fifty, and past sixty of them the one
// there longest goes.
func TestRestingAircraftLeaveTheFleetItsRoom(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe), restingNext(2, spawnedNoon+40*time.Minute, 7))
	require.NoError(t, r.tick(t.Context()))
	oldest := ""
	for i := range restingCap {
		id := aipilot.IDPrefix + "stand:" + string(rune('A'+i))
		r.fleet.add(id, motion.Parked(motion.At(45.05, -75+float64(i)/500), 0, 0, motion.PerformanceOf("BCS3")), "", "", nil, wire.TelemetrySnapshot{})
		r.fleet.rest(id)
		r.adopt(id, spawnedAs{Timetable: int64(1000 + i), Rest: &rest{Since: time.Now().Add(-time.Duration(i+3) * time.Minute)}})
		oldest = id
	}
	assert.Equal(t, 2, r.working(), "the arrival and the departure alone")
	assert.NotEmpty(t, r.flying(2))

	r.parkAt(t, 1, "Gate 4")
	assert.Len(t, r.rests, restingCap)
	assert.NotContains(t, r.rests, oldest)
	require.NoError(t, r.tick(t.Context()))
	assert.Equal(t, 1, r.working())
}

// A console that takes the fleet over has the resting aircraft as it was, and flies it on.
// One killed between boarding the next flight and letting the resting aircraft go leaves
// both, and only the flight stays.
func TestARestingAircraftIsHandedOver(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe), restingNext(2, spawnedNoon+time.Hour, restingAirframe))
	require.NoError(t, r.tick(t.Context()))
	id := r.parkAt(t, 1, "Gate 2")
	was, before := r.rests[id], r.roster.aircraft()[id]
	next := r.spawnedOnNext(t, "console-b")
	b := &spawnedRig{spawner: next.holder.spawner, console: next}
	r.console.holder.handOver(t.Context(), aipilot.ReasonConsoleStopping)
	require.Empty(t, r.rests)
	next.holder.tick(t.Context())
	require.Equal(t, []string{id}, b.cockpit.Aboard())
	assert.Equal(t, before, b.roster.aircraft()[id])
	assert.True(t, was.Since.Equal(b.rests[id].Since))
	assert.Equal(t, was.Next, b.rests[id].Next)
	assert.Zero(t, b.working())
	assert.False(t, b.fleet.flying(before.Callsign), "it is on nobody's frequency")

	at := time.Now().UTC().Add(11 * time.Minute)
	require.True(t, b.boardNext(t.Context(), id, b.rests[id], at))
	require.Len(t, b.cockpit.Aboard(), 2)
	b.flyOn(t.Context(), at, roomAfter([]motion.Point{worldWest}, 0))
	assert.Equal(t, []string{b.flying(2)}, b.cockpit.Aboard())
	assert.True(t, b.stands["WEST"]["Gate 2"])
}

// Nothing about a resting aircraft changes, so it is saved once and then seldom.
func TestARestingAircraftIsSavedSeldom(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe))
	require.NoError(t, r.tick(t.Context()))
	id := r.parkAt(t, 1, "Gate 2")
	savedAt := func() time.Time {
		saved, err := r.roster.store.Load(t.Context())
		require.NoError(t, err)
		for _, record := range saved {
			if record.FlightID == id {
				return record.SavedAt
			}
		}
		return time.Time{}
	}
	now := time.Now().Truncate(time.Millisecond)
	r.console.holder.savedResting = now
	for _, step := range []struct{ after, saved time.Duration }{{0, 0}, {saveEvery, 0}, {saveRestingEvery, saveRestingEvery}} {
		require.Empty(t, r.console.holder.save(t.Context(), now.Add(step.after)))
		assert.True(t, now.Add(step.saved).Equal(savedAt()), step.after)
	}
}

// An aircraft that goes on under another flight ID is drawn once at its stand.
func TestAnAircraftIsDrawnOnceAtItsStand(t *testing.T) {
	t.Parallel()
	r := restingRig(t, restingArrival(1, restingAirframe))
	drawn := traffic.NewMemoryStore(nil)
	r.fleet.drawn = drawn
	require.NoError(t, r.tick(t.Context()))
	r.fleet.draw(t.Context())
	id := r.parkAt(t, 1, "Gate 2")
	r.fleet.draw(t.Context())
	all, err := drawn.Participants(t.Context(), time.Now(), time.Minute)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, id, all[0].FlightID)
}
