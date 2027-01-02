package fleet

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// sharers is several consoles sharing one fleet, on one clock that a test moves.
type sharers struct {
	prefix  string
	people  *recorded
	online  holding
	data    published
	flights []worldFlight
	now     time.Time
}

func newSharers(t *testing.T, flights ...worldFlight) *sharers {
	t.Helper()
	prefix := redistest.Prefix(t)
	return &sharers{prefix: prefix, people: &recorded{}, online: holding{}, flights: flights, now: time.Now(),
		data: worldData(t, spawnedClient(t, prefix))}
}

// starts is another console, one that shares the fleet unless it is told to fly all.
func (s *sharers) starts(t *testing.T, name string, whole bool) *aConsole {
	t.Helper()
	c := newConsoleFor(t, s.prefix, name, time.Minute)
	client := spawnedClient(t, s.prefix)
	own, err := redisstore.NewOwnershipStore(client, name, time.Minute)
	require.NoError(t, err)
	c.holder.leases = &flownLeases{OwnershipStore: own}
	claims, err := redisstore.NewClaimStore(client, "traffic-flown", flownFor)
	require.NoError(t, err)
	log := slog.New(slog.DiscardHandler)
	c.holder.log, c.holder.roster.log = log, log
	c.holder.now = func() time.Time { return s.now }
	c.holder.spawner = &spawner{
		day: worldTimetable(t, s.flights...), data: s.data, flights: flight.New(s.people, s.online, flight.FlightsConfig{}),
		cockpit: c.cockpit, pilots: c.pilots, fleet: c.fleet, plans: redisstore.NewFlightPlanStore(client, 0),
		claims: claims, console: name, roster: c.holder.roster, log: log, standHolds: redisstore.NewStandStore(client),
		shift: ((spawnedNoon-timetable.TimeOfDay(s.now.UTC()))%timetable.Day + timetable.Day) % timetable.Day,
	}
	c.holder.spawner.reset()
	if !whole {
		c.holder.sharing = newSharing(name, 0, redisstore.NewFleetConsoleStore(client), own, log)
	}
	return &c
}

// pilot puts a real pilot somewhere, in the air.
func (s *sharers) pilot(id string, at motion.Point) {
	s.people.records = slices.DeleteFunc(s.people.records, func(r flight.Record) bool { return r.ID == id })
	s.online[id] = true
	s.people.records = append(s.people.records, flight.Record{ID: id, ObservedAt: time.Now(),
		Ownship: contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: 9000}})
}

// pass is so many seconds passing, each console ticking in every one.
func (s *sharers) pass(t *testing.T, seconds int, consoles ...*aConsole) {
	t.Helper()
	for range seconds {
		s.now = s.now.Add(time.Second)
		for i := range s.people.records {
			s.people.records[i].ObservedAt = s.now // they go on reporting
		}
		for _, c := range consoles {
			c.holder.tick(t.Context())
		}
	}
}

// flies puts an aircraft in the air at a place, aboard a console.
func (c *aConsole) flies(t *testing.T, id string, at motion.Point) {
	t.Helper()
	aircraft := aipilot.Aircraft{FlightID: "ai:op:" + id + ":1", Callsign: id, ICAOType: "BCS3", ModeS: 1}
	c.fleet.add(aircraft.FlightID, motion.Airborne(motion.State{Position: at, AltitudeFt: 20000, GroundspeedKts: 1}, motion.PerformanceOf("BCS3")),
		"WEST", "EAST", nil, wire.TelemetrySnapshot{COM1FreqMHz: 121.9, ActiveCOM: 1})
	require.NoError(t, c.cockpit.Board(t.Context(), aircraft, c.fleet.position(aircraft.FlightID)))
	c.holder.boarded(aircraft)
}

// aboard is the callsigns a console flies, in order.
func (c *aConsole) aboard() []string {
	var out []string
	who := c.holder.aircraft()
	for _, id := range c.cockpit.Aboard() {
		out = append(out, who[id].Callsign)
	}
	slices.Sort(out)
	return out
}

// groups is the groups a console holds, in order.
func (c *aConsole) groups() []string {
	var out []string
	for _, lease := range c.holder.all() {
		group, _ := groupOfLease(lease.FlightID)
		out = append(out, group)
	}
	slices.Sort(out)
	return out
}

// holderOf is which of the consoles holds a group.
func holderOfGroup(t *testing.T, group string, consoles ...*aConsole) *aConsole {
	t.Helper()
	var held []*aConsole
	for _, c := range consoles {
		if slices.Contains(c.groups(), group) {
			held = append(held, c)
		}
	}
	require.Len(t, held, 1, "%s is held once", group)
	return held[0]
}

// Two pilots far apart are flown for by two consoles, each with the traffic around its
// own, and a departure stands at the field of the one that holds it.
func TestTwoConsolesFlyAGroupEach(t *testing.T) {
	s := newSharers(t, spawnedDeparture(1, spawnedNoon+40*time.Minute), spawnedDeparture(2, spawnedNoon+45*time.Minute))
	s.pilot("east", worldEast)
	s.pilot("west", worldWest)
	a, b := s.starts(t, "console-a", false), s.starts(t, "console-b", false)
	s.pass(t, 1, a, b)
	s.pass(t, int(evenEvery/time.Second)+6, a, b)
	assert.Len(t, a.groups(), 1)
	assert.Len(t, b.groups(), 1)
	west, east := holderOfGroup(t, "west", a, b), holderOfGroup(t, "east", a, b)
	assert.Len(t, west.aboard(), 2, "both departures, and once each")
	assert.Empty(t, east.aboard())
	assert.Equal(t, []string{"WEST"}, west.holder.says(s.now).Groups["west"].Fields)
}

// A console started beside one that holds everything is given groups until neither could
// give another and be the better for it, one at a time.
func TestAConsoleThatJoinsIsGivenItsShare(t *testing.T) {
	s := newSharers(t)
	places := []motion.Point{miami, denver, toronto, losAngeles, worldEast}
	for i, at := range places {
		s.pilot(fmt.Sprintf("p%d", i), at)
	}
	a := s.starts(t, "console-a", false)
	s.pass(t, 2, a)
	require.Len(t, a.groups(), len(places), "alone, it flies for everybody")
	for i, at := range places {
		a.flies(t, fmt.Sprintf("X%d", i), at)
	}

	b := s.starts(t, "console-b", false)
	s.pass(t, int(settled/time.Second)-2, a, b)
	assert.Empty(t, b.groups(), "it is still starting")
	s.pass(t, 6, a, b)
	assert.Len(t, b.groups(), 1, "one at a time")
	s.pass(t, 3*int(evenEvery/time.Second), a, b)
	assert.Len(t, a.groups(), 3)
	assert.Len(t, b.groups(), 2)
	assert.Len(t, a.aboard(), 3)
	assert.Len(t, b.aboard(), 2)
	noSessionEnded(t, b.streams)
}

// Two groups that join are flown by one console, and one that parts again goes its own
// way. Each aircraft is flown on under the same flight, and saved under the console
// that flies it now, however its groups' leases count.
func TestAircraftFollowTheirGroupBetweenConsoles(t *testing.T) {
	s := newSharers(t)
	s.pilot("east", worldEast)
	s.pilot("west", worldWest)
	a, b := s.starts(t, "console-a", false), s.starts(t, "console-b", false)
	s.pass(t, int(evenEvery/time.Second)+6, a, b)
	east, west := holderOfGroup(t, "east", a, b), holderOfGroup(t, "west", a, b)
	require.NotSame(t, east, west)
	east.flies(t, "EAST1", worldEast)
	west.flies(t, "WEST1", worldWest)
	s.pass(t, 3, a, b)

	for range 3 { // there and back, so an aircraft returns to a lease with a lower epoch
		s.pilot("east", motion.Destination(worldWest, 90, 20))
		s.pass(t, 12, a, b)
		one := holderOfGroup(t, "east", a, b)
		assert.Equal(t, []string{"EAST1", "WEST1"}, one.aboard(), "one group, one console")

		s.pilot("east", worldEast)
		s.pass(t, int(evenEvery/time.Second)+12, a, b)
		assert.Len(t, a.aboard(), 1)
		assert.Len(t, b.aboard(), 1)
	}
	saved, err := a.holder.store.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, saved, 2)
	for _, record := range saved {
		assert.WithinDuration(t, s.now, record.SavedAt, saveEvery, "%s is still saved", record.FlightID)
	}
	noSessionEnded(t, a.streams)
}

// An aircraft that flies from one group's pilot to another's changes consoles on the
// way.
func TestAnAircraftCrossesToAnotherConsole(t *testing.T) {
	s := newSharers(t)
	s.pilot("east", worldEast)
	s.pilot("west", worldWest)
	a, b := s.starts(t, "console-a", false), s.starts(t, "console-b", false)
	s.pass(t, int(evenEvery/time.Second)+6, a, b)
	east, west := holderOfGroup(t, "east", a, b), holderOfGroup(t, "west", a, b)
	middle := motion.DistanceNM(worldWest, worldEast) / 2
	west.flies(t, "STAYS", motion.Destination(worldWest, 90, middle-1))
	west.flies(t, "GOES", motion.Destination(worldWest, 90, middle+4))
	s.pass(t, 3, a, b)
	assert.Equal(t, []string{"STAYS"}, west.aboard())
	assert.Equal(t, []string{"GOES"}, east.aboard())
	assert.Equal(t, []string{"ai:op:GOES:1"}, east.fleet.IDs())
	assert.Equal(t, []string{"ai:op:STAYS:1"}, west.fleet.IDs(), "and is in one sky only")
}

// The groups of a console that is killed are flown on by the others, and those of one
// that stops at once.
func TestTheGroupsOfAConsoleThatGoesAreTakenOver(t *testing.T) {
	for _, c := range []struct {
		name   string
		killed bool
	}{{"stopped", false}, {"killed", true}} {
		t.Run(c.name, func(t *testing.T) {
			s := newSharers(t)
			s.pilot("east", worldEast)
			s.pilot("west", worldWest)
			a, b := s.starts(t, "console-a", false), s.starts(t, "console-b", false)
			s.pass(t, int(evenEvery/time.Second)+6, a, b)
			require.Len(t, a.groups(), 1)
			a.flies(t, "GOING", s.place(a))
			b.flies(t, "STAYING", s.place(b))
			s.pass(t, 3, a, b)
			if c.killed {
				for _, lease := range append(a.holder.all(), gateway.Lease{FlightID: "ai:op:GOING:1"}) {
					a.holder.leases.(*flownLeases).lapse(t, lease.FlightID)
				}
				s.pass(t, int(consoleCounts/time.Second)+1, b)
			} else {
				ctx, stop := context.WithCancel(t.Context())
				stop()
				require.NoError(t, a.holder.run(ctx))
				assert.Empty(t, a.groups())
				s.pass(t, 2, b)
			}
			assert.Equal(t, []string{"east", "west"}, b.groups())
			assert.Equal(t, []string{"GOING", "STAYING"}, b.aboard())
			noSessionEnded(t, b.streams)
		})
	}
}

// place is where the pilot of the group a console holds is.
func (s *sharers) place(c *aConsole) motion.Point {
	if c.groups()[0] == "west" {
		return worldWest
	}
	return worldEast
}

// A console held up for longer than its word counts still has its groups' leases. The
// others leave its pilots to it, under the same name though that is no pilot's here any
// more: under another they would fly a second fleet beside its own.
func TestAConsoleHeldUpKeepsItsGroups(t *testing.T) {
	s := newSharers(t, spawnedDeparture(1, spawnedNoon+40*time.Minute))
	s.pilot("a-first", worldWest)
	s.pilot("west", worldWest)
	a := s.starts(t, "console-a", false)
	s.pass(t, 2, a)
	require.Equal(t, []string{"a-first"}, a.groups())
	s.people.records = s.people.records[1:] // the pilot it is named for goes
	s.pass(t, 6, a)
	require.Equal(t, []string{"a-first"}, a.groups())
	require.Len(t, a.aboard(), 1)

	b := s.starts(t, "console-b", false)
	s.pass(t, int(consoleCounts/time.Second)+10, b) // and a says nothing all the while
	assert.Empty(t, b.groups())
	assert.Empty(t, b.aboard())
}

// A console that flies the whole fleet and consoles that share it do not both fly: the
// ones that share stand back for as long as it does, so a rollout may mix them.
func TestConsolesThatShareStandBackForOneThatFliesAll(t *testing.T) {
	s := newSharers(t)
	s.pilot("east", worldEast)
	s.pilot("west", worldWest)
	a, b := s.starts(t, "console-a", false), s.starts(t, "console-b", false)
	s.pass(t, int(evenEvery/time.Second)+6, a, b)
	a.flies(t, "ONE", s.place(a))
	b.flies(t, "TWO", s.place(b))
	s.pass(t, 3, a, b)

	old := s.starts(t, "console-old", true)
	s.pass(t, 3, old, a, b)
	assert.Empty(t, append(a.groups(), b.groups()...))
	assert.Empty(t, append(a.aboard(), b.aboard()...))
	assert.Equal(t, []string{"ONE", "TWO"}, old.aboard())

	old.holder.handOver(t.Context(), aipilot.ReasonConsoleStopping)
	s.pass(t, int(evenEvery/time.Second)+6, a, b)
	assert.Len(t, append(a.groups(), b.groups()...), 2)
	assert.Equal(t, 2, len(a.aboard())+len(b.aboard()))
	noSessionEnded(t, old.streams)
}

// Where one console flies a group's aircraft and another has just taken the group,
// nothing new is flown there until they are its own, and the rest of what it holds is
// not held up.
func TestAGroupAnotherConsoleStillFliesGetsNothingNew(t *testing.T) {
	s := newSharers(t, spawnedDeparture(1, spawnedNoon+40*time.Minute))
	s.pilot("west", worldWest)
	a := s.starts(t, "console-a", false)
	// Somebody flies one there and has not let it go.
	other := s.starts(t, "console-other", true)
	other.flies(t, "THEIRS", worldWest)
	other.holder.take(gateway.Lease{FlightID: fleetLeaseID, Epoch: 1})
	s.now = s.now.Add(time.Second)
	require.Empty(t, other.holder.save(t.Context(), s.now))
	s.pass(t, 7, a)
	require.Equal(t, []string{"west"}, a.groups())
	assert.Equal(t, map[string]bool{"west": true}, a.holder.busy)
	assert.Empty(t, a.aboard(), "no departure is put there yet")

	require.NoError(t, other.cockpit.Drop(t.Context(), "ai:op:THEIRS:1", "done"))
	s.pass(t, 6, a)
	assert.Empty(t, a.holder.busy)
	assert.Len(t, a.aboard(), 2, "what was theirs, and the departure")
}

// An operator asks any console. The one that flies the field puts the aircraft there,
// and the one that flies it takes it away.
func TestAnOperatorsRequestGoesToTheConsoleThatFliesThere(t *testing.T) {
	s := newSharers(t)
	s.pilot("east", worldEast)
	s.pilot("west", worldWest)
	a, b := s.starts(t, "console-a", false), s.starts(t, "console-b", false)
	served := map[*aConsole][]string{}
	for _, c := range []*aConsole{a, b} {
		c.holder.serve = func(_ context.Context, request fleetRequest) { served[c] = append(served[c], request.FlightID) }
	}
	s.pass(t, int(evenEvery/time.Second)+6, a, b)
	west, east := holderOfGroup(t, "west", a, b), holderOfGroup(t, "east", a, b)
	east.flies(t, "THERE", worldEast)
	door := func(c *aConsole) *Operator {
		return &Operator{cockpit: c.cockpit, roster: c.holder.roster, data: s.data}
	}
	board := BoardRequest{Callsign: "ACA451", Airport: "WEST", Destination: "EAST"}
	assert.True(t, door(west).flies(t.Context(), &board))
	asked, err := door(east).Board(t.Context(), board)
	require.NoError(t, err)
	assert.True(t, asked.Queued)
	s.pass(t, 3, a, b)
	left, err := door(west).Leave(t.Context(), "ai:op:THERE:1")
	require.NoError(t, err)
	assert.True(t, left.Queued)
	_, err = door(west).Leave(t.Context(), "ai:op:NOBODY:1")
	require.Error(t, err, "nobody flies it")

	s.pass(t, 2, a, b)
	assert.Equal(t, map[*aConsole][]string{west: {asked.FlightID}, east: {"ai:op:THERE:1"}}, served)
}

// What another console flies is counted here where the two meet: the same callsign,
// airframe and address are not given twice, and an arrival is spaced behind it.
func TestWhatOtherConsolesFlyIsCounted(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	f := spawnedDeparture(1, 0).Flight
	require.NoError(t, r.file(t.Context(), "ai:tt:9:20261224", f, nil, time.Now()))
	near := motion.Destination(worldEast, 270, 30)
	r.others = []whereabouts{
		{FlightID: "ai:tt:9:20261224", At: near, Bound: "EAST", Tuned: worldCentre, Callsign: "ACA9", Airframe: "registration:C-GNIN", ModeS: aiModeSBase + 0x8001},
		{FlightID: "ai:tt:10:20261224", At: miami, Bound: "EAST", Tuned: worldCentre, Callsign: "ACA10", Resting: true},
	}
	with := r.aloftNow(t.Context(), []realPilot{{Position: worldEast}})
	assert.Equal(t, []arrival{{Field: "EAST", Runway: "25", ToGoNM: motion.DistanceNM(near, worldEast)}}, with.arrivals)
	assert.Equal(t, map[contract.FrequencyHz]int{worldCentre: 1}, with.onChannel, "the one at Miami is on another station")
	assert.True(t, r.callsignFlown("ACA9"))
	assert.False(t, r.callsignFlown("ACA10"), "a resting aircraft has no callsign of its own")
	assert.True(t, r.airframeAboard(timetable.Flight{Registration: "C-GNIN"}))
	assert.False(t, r.airframeAboard(timetable.Flight{Registration: "C-GTEN"}))
	r.issued = 0
	assert.Equal(t, aiModeSBase+0x8002, r.nextModeS())
}

// A console that has just been killed holds nothing once its leases run out, and is no
// one to give a group to.
func TestNoGroupIsGivenToAConsoleThatStoppedAnswering(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		silent time.Duration
		gives  bool
	}{{time.Second, true}, {consoleAnswers, false}, {consoleCounts - time.Second, false}} {
		s := newSharing("console-a", 0, nil, nil, slog.New(slog.DiscardHandler))
		s.heard = now
		s.consoles = map[string]consoleSays{"console-a": {At: now, Seats: 6, Flying: 100}, "console-b": {At: now.Add(-c.silent), Seats: 6}}
		s.answering = map[string]time.Time{"console-b": now.Add(-settled)}
		s.holders = map[string]string{"east": "console-a", "west": "console-a"}
		_, gives := s.toGive(map[string]int{"east": 50, "west": 50}, now)
		assert.Equal(t, c.gives, gives, "silent for %s", c.silent)
	}
}

// The consoles are evened out by aircraft, and a group is moved only where that is worth
// its aircraft changing consoles.
func TestAConsoleGivesUpTheGroupThatEvensThemOut(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name   string
		flying map[string]int
		theirs map[string]int
		want   string
	}{
		{"a whole field to a console started again", map[string]int{"boston": 75, "san-diego": 58, "p1": 3, "p2": 3, "p3": 3}, nil, "boston"},
		{"and to one with a few groups of one pilot", map[string]int{"boston": 75, "san-diego": 58, "p1": 3}, map[string]int{"p2": 2, "p3": 2}, "san-diego"},
		{"small groups, where the one field is all there is", map[string]int{"boston": 75, "p1": 3, "p2": 4}, map[string]int{"p3": 30}, "p2"},
		{"nothing, where it would only turn them round", map[string]int{"boston": 75, "san-diego": 58}, map[string]int{"denver": 70}, ""},
		{"nothing, where they are near enough", map[string]int{"boston": 50, "p1": 3}, map[string]int{"denver": 48, "p2": 2}, ""},
		{"nothing, where it is the only one", map[string]int{"boston": 75}, nil, ""},
		{"a group of two that have no aircraft yet", map[string]int{"east": 0, "west": 0}, nil, "east"},
	} {
		s := newSharing("console-a", 0, nil, nil, slog.New(slog.DiscardHandler))
		s.heard = now
		s.holders, s.answering = map[string]string{}, map[string]time.Time{"console-b": now.Add(-settled)}
		for console, has := range map[string]map[string]int{"console-a": c.flying, "console-b": c.theirs} {
			says := consoleSays{At: now, Seats: 6}
			for group, flying := range has {
				s.holders[group] = console
				says.Flying += flying
			}
			s.consoles[console] = says
		}
		got, gives := s.toGive(c.flying, now)
		assert.Equal(t, c.want, got, c.name)
		assert.Equal(t, c.want != "", gives, c.name)
	}
}
