package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// spawnedNoon is the time of day most of the spawner's tests read the
// timetable at, whatever the hour they are run.
const spawnedNoon = 12 * time.Hour

// spawnedRig is a whole spawner over the test world, as Start wires it, with
// the stores it shares with every other console.
type spawnedRig struct {
	*spawner
	console aConsole
	prefix  string
	client  *redisstore.Client
	people  *recorded
	claims  *redisstore.ClaimStore
	holds   *redisstore.StandStore
	cleared *redisstore.StripStore
	pool    *redisstore.BeaconStore
}

// spawnedOver is a spawner whose timetable reads the time of day given now.
func spawnedOver(t *testing.T, tod time.Duration, flights ...worldFlight) *spawnedRig {
	t.Helper()
	prefix := redistest.Prefix(t)
	client := spawnedClient(t, prefix)
	claims, err := redisstore.NewClaimStore(client, "traffic-flown", flownFor)
	require.NoError(t, err)
	away, err := redisstore.NewClaimStore(client, "traffic-flown", awayFor)
	require.NoError(t, err)
	console := newConsole(t, prefix, "console-a")
	console.holder.tick(t.Context())
	require.True(t, console.holder.Holding())
	r := &spawnedRig{console: console, prefix: prefix, client: client, people: &recorded{}, claims: claims,
		holds: redisstore.NewStandStore(client), cleared: redisstore.NewStripStore(client), pool: redisstore.NewBeaconStore(client)}
	now := time.Now().UTC()
	r.spawner = &spawner{
		day: worldTimetable(t, flights...), data: worldData(t, client),
		flights: flight.New(r.people, holding{"real": true}, flight.FlightsConfig{}),
		cockpit: console.cockpit, pilots: console.pilots, fleet: console.fleet,
		plans: redisstore.NewFlightPlanStore(client, 0), sizes: aircraft.FAACharacteristics(),
		codes: r.pool, standHolds: r.holds, strips: r.cleared, claims: claims, away: away, console: "console-a",
		roster: console.holder.roster, log: slog.New(slog.DiscardHandler),
		shift: ((tod-timetable.TimeOfDay(now))%timetable.Day + timetable.Day) % timetable.Day,
	}
	r.reset()
	console.holder.spawner = r.spawner
	t.Cleanup(func() {
		for _, id := range r.cockpit.Aboard() {
			_ = r.cockpit.Leave(context.Background(), id, "test_over")
		}
	})
	return r
}

func spawnedClient(t *testing.T, prefix string) *redisstore.Client {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// lost is a client of the rig's Redis that has gone away: everything asked of
// it fails.
func (r *spawnedRig) lost(t *testing.T) *redisstore.Client {
	t.Helper()
	client := spawnedClient(t, r.prefix)
	require.NoError(t, client.Close())
	return client
}

// lostData is the rig's published data on a Redis that goes away before any
// of it is read.
func (r *spawnedRig) lostData(t *testing.T) published {
	t.Helper()
	client := spawnedClient(t, r.prefix)
	dataset, err := navdata.Open(t.Context(), redisstore.NewNavdataStore(client, 0, 0))
	require.NoError(t, err)
	directory, err := routing.NewDirectory(dataset, routing.DirectoryConfig{})
	require.NoError(t, err)
	require.NoError(t, client.Close())
	return published{dataset: dataset, directory: directory}
}

// pilotAt puts the one real pilot somewhere, on a channel.
func (r *spawnedRig) pilotAt(at motion.Point, onGround bool, channel contract.FrequencyHz) {
	r.people.records = []flight.Record{{ID: "real", ActiveFrequencyHz: channel, ObservedAt: time.Now(),
		Ownship: contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, OnGround: onGround}}}
}

// flying is the flight ID a timetable flight is flown under here, "" for one
// that is not flown.
func (r *spawnedRig) flying(id int64) string {
	for flightID, flown := range r.spawned {
		if flown == id {
			return flightID
		}
	}
	return ""
}

// claimed is whether some console has a day's flight.
func (r *spawnedRig) claimed(t *testing.T, flightID string) bool {
	t.Helper()
	won, err := r.claims.Claim(t.Context(), flightID, "asking")
	require.NoError(t, err)
	if won {
		require.NoError(t, r.claims.Unclaim(t.Context(), flightID))
	}
	return !won
}

// heldBy is who the stand authority holds one of West's stands for.
func (r *spawnedRig) heldBy(t *testing.T, stand string) (contract.StandHold, bool) {
	t.Helper()
	held, free, err := r.holds.Hold(t.Context(), contract.StandHold{Facility: "WEST", Stand: stand, FlightID: "asking",
		Until: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	if free {
		require.NoError(t, r.holds.Release(t.Context(), "WEST", stand, "asking"))
	}
	return held, !free
}

// change alters a flown flight as its motion would.
func (r *spawnedRig) change(flightID string, to func(*flown)) {
	r.fleet.mu.Lock()
	defer r.fleet.mu.Unlock()
	to(r.fleet.flights[flightID])
}

// named is the flight ID a departure still to come is boarded under.
func (r *spawnedRig) named(f timetable.Flight, now time.Time) string {
	return timetableFlightID(f, now, f.Takeoff-r.timeOfDay(now))
}

// spawnedDeparture is a flight from West to East over both fixes.
func spawnedDeparture(id int64, takeoff time.Duration) worldFlight {
	return worldFlight{ID: id, Callsign: fmt.Sprintf("ACA%d", id), ICAOType: "BCS3",
		Origin: "WEST", Destination: "EAST", Takeoff: takeoff, Duration: time.Hour, CruiseFt: 21000,
		DepartureRunway: "07", ArrivalRunway: "25", Route: " ALPHA DCT BRAVO "}
}

// spawnedAloft is that flight half an hour out at noon, level at a place it
// stays at, its crew's altitude set to 19,000 feet.
func spawnedAloft(id int64, at motion.Point, altitudeFt int) worldFlight {
	f := spawnedDeparture(id, spawnedNoon-30*time.Minute)
	sample := func(after int) []any {
		return []any{after, at.LatitudeDeg, at.LongitudeDeg, altitudeFt, 420, 90, 0, 19000}
	}
	f.Track = [][]any{sample(0), sample(3600)}
	return f
}

// spawnedLostFlights is a flight store that cannot be read.
type spawnedLostFlights struct{ flight.Store }

func (*spawnedLostFlights) List(context.Context) ([]flight.Record, error) {
	return nil, errors.New("redis down")
}

// spawnedRival is a claim on every flight, held by another console.
type spawnedRival struct{ asked []string }

func (c *spawnedRival) Claim(_ context.Context, name, _ string) (bool, error) {
	c.asked = append(c.asked, name)
	return false, nil
}

func (*spawnedRival) Unclaim(context.Context, string) error { return nil }

// A departure of the next fifty minutes is found parked at a gate
// of a field a pilot is at, on Clearance Delivery, with its plan filed and its
// gate held in the authority Ground reads. One that could no longer make its
// slot and one further off are not there.
func TestADepartureOfThePilotsFieldStandsAtAGateItHolds(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+40*time.Minute),
		spawnedDeparture(2, spawnedNoon+4*time.Minute), spawnedDeparture(3, spawnedNoon+51*time.Minute))
	r.pilotAt(worldWest, true, 121_900_000)
	started := time.Now()
	require.NoError(t, r.tick(t.Context()))

	flightID := r.flying(1)
	require.NotEmpty(t, flightID)
	assert.Equal(t, []string{flightID}, r.cockpit.Aboard())
	assert.Equal(t, contract.FrequencyHz(121_300_000), r.cockpit.Tuned(flightID), "about to call for its clearance")

	as, found := r.record(flightID)
	require.True(t, found)
	assert.Equal(t, int64(1), as.Timetable)
	require.Equal(t, "WEST", as.Stand[0])
	west, _, err := r.data.dataset.Airport(t.Context(), "WEST")
	require.NoError(t, err)
	stand, ok := chooseStand(west.Stands, as.Stand[1], nil)
	require.True(t, ok)
	state, _ := r.fleet.state(flightID)
	assert.Equal(t, motion.PhaseParked, state.Flight.Phase)
	assert.Less(t, motion.DistanceNM(motion.At(stand.LatitudeDeg, stand.LongitudeDeg),
		motion.NoseGear(state.Flight.State, state.Flight.Perf))*motion.MetresPerNM, 0.01, "its nose gear on the stand's point")
	assert.Equal(t, "WEST", state.Base.AirportID)
	assert.Equal(t, 1200, state.Base.TransponderCode, "no code until Delivery gives one")

	held, isHeld := r.heldBy(t, as.Stand[1])
	require.True(t, isHeld)
	assert.Equal(t, flightID, held.FlightID)
	assert.WithinDuration(t, started.Add(40*time.Minute), held.Until, 30*time.Second, "a quarter of an hour past off-block")

	plan, filed, err := r.plans.Get(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, filed)
	assert.Equal(t, []string{"WEST", "EAST", "ALPHA DCT BRAVO", "07", "25", "timetable"},
		[]string{plan.Origin, plan.Destination, plan.Route, plan.DepartureRunway, plan.ArrivalRunway, plan.Source})
	require.Len(t, plan.Fixes, 2)
	assert.Equal(t, "ALPHA", plan.Fixes[0].Ident)
	assert.Equal(t, "BRAVO", plan.Fixes[1].Ident)

	assert.True(t, r.claimed(t, flightID), "no other console flies it today")
	assert.Contains(t, r.roster.aircraft(), flightID, "kept for the console that flies it on")

	require.NoError(t, r.tick(t.Context()))
	assert.Len(t, r.cockpit.Aboard(), 1, "boarded once")
}

// spawnedPair is two departures of West, five minutes apart and both at their
// gates.
func spawnedPair(t *testing.T) (r *spawnedRig, first, second string) {
	t.Helper()
	r = spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute), spawnedDeparture(2, spawnedNoon+35*time.Minute))
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	first, second = r.flying(1), r.flying(2)
	require.NotEmpty(t, first)
	require.NotEmpty(t, second)
	return r, first, second
}

// Two departures of one field are two aircraft at two gates, each with an
// address of its own in the block the fleet's aircraft are given.
func TestTwoDeparturesOfAFieldShareNeitherGateNorAddress(t *testing.T) {
	t.Parallel()
	r, a, b := spawnedPair(t)
	assert.NotEqual(t, r.standOf[a], r.standOf[b])
	aboard := r.roster.aircraft()
	assert.NotEqual(t, aboard[a].ModeS, aboard[b].ModeS)
	for _, id := range []string{a, b} {
		assert.Greater(t, aboard[id].ModeS, aiModeSBase)
	}
}

// Ten to midnight, a departure of twenty past is half an hour ahead, not
// yesterday's; ten past midnight, one that left at half past eleven has been
// in the air for forty minutes. Both are named for the day they take off.
func TestTheSpawnerFliesTheTimetableAcrossMidnight(t *testing.T) {
	t.Parallel()
	t.Run("a departure of tomorrow", func(t *testing.T) {
		const takeoff = 20 * time.Minute
		r := spawnedOver(t, 23*time.Hour+50*time.Minute, spawnedDeparture(1, takeoff))
		r.pilotAt(worldWest, true, 0)
		leaves := time.Now().Add(30 * time.Minute)
		require.NoError(t, r.tick(t.Context()))
		flightID := r.flying(1)
		require.NotEmpty(t, flightID)
		held, isHeld := r.heldBy(t, r.standOf[flightID][1])
		require.True(t, isHeld)
		assert.WithinDuration(t, leaves, held.Until, 30*time.Second)
		assert.Equal(t, "ai:tt:1:"+held.Until.UTC().Format("20060102"), flightID)
	})
	t.Run("a flight of yesterday", func(t *testing.T) {
		at := motion.At(45, -74.76)
		f := spawnedAloft(2, at, 9000)
		f.Takeoff = 23*time.Hour + 30*time.Minute
		// Halfway along a climb, so where it is says how long it has flown.
		f.Track[0][3], f.Track[1][3] = 6000, 15000
		r := spawnedOver(t, 10*time.Minute, f)
		r.pilotAt(worldWest, true, 0)
		left := time.Now().Add(-40 * time.Minute)
		require.NoError(t, r.tick(t.Context()))
		flightID := r.flying(2)
		require.NotEmpty(t, flightID)
		// The tick is moments after left was read, so a run in the half minute
		// before midnight may see either date.
		assert.Contains(t, []string{"ai:tt:2:" + left.UTC().Format("20060102"),
			"ai:tt:2:" + left.Add(30*time.Second).UTC().Format("20060102")}, flightID)
		state, _ := r.fleet.Position(flightID)
		assert.InDelta(t, 12000, state.AltitudeFt, 100, "forty minutes into its hour")
	})
}

// Near a pilot everything recorded in the air is flown from where it was, but
// not one near the ground at either end, one whose track cannot be read, or
// one thirty miles away that nobody hears.
func TestTheAircraftInTheAirAroundAPilotAreFlown(t *testing.T) {
	t.Parallel()
	near := motion.At(45, -74.76)
	unreadable := spawnedAloft(3, near, 9000)
	unreadable.Track = [][]any{{0, 45.0, -74.76, 9000}}
	r := spawnedOver(t, spawnedNoon, spawnedAloft(1, near, 9000), spawnedAloft(2, near, 1000), unreadable,
		spawnedAloft(4, motion.At(45, -76.2), 9000))
	r.pilotAt(worldWest, true, 121_900_000)
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(1)
	require.NotEmpty(t, flightID)
	assert.Equal(t, []string{flightID}, r.cockpit.Aboard())
	state, _ := r.fleet.Position(flightID)
	assert.Equal(t, near, state.Position)
}

// A pilot on the centre's channel hears it past the bubble and out to eighty
// miles, so the flights on it there are flown; a pilot on another channel
// hears none of them, and nobody hears one beyond the ring.
func TestAFlightAPilotHearsIsFlownBeyondTheBubble(t *testing.T) {
	heard, beyond := spawnedAloft(1, motion.At(45, -76.2), 9000), spawnedAloft(2, motion.At(45, -77.2), 9000)
	r := spawnedOver(t, spawnedNoon, heard, beyond)
	r.pilotAt(worldWest, false, 121_900_000)
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.cockpit.Aboard(), "nobody is listening to the centre")

	r.pilotAt(worldWest, false, worldCentre)
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(1)
	require.NotEmpty(t, flightID)
	assert.Equal(t, []string{flightID}, r.cockpit.Aboard())
	assert.Equal(t, worldCentre, r.cockpit.Tuned(flightID))
}

// At Denver (kden/14, 31 December) 52 arrivals were held out by a full centre
// channel and most of that time nothing said so. It is logged once for each flight,
// however often it is asked about, and the flight is flown when there is room.
func TestAFlightHeldOutByAFullChannelIsLoggedOnce(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedAloft(1, motion.At(45, -76.2), 9000))
	log := &startedLog{}
	r.log = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.pilotAt(worldWest, false, worldCentre)
	for i := range channelCap {
		r.others = append(r.others, whereabouts{FlightID: fmt.Sprintf("ai:other:%d", i), At: worldWest, Tuned: worldCentre})
	}
	for range 3 {
		require.NoError(t, r.tick(t.Context()))
	}
	assert.Empty(t, r.cockpit.Aboard())
	assert.Equal(t, 1, strings.Count(log.text.String(), "traffic flight left out"))
	assert.True(t, log.says("callsign=ACA1", "reason=channel_full", "frequency_hz=132450000"))

	r.others = r.others[1:]
	require.NoError(t, r.tick(t.Context()))
	assert.NotEmpty(t, r.flying(1))
}

// The channel a flight would be on is worked out from where it is once a
// minute rather than every tick, and one nobody has asked about for a minute
// is forgotten.
func TestTheChannelAFlightWouldBeOnIsKeptForAMinute(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	now := time.Now()
	altitude := 9000
	inside := timetable.Point{LatDeg: 45, LonDeg: -76.2, AltFt: &altitude}
	outside := timetable.Point{LatDeg: 55, LonDeg: -76.2, AltFt: &altitude}
	f := spawnedDeparture(1, 0).Flight
	other := spawnedDeparture(2, 0).Flight
	assert.Equal(t, worldCentre, r.tunedTo(t.Context(), f, inside, now))
	assert.Equal(t, worldCentre, r.tunedTo(t.Context(), other, inside, now))
	assert.Equal(t, worldCentre, r.tunedTo(t.Context(), f, outside, now.Add(tunedFor-time.Second)))
	assert.Zero(t, r.tunedTo(t.Context(), f, outside, now.Add(tunedFor)), "outside every controller's airspace")
	assert.NotContains(t, r.tunedAt, other.ID)

	assert.Zero(t, (&spawner{}).tunedTo(t.Context(), f, inside, now), "no published airspace, no channel")
}

// A flight another console flies is left to it for a minute before it is
// asked about again, on the ground and in the air alike.
func TestAFlightAnotherConsoleFliesIsNotAskedForEveryTick(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute), spawnedAloft(2, motion.At(45, -74.76), 9000))
	rival := &spawnedRival{}
	r.spawner.claims = rival
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	require.NoError(t, r.tick(t.Context()))
	assert.Len(t, rival.asked, 2, "each asked for once")
	assert.Empty(t, r.cockpit.Aboard())
	assert.Empty(t, r.fleet.IDs())
}

// A pilot elsewhere with a full sky takes no departure from this one's field.
func TestAnotherPilotsFullSkyLeavesThisFieldItsDepartures(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute))
	r.pilotAt(worldWest, true, 0)
	far := motion.Destination(worldWest, 0, 900)
	r.people.records = append(r.people.records, flight.Record{ID: "elsewhere", ObservedAt: time.Now(),
		Ownship: contract.AircraftState{LatitudeDeg: far.LatitudeDeg, LongitudeDeg: far.LongitudeDeg, OnGround: true}})
	for i := range fleetCap + 9 {
		state := motion.State{Position: far, AltitudeFt: 20000, GroundspeedKts: 400}
		r.fleet.add(fmt.Sprintf("ai:op:FAR%d", i), motion.Airborne(state, motion.PerformanceOf("BCS3")), "", "", nil, wire.TelemetrySnapshot{})
	}
	require.NoError(t, r.tick(t.Context()))
	assert.NotEmpty(t, r.flying(1))
}

// A full fleet boards no more departures.
func TestAFullFleetBoardsNoDeparture(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute))
	r.pilotAt(worldWest, true, 0)
	for i := range fleetCap {
		state := motion.State{Position: worldEast, AltitudeFt: 20000, GroundspeedKts: 400}
		r.fleet.add(fmt.Sprintf("ai:op:FULL%d", i), motion.Airborne(state, motion.PerformanceOf("BCS3")), "", "", nil, wire.TelemetrySnapshot{})
	}
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.flying(1))

	r.fleet.remove("ai:op:FULL0")
	require.NoError(t, r.tick(t.Context()))
	assert.NotEmpty(t, r.flying(1), "there is room for one again")
}

// An aircraft that leaves again under the callsign it came in with waits for its
// own arrival. Two of N77NG were on one frequency at Los Angeles.
func TestACallsignIsFlownOnceAtATime(t *testing.T) {
	first, second := spawnedDeparture(1, spawnedNoon+30*time.Minute), spawnedDeparture(2, spawnedNoon+35*time.Minute)
	second.Callsign = first.Callsign
	r := spawnedOver(t, spawnedNoon, first, second)
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	flying := r.flying(1)
	require.NotEmpty(t, flying)
	assert.Empty(t, r.flying(2))

	require.NoError(t, r.cockpit.Leave(t.Context(), flying, "parked"))
	r.fleet.remove(flying)
	require.NoError(t, r.tick(t.Context()))
	assert.NotEmpty(t, r.flying(2), "the callsign is free again")
}

// A tick that cannot read who is flying, or the timetable, says so, and lets
// go of nobody it could not look for.
func TestATickThatCannotReadSaysSo(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute))
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	require.NotEmpty(t, r.flying(1))

	known := r.flights
	r.flights = flight.New(&spawnedLostFlights{}, holding{}, flight.FlightsConfig{})
	require.Error(t, r.tick(t.Context()))
	assert.NotEmpty(t, r.flying(1), "nobody knows the pilot has gone")

	r.flights = known
	require.NoError(t, r.day.Close())
	require.Error(t, r.tick(t.Context()))
	assert.Empty(t, r.departures(t.Context(), []motion.Point{worldWest}, r.clock(time.Now())))
}

// With no airports to read there is no field to leave from, and a flight
// already flown today leaves nowhere twice.
func TestTheDeparturesNearAPilot(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute), spawnedDeparture(2, spawnedNoon+35*time.Minute))
	at := r.clock(time.Now())
	near := []motion.Point{worldWest}
	require.Len(t, r.departures(t.Context(), near, at), 2)
	assert.Empty(t, r.departures(t.Context(), []motion.Point{worldEast}, at), "West is eighty miles from there")
	r.flown[1] = true
	leaving := r.departures(t.Context(), near, at)
	require.Len(t, leaving, 1)
	assert.Equal(t, int64(2), leaving[0].ID)
	r.data = r.lostData(t)
	assert.Empty(t, r.departures(t.Context(), near, at))
}

// A route starts where the flight does, or where the flight is when nobody
// publishes its origin, and a console with no published data files none.
func TestTheFiledRouteStartsWhereTheFlightDoes(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	f := spawnedDeparture(1, 0).Flight
	for _, origin := range []string{"WEST", "ZZZZ"} {
		f.Origin = origin
		fixes := r.route(t.Context(), f, worldEast)
		require.Len(t, fixes, 2, origin)
		assert.Equal(t, "ALPHA", fixes[0].Ident)
		assert.InDelta(t, -74.5, fixes[0].LonDeg, 1e-6)
	}
	assert.Equal(t, &worldWest, r.airportPoint(t.Context(), "WEST"))
	assert.Nil(t, r.airportPoint(t.Context(), "ZZZZ"))
	assert.Nil(t, (&spawner{}).route(t.Context(), f, worldEast))
	assert.Nil(t, (&spawner{}).airportPoint(t.Context(), "WEST"))
}

// spawnedBare is a field with a stand and no frequency, outside the centre's
// airspace too: a centre works the clearances of a field that has nobody.
const spawnedBare = `1    300 0 0 BARE Bare Field
1302 icao_code BARE
1302 datum_lat 45.0
1302 datum_lon -60.0
100 45.72 1 0 0.25 0 3 0  07 45.0000 -60.0100 0 0 3 0 0 0 25 45.0000 -59.9900 0 0 3 0 0 0
1300 45.0025 -60.0125 90 gate jets Gate 1
1301 C airline
`

// spawnedTerminal is West's own terminal airspace.
const spawnedTerminal = `CONTROLLER
NAME WEST TERMINAL
FACILITY_ID WEST
ROLE tracon
FREQ 12450
AIRSPACE_POLYGON_BEGIN     0 15000
POINT 45.500000 -75.500000
POINT 45.500000 -74.500000
POINT 44.500000 -74.500000
POINT 44.500000 -75.500000
AIRSPACE_POLYGON_END
CONTROLLER_END
`

// spawnedWiderWorld is the test world with a field that publishes no
// frequency, and West with its own departure position and terminal airspace.
func spawnedWiderWorld(t *testing.T) published {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"Global Scenery/Global Airports/Earth nav data/apt.dat": strings.Replace(
			strings.TrimSuffix(worldAirports, "99\n")+spawnedBare+"99\n",
			"1054 118800 TWR\n", "1054 118800 TWR\n1056 124500 DEP\n", 1),
		"Custom Data/cycle.json":                           `{"cycle":"2608","revision":"1","name":"X-Plane 12"}`,
		"Custom Data/earth_fix.dat":                        worldFixes,
		"Custom Data/1200 atc data/Earth nav data/atc.dat": strings.TrimSuffix(worldFacilities, "99\n") + "\n" + spawnedTerminal + "99\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	return installed(t, worldRedis(t), root)
}

// A departure with nowhere to stand, nobody to call, or a field that cannot
// be read is not boarded, and is not claimed: another console may do better.
func TestADepartureWithNowhereToStartIsNotBoarded(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	whole, wider, lost := r.data, spawnedWiderWorld(t), r.lostData(t)
	for _, c := range []struct {
		name, origin string
		data         published
	}{
		{"a field nobody publishes", "ZZZZ", whole},
		{"a field with no stands", "EAST", whole},
		{"a field with no frequency", "BARE", wider},
		{"a field that cannot be read", "WEST", lost},
		{"positions that cannot be read", "WEST", published{dataset: whole.dataset, directory: lost.directory}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r.data = c.data
			f := spawnedDeparture(1, spawnedNoon+30*time.Minute).Flight
			f.Origin = c.origin
			now := time.Now().UTC()
			r.flyDeparture(t.Context(), f, now)
			assert.Empty(t, r.fleet.IDs())
			assert.False(t, r.claimed(t, r.named(f, now)))
		})
	}
}

// A departure that could not be boarded gives back all it had taken: its
// claim, its gate and its place in the fleet. It is not flown, so the next
// tick may try again.
func TestADepartureThatIsNotBoardedGivesBackWhatItTook(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute))
	r.pilotAt(worldWest, true, 0)
	f := r.departures(t.Context(), []motion.Point{worldWest}, r.clock(time.Now()))[0]
	now := time.Now().UTC()
	flightID := r.named(f, now)
	nothingKept := func(t *testing.T) {
		t.Helper()
		assert.Empty(t, r.fleet.IDs())
		assert.Empty(t, r.flying(1))
		assert.False(t, r.flown[1])
		assert.False(t, r.claimed(t, flightID))
		for _, stand := range []string{"Gate 1", "Gate 2", "Gate 3", "Gate 4"} {
			_, held := r.heldBy(t, stand)
			assert.False(t, held, stand)
		}
	}

	plans := r.plans
	r.plans = redisstore.NewFlightPlanStore(r.lost(t), 0)
	r.flyDeparture(t.Context(), f, now)
	nothingKept(t)
	r.standHolds = nil
	r.flyDeparture(t.Context(), f, now)
	nothingKept(t)
	r.plans, r.standHolds = plans, r.holds

	// The flight's own lease is another console's.
	other := newConsole(t, r.prefix, "console-b")
	require.NoError(t, other.cockpit.Board(t.Context(), aipilot.Aircraft{FlightID: flightID, Callsign: "ACA1"},
		func(time.Time) wire.TelemetrySnapshot { return wire.TelemetrySnapshot{} }))
	r.flyDeparture(t.Context(), f, now)
	nothingKept(t)
	require.NoError(t, other.cockpit.Leave(t.Context(), flightID, "test"))

	r.flyDeparture(t.Context(), f, now)
	assert.Equal(t, flightID, r.flying(1), "nothing in the way now")
}

// A flight that has left the bubble goes quiet: its session ends, its gate
// goes back to Ground and to the next departure, and nothing of it is kept.
// It has been flown today, so a pilot coming back does not meet it again.
func TestAFlightThatLeftTheBubbleIsLetGoForTheDay(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute))
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(1)
	require.NotEmpty(t, flightID)
	stand := r.standOf[flightID][1]
	require.Empty(t, r.console.holder.save(t.Context(), time.Now()))
	require.NotNil(t, keptSpawned(t, r.console, flightID))

	r.people.records = nil
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.cockpit.Aboard())
	assert.Empty(t, r.fleet.IDs())
	_, found := r.record(flightID)
	assert.False(t, found)
	_, minded := r.console.pilots.Snapshot(flightID)
	assert.False(t, minded, "nobody is flying it")
	_, held := r.heldBy(t, stand)
	assert.False(t, held)
	assert.False(t, r.stands["WEST"][stand])
	assert.NotContains(t, r.roster.aircraft(), flightID)
	saved, err := r.roster.store.Load(t.Context())
	require.NoError(t, err)
	assert.Empty(t, saved, "no console flies it on")
	assert.Equal(t, []string{"ai_left_the_bubble"}, spawnedEndings(t, r.console.streams))

	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.cockpit.Aboard())
}

// spawnedEndings is why each session ended, in order.
func spawnedEndings(t *testing.T, streams *redisstore.Streams) []string {
	t.Helper()
	require.NoError(t, streams.EnsureGroup(t.Context(), flight.SessionEndedStream, "test"))
	deliveries, err := streams.ReadNew(t.Context(), flight.SessionEndedStream, "test", "t", 16, 50*time.Millisecond)
	require.NoError(t, err)
	var reasons []string
	for _, d := range deliveries {
		require.Equal(t, event.TypeFlightSessionEnded, d.Event.Type)
		var ended flight.SessionEnded
		require.NoError(t, json.Unmarshal(d.Event.Payload, &ended))
		reasons = append(reasons, ended.Reason)
	}
	return reasons
}

// Fifty miles out a flight goes on for as long as a pilot is on its channel.
func TestAFlightOutsideTheBubbleIsKeptWhileAPilotHearsIt(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedAloft(1, motion.At(45, -74.76), 9000))
	r.pilotAt(worldWest, false, worldCentre)
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(1)
	require.NotEmpty(t, flightID)
	r.change(flightID, func(f *flown) { f.flight.State.Position = motion.At(45, -76.2) })

	now := time.Now()
	r.letGo(t.Context(), []realPilot{{Position: worldWest, Channel: worldCentre}}, now)
	assert.Equal(t, flightID, r.flying(1))
	r.letGo(t.Context(), []realPilot{{Position: worldWest, Channel: 121_900_000}}, now)
	assert.Empty(t, r.flying(1), "nobody hears it now")
}

// An arrival stands two minutes at the end of its flight, and a departure
// waiting at its gate, which stands as still, has not flown yet.
func TestAnArrivalStandsTwoMinutesBeforeItGoes(t *testing.T) {
	t.Parallel()
	r, arrived, waiting := spawnedPair(t)
	r.stand(t, arrived, true)

	here := []realPilot{{Position: worldWest}}
	stopped := time.Now().UTC()
	r.letGo(t.Context(), here, stopped)
	as, found := r.record(arrived)
	require.True(t, found)
	assert.Equal(t, stopped, as.Stopped, "kept, so the next console lets it go when this one would have")
	r.letGo(t.Context(), here, stopped.Add(parkedFor-time.Second))
	assert.Contains(t, r.cockpit.Aboard(), arrived)
	r.letGo(t.Context(), here, stopped.Add(parkedFor))
	assert.Equal(t, []string{waiting}, r.cockpit.Aboard())
	assert.Equal(t, []string{"ai_parked"}, spawnedEndings(t, r.console.streams))
}

// An arrival standing off the runway for its taxi is not at the end of its
// flight. Three at Los Angeles were taken away two minutes after they cleared
// the runway, with their taxi on its way to them. It goes only when nobody has
// moved it for half an hour, counted again from every stop.
func TestAnArrivalWaitingToTaxiInIsNotLetGo(t *testing.T) {
	t.Parallel()
	r, arrived, _ := spawnedPair(t)
	r.stand(t, arrived, false)

	here := []realPilot{{Position: worldWest}}
	stopped := time.Now().UTC()
	r.letGo(t.Context(), here, stopped)
	r.letGo(t.Context(), here, stopped.Add(2*parkedFor))
	assert.Contains(t, r.cockpit.Aboard(), arrived)

	r.change(arrived, func(f *flown) { f.flight.State.GroundspeedKts = 15 })
	r.letGo(t.Context(), here, stopped.Add(3*parkedFor))
	r.stand(t, arrived, true)
	in := stopped.Add(4 * parkedFor)
	r.letGo(t.Context(), here, in)
	r.letGo(t.Context(), here, in.Add(parkedFor-time.Second))
	assert.Contains(t, r.cockpit.Aboard(), arrived, "two minutes at the stand, not since it cleared the runway")

	r.stand(t, arrived, false)
	r.letGo(t.Context(), here, in.Add(strandedFor))
	assert.NotContains(t, r.cockpit.Aboard(), arrived)
	assert.Equal(t, []string{"ai_stranded"}, spawnedEndings(t, r.console.streams))
}

// stand puts a flight on the ground after landing: at its stand, or on the way.
func (r *spawnedRig) stand(t *testing.T, flightID string, atStand bool) {
	t.Helper()
	r.change(flightID, func(f *flown) {
		now := f.flight.Snapshot()
		now.Phase, now.Landed, now.AtStand = motion.PhaseStopped, true, atStand
		now.State.OnGround, now.State.GroundspeedKts = true, 0
		restored, err := motion.Restore(now, &nowhere{})
		require.NoError(t, err)
		f.departed, f.flight = true, restored
	})
}

// An aircraft an operator took away is no longer the spawner's to let go.
func TestAFlightTakenAwayIsNoLongerTheSpawners(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedAloft(1, motion.At(45, -74.76), 9000))
	r.pilotAt(worldWest, false, 0)
	require.NoError(t, r.tick(t.Context()))
	flightID := r.flying(1)
	require.NotEmpty(t, flightID)
	require.NoError(t, r.cockpit.Leave(t.Context(), flightID, "operator"))
	r.fleet.remove(flightID)
	require.NoError(t, r.tick(t.Context()))
	_, found := r.record(flightID)
	assert.False(t, found)
	assert.Empty(t, r.cockpit.Aboard(), "and it is not flown again")
}

// A flight whose end Redis did not take is let go all the same: it is not
// left flying round a pilot who has gone.
func TestAFlightThatCannotSayItLeftIsStillLetGo(t *testing.T) {
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+30*time.Minute))
	own := spawnedClient(t, r.prefix)
	leases, err := redisstore.NewOwnershipStore(own, "console-a", leaseFor)
	require.NoError(t, err)
	pilots, cockpit, err := aipilot.NewPilots(leases, redisstore.NewStreams(own), aipilot.CockpitConfig{Consumer: "console-a"},
		aipilot.PilotsConfig{Fly: r.fleet.obey}, r.log)
	require.NoError(t, err)
	r.cockpit, r.pilots = cockpit, pilots
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	require.NotEmpty(t, r.flying(1))

	require.NoError(t, own.Close())
	r.people.records = nil
	require.NoError(t, r.tick(t.Context()))
	assert.Empty(t, r.flying(1))
	assert.Empty(t, r.fleet.IDs())
	assert.Empty(t, cockpit.Aboard())
}

// What one console knew of a flight is what the next one does: the day's
// flight is flown, its gate is taken, and its two minutes are counted from
// when it stopped. Letting it go to a third gives the gate back and leaves
// the flight flown, since somebody is flying it.
func TestAnAdoptedFlightIsHeldAsItWasSpawned(t *testing.T) {
	s := &spawner{}
	s.reset()
	_, found := s.record("ai:op:ACA451:1")
	assert.False(t, found, "an operator's aircraft is not the spawner's")

	was := spawnedAs{Timetable: 7, Stand: [2]string{"WEST", "Gate 2"}, Stopped: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	s.adopt("ai:tt:7:20261224", was)
	s.adopt("ai:tt:8:20261224", spawnedAs{Timetable: 8, Stand: [2]string{"WEST", "Gate 3"}})
	s.adopt("ai:tt:9:20261224", spawnedAs{Timetable: 9})
	got, found := s.record("ai:tt:7:20261224")
	require.True(t, found)
	assert.Equal(t, was, got)
	assert.Equal(t, map[string]map[string]bool{"WEST": {"Gate 2": true, "Gate 3": true}}, s.stands)

	s.forget("ai:tt:7:20261224")
	_, found = s.record("ai:tt:7:20261224")
	assert.False(t, found)
	assert.Equal(t, map[string]map[string]bool{"WEST": {"Gate 3": true}}, s.stands)
	assert.True(t, s.flown[7])
}
