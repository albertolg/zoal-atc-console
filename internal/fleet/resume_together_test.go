package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The two at O'Hare's 27L as they were handed over at minute 96 of kord/21:
// UAL2771 at the hold line, SKW5402 65 metres behind it and still to taxi there.
var (
	ual2771 = aipilot.Aircraft{FlightID: "ai:tt:378787:20261226", Callsign: "UAL2771", ICAOType: "B738"}
	skw5402 = aipilot.Aircraft{FlightID: "ai:tt:387383:20261226", Callsign: "SKW5402", ICAOType: "E75L"}

	holdLine27L = motion.At(41.984716, -87.91823)
	ual2771At   = motion.At(41.984774, -87.91823)
	skw5402At   = motion.At(41.98536, -87.918233)
)

// handedOver is an aircraft on a taxiway as the fleet kept it some time ago.
func handedOver(at motion.Point, ago time.Duration, route, holds []motion.Point) flownState {
	f := &motion.Flight{State: motion.State{Position: at, HeadingDeg: 179.8, AltitudeFt: 666, OnGround: true},
		Perf: motion.PerformanceOf("B738"), Phase: motion.PhaseStopped}
	f.Taxi(route, holds)
	return flownState{Flight: f.Snapshot(), Simulated: time.Now().Add(-ago), Origin: "KORD", Destination: "KATL"}
}

// saveKept keeps an aircraft as the last console left it.
func saveKept(t *testing.T, a aConsole, aircraft aipilot.Aircraft, flown flownState) {
	t.Helper()
	body, err := json.Marshal(kept{Aircraft: aircraft, Flown: flown, Radio: aipilot.Radio{Tuned: 121_675_000}})
	require.NoError(t, err)
	flownSave(t, a.holder.store, aircraft.FlightID, body, time.Now())
}

// metresBetween is how far apart two aircraft of a sky last were.
func metresBetween(t *testing.T, f *sky, a, b string) float64 {
	t.Helper()
	one, found := f.state(a)
	require.True(t, found, a)
	other, found := f.state(b)
	require.True(t, found, b)
	return motion.DistanceNM(one.Flight.State.Position, other.Flight.State.Position) * motion.MetresPerNM
}

// Aircraft are boarded one at a time, and a neighbour may not be this console's
// to board at all yet. It is there either way: SKW5402, boarded two seconds
// before UAL2771, was flown through it.
func TestAnAircraftTakenOverSeesTheNeighbourNotBoardedYet(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	_, other := newFlownConsole(t, prefix, "console-b")
	lease, err := other.Claim(t.Context(), ual2771.FlightID)
	require.NoError(t, err)
	route := []motion.Point{skw5402At, holdLine27L, motion.Destination(holdLine27L, 180, 0.3)}
	saveKept(t, a, skw5402, handedOver(skw5402At, 30*time.Second, route, []motion.Point{holdLine27L}))
	saveKept(t, a, ual2771, handedOver(ual2771At, 30*time.Second, route[1:], []motion.Point{holdLine27L}))

	a.holder.tick(t.Context())
	require.Equal(t, []string{skw5402.FlightID}, a.cockpit.Aboard())
	require.Equal(t, []string{skw5402.FlightID}, a.fleet.IDs(), "the other console's is not this one's to report")
	a.fleet.flyTo(time.Now().Add(Lead))
	assert.Greater(t, metresBetween(t, a.fleet, skw5402.FlightID, ual2771.FlightID), 50.0)

	require.NoError(t, other.Release(t.Context(), lease))
	a.holder.tick(t.Context())
	assert.ElementsMatch(t, []string{skw5402.FlightID, ual2771.FlightID}, a.cockpit.Aboard())
	assert.ElementsMatch(t, a.cockpit.Aboard(), a.fleet.IDs())
	a.fleet.flyTo(time.Now().Add(Lead))
	assert.Greater(t, metresBetween(t, a.fleet, skw5402.FlightID, ual2771.FlightID), 50.0)
}

// The first thing said of an aircraft taken over is where it is, not where it was saved.
// Said of one saved 16 s before, it put the aircraft back a mile for the next two seconds,
// on every position's picture.
func TestTheFirstReportOfAnAircraftTakenOverIsWhereItIs(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	route := []motion.Point{skw5402At, motion.Destination(skw5402At, 180, 2)}
	saveKept(t, a, skw5402, handedOver(skw5402At, 30*time.Second, route, nil))
	require.NoError(t, a.streams.EnsureGroup(t.Context(), gateway.TelemetryStream, "first"))
	a.holder.tick(t.Context())
	require.Equal(t, []string{skw5402.FlightID}, a.cockpit.Aboard())

	deliveries, err := a.streams.ReadNew(t.Context(), gateway.TelemetryStream, "first", "first", 1, 10*time.Second)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	var report gateway.TelemetryReport
	require.NoError(t, json.Unmarshal(deliveries[0].Event.Payload, &report))
	moved := motion.DistanceNM(skw5402At, motion.At(report.State.LatitudeDeg, report.State.LongitudeDeg)) * motion.MetresPerNM
	assert.Greater(t, moved, 50.0, "it taxied on for the half minute nobody flew it")
}

// An aircraft whose own lease lapsed is out of its cockpit for as long as it
// takes to let it go and board it again. The ones behind it still stop.
func TestAnAircraftLetGoIsStillInTheWay(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	route := []motion.Point{skw5402At, holdLine27L}
	saveKept(t, a, skw5402, handedOver(skw5402At, 0, route, route[1:]))
	saveKept(t, a, ual2771, handedOver(ual2771At, 0, route[1:], route[1:]))
	a.holder.tick(t.Context())
	require.Len(t, a.fleet.IDs(), 2)

	a.holder.letGo(t.Context(), []string{ual2771.FlightID}, "lease_lost", time.Now())
	assert.Equal(t, []string{skw5402.FlightID}, a.fleet.IDs())
	a.fleet.flyTo(time.Now().Add(30 * time.Second))
	assert.Greater(t, metresBetween(t, a.fleet, skw5402.FlightID, ual2771.FlightID), 50.0)

	a.holder.handOver(t.Context(), "fleet_lost")
	assert.False(t, a.fleet.has(ual2771.FlightID), "a console without the fleet flies nothing")
	assert.False(t, a.fleet.has(skw5402.FlightID))
}

// The seconds nobody flew a fleet are flown with every aircraft together, so
// each ends where it would have been with no handover at all, however far apart
// they had been saved.
func TestAFleetTakenOverIsWhereItWouldHaveBeen(t *testing.T) {
	leaderAt := motion.At(41.99, -87.91)
	followerAt := motion.Destination(leaderAt, 0, 90/motion.MetresPerNM)
	end := motion.Destination(leaderAt, 180, 1)
	now := time.Now()
	taxi := func(at motion.Point) flownState {
		s := handedOver(at, 0, []motion.Point{at, end}, nil)
		s.Simulated = now
		return s
	}
	leader, follower := taxi(leaderAt), taxi(followerAt)
	never := newSky(&nowhere{}, nil)
	require.NoError(t, never.resume("ai:leader", &leader, nil))
	require.NoError(t, never.resume("ai:follower", &follower, nil))
	step := func(f *sky, from, to int) {
		for i := from; i < to; i++ {
			f.flyTo(now.Add(time.Duration(i+1) * f.every))
		}
	}
	step(never, 0, 40)
	savedFollower, _ := never.state("ai:follower")
	step(never, 40, 52)
	savedLeader, _ := never.state("ai:leader")
	step(never, 52, 400)

	over := newSky(&nowhere{}, nil)
	over.expect(map[string]keptFlight{"ai:follower": {flown: savedFollower, saved: []byte("f")},
		"ai:leader": {flown: savedLeader, saved: []byte("l")}}, nil)
	over.flyTo(now.Add(400 * over.every))
	for _, id := range []string{"ai:leader", "ai:follower"} {
		was, _ := never.state(id)
		is, _ := over.state(id)
		assert.Less(t, motion.DistanceNM(was.Flight.State.Position, is.Flight.State.Position)*motion.MetresPerNM, 5.0, id)
	}
	assert.Greater(t, metresBetween(t, over, "ai:leader", "ai:follower"), 50.0)
}

// An unclaimed aircraft flies on from its save until there is a newer one, is
// taken as it is by the console that boards it, and is gone once the fleet no
// longer keeps it. Nobody here draws it.
func TestAnUnclaimedAircraftFollowsItsSaves(t *testing.T) {
	drawn := traffic.NewMemoryStore(nil)
	f := newSky(&nowhere{}, drawn)
	route := []motion.Point{skw5402At, motion.Destination(skw5402At, 180, 1)}
	const id = "ai:kept"
	first := handedOver(skw5402At, 20*time.Second, route, nil)
	first.Who = traffic.Participant{FlightID: id, Callsign: "SKW5402"}
	at := func() motion.Point {
		s, found := f.state(id)
		require.True(t, found)
		return s.Flight.State.Position
	}
	f.expect(map[string]keptFlight{id: {flown: first, saved: []byte("first")}}, nil)
	f.flyTo(time.Now())
	moved := at()
	require.NotEqual(t, skw5402At, moved)
	f.expect(map[string]keptFlight{id: {flown: first, saved: []byte("first")}}, nil)
	assert.Equal(t, moved, at(), "the same save says nothing new")
	f.draw(t.Context())
	all, err := drawn.Participants(t.Context(), time.Now(), time.Minute)
	require.NoError(t, err)
	assert.Empty(t, all)

	second := handedOver(ual2771At, 0, route, nil)
	f.expect(map[string]keptFlight{id: {flown: second, saved: []byte("second")}}, nil)
	assert.Equal(t, ual2771At, at())
	require.NoError(t, f.resume(id, &first, []byte("first")))
	assert.Equal(t, skw5402At, at(), "boarded from what was saved last, whatever was expected")
	assert.Equal(t, []string{id}, f.IDs())
	f.expect(nil, nil)
	assert.True(t, f.has(id), "aboard, it is this console's own")

	f.unclaim(id)
	f.expect(nil, nil)
	assert.False(t, f.has(id))
}

// A console that has just taken the fleet has seen no real pilot yet, and flies
// its taxis through every second they missed. It looks first, and one that
// cannot look waits for the next tick.
func TestAircraftTakenOverSeeTheRealPilots(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	away := errors.New("redis is away")
	a.holder.look = func(context.Context) ([]motion.Neighbour, error) { return nil, away }
	route := []motion.Point{skw5402At, holdLine27L}
	saveKept(t, a, skw5402, handedOver(skw5402At, 30*time.Second, route, nil))
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	require.Empty(t, a.cockpit.Aboard())
	require.False(t, a.fleet.has(skw5402.FlightID))

	a.holder.look = func(context.Context) ([]motion.Neighbour, error) {
		return []motion.Neighbour{{Piloted: true, State: motion.State{Position: ual2771At, HeadingDeg: 179.8, OnGround: true}}}, nil
	}
	a.holder.tick(t.Context())
	require.Equal(t, []string{skw5402.FlightID}, a.cockpit.Aboard())
	a.fleet.flyTo(time.Now().Add(Lead))
	is, _ := a.fleet.state(skw5402.FlightID)
	assert.Greater(t, motion.DistanceNM(is.Flight.State.Position, ual2771At)*motion.MetresPerNM, 50.0)
}

// One aircraft that cannot be read costs only itself: the others are flown on
// with each other in sight.
func TestAKeptAircraftThatCannotBeReadCostsTheOthersNothing(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	route := []motion.Point{skw5402At, holdLine27L}
	saveKept(t, a, skw5402, handedOver(skw5402At, 30*time.Second, route, nil))
	saveKept(t, a, ual2771, handedOver(ual2771At, 30*time.Second, route[1:], route[1:]))
	flownSave(t, a.holder.store, "ai:tt:1:20261226", []byte("not json"), time.Now())
	a.holder.tick(t.Context())
	assert.ElementsMatch(t, []string{skw5402.FlightID, ual2771.FlightID}, a.cockpit.Aboard())
	a.fleet.flyTo(time.Now().Add(Lead))
	assert.Greater(t, metresBetween(t, a.fleet, skw5402.FlightID, ual2771.FlightID), 50.0)
}
