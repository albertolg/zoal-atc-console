package fleet

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// flownUnread is a flight store that cannot be read, counting who tried.
type flownUnread struct {
	flight.Store
	reads atomic.Int64
}

func (s *flownUnread) List(context.Context) ([]flight.Record, error) {
	s.reads.Add(1)
	return nil, errors.New("redis is away")
}

const flownPilot = "05eed482f630b758"

// flownDescent is one real pilot flying in the tests' world, and the spawner
// watching them.
type flownDescent struct {
	store   *recorded
	plans   *redisstore.FlightPlanStore
	spawner *spawner
	filed   time.Time
}

func newFlownDescent(t *testing.T) *flownDescent {
	t.Helper()
	client := worldRedis(t)
	d := &flownDescent{store: &recorded{}, plans: redisstore.NewFlightPlanStore(client, 0),
		filed: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
	d.spawner = &spawner{data: worldData(t, client), plans: d.plans, log: slog.New(slog.DiscardHandler),
		flights: flight.New(d.store, holding{flownPilot: true}, flight.FlightsConfig{})}
	return d
}

func (d *flownDescent) file(t *testing.T, destination string) {
	t.Helper()
	d.filed = d.filed.Add(time.Minute)
	require.NoError(t, d.plans.Save(t.Context(), flightplan.Plan{FlightID: flownPilot, Destination: destination, FiledAt: d.filed}))
}

// at is the bubble with the pilot this far west of EAST.
func (d *flownDescent) at(t *testing.T, toGoNM, altitudeFt float64, onGround bool) []realPilot {
	t.Helper()
	p := motion.Destination(worldEast, 270, toGoNM)
	d.store.records = []flight.Record{{ID: flownPilot, ActiveFrequencyHz: worldCentre, Ownship: contract.AircraftState{
		LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg, AltitudeFtMSL: altitudeFt, OnGround: onGround}}}
	pilots, err := d.spawner.pilotsNow(t.Context(), time.Now())
	require.NoError(t, err)
	require.NotEmpty(t, pilots, "the pilot themselves is always in it")
	assert.Equal(t, worldCentre, pilots[0].Channel)
	return pilots
}

// From the top of descent the field a pilot filed to is a second centre of
// the bubble, listening to nothing (#1187). It stays one while the pilot is
// held low, below the profile that began it, and goes when they land.
func TestTheFiledDestinationIsInTheBubbleFromTheTopOfDescentToTheGround(t *testing.T) {
	d := newFlownDescent(t)
	d.file(t, " east ")

	assert.Len(t, d.at(t, 80, 21000, false), 1, "still at cruise")

	down := d.at(t, 60, 21000, false)
	require.Len(t, down, 2, "past the top of descent")
	assert.InDelta(t, 0, motion.DistanceNM(worldEast, down[1].Position), 0.01)
	assert.Zero(t, down[1].Channel, "a field listens to nothing")
	require.NotNil(t, down[1].Arriving)
	assert.Equal(t, "EAST", down[1].Arriving.Field)
	assert.InDelta(t, 60, down[1].Arriving.ToGoNM, 0.5)

	assert.Len(t, d.at(t, 50, 5000, false), 2, "held level below the profile, the traffic stays")
	assert.Len(t, d.at(t, 0, 150, true), 1, "landed")
	assert.Len(t, d.at(t, 50, 5000, false), 1, "and airborne again it is a new descent to begin")
}

// A pilot who goes takes their descent with them: back later, they are where
// they are, not where they were going.
func TestAPilotWhoLeftIsNoLongerDescending(t *testing.T) {
	d := newFlownDescent(t)
	d.file(t, "EAST")
	require.Len(t, d.at(t, 60, 21000, false), 2)

	d.store.records = nil
	pilots, err := d.spawner.pilotsNow(t.Context(), time.Now())
	require.NoError(t, err)
	assert.Empty(t, pilots)
	assert.Len(t, d.at(t, 50, 5000, false), 1)
}

// Without a plan, or with one to a field nobody publishes, there is no
// destination to start traffic at.
func TestADestinationNobodyKnowsStartsNoTraffic(t *testing.T) {
	d := newFlownDescent(t)
	assert.Len(t, d.at(t, 20, 9000, false), 1, "nothing filed")
	d.file(t, "ZZZZ")
	assert.Len(t, d.at(t, 20, 9000, false), 1, "a field navdata does not have")
	d.file(t, "EAST")
	assert.Len(t, d.at(t, 20, 9000, false), 2, "and one it does")
}

// A simulator still loading reports zero and zero, which is no place for a
// bubble in the Gulf of Guinea.
func TestAPilotWithNoPositionYetIsNotInTheBubble(t *testing.T) {
	s := &spawner{flights: flight.New(&recorded{records: []flight.Record{{ID: flownPilot}}},
		holding{flownPilot: true}, flight.FlightsConfig{})}
	pilots, err := s.pilotsNow(t.Context(), time.Now())
	require.NoError(t, err)
	assert.Empty(t, pilots)
}

// Pilots who could not be read are an error and not an empty sky, which would
// let the whole fleet go.
func TestPilotsThatCannotBeReadAreNotAnEmptySky(t *testing.T) {
	s := &spawner{flights: flight.New(&flownUnread{}, holding{}, flight.FlightsConfig{})}
	_, err := s.pilotsNow(t.Context(), time.Now())
	assert.Error(t, err)
}

// A console with no aircraft of its own asks about nobody and remembers
// nobody. With one, a read that fails leaves the pilots where they were last
// seen.
func TestTheLastPictureOfThePilotsStandsWhileTheyCannotBeRead(t *testing.T) {
	t.Parallel()
	store := &flownUnread{}
	flying := newSky(&nowhere{}, nil)
	seen := []motion.Neighbour{{Piloted: true, State: motion.State{Position: worldWest, OnGround: true}}}
	flying.seePilots(seen)
	picture := func() []motion.Neighbour {
		flying.mu.Lock()
		defer flying.mu.Unlock()
		return flying.pilots
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- watchPilots(flight.New(store, holding{}, flight.FlightsConfig{}), flying)(ctx) }()

	require.Eventually(t, func() bool { return picture() == nil }, 10*pilotsOnGroundEvery, 20*time.Millisecond)
	assert.Zero(t, store.reads.Load(), "a console flying nothing asks nothing")

	flying.add("ai:parked", flownParked(worldEast), "EAST", "WEST", nil, wire.TelemetrySnapshot{})
	reads := func(n int64) {
		t.Helper()
		require.Eventually(t, func() bool { return store.reads.Load() >= n }, 10*pilotsOnGroundEvery, 20*time.Millisecond)
	}
	// Past the first read, no look at an empty fleet is still under way to
	// clear the picture; and by the third the second has been dealt with.
	reads(1)
	flying.seePilots(seen)
	reads(3)
	assert.Equal(t, seen, picture())

	cancel()
	assert.NoError(t, <-stopped, "it stops with the console")
}
