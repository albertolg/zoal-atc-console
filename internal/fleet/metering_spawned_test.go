package fleet

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// The traffic a flight joins is every arrival near its field,
// real pilots included, and everybody on each channel, on the ground or not.
func TestTheTrafficAFlightJoins(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon)
	put := func(name, destination string, at motion.Point, onGround bool, channel float64) {
		t.Helper()
		id := aipilot.IDPrefix + "op:" + name + ":1"
		state := motion.State{Position: at, AltitudeFt: 9000, GroundspeedKts: 300, OnGround: onGround}
		r.fleet.add(id, motion.Airborne(state, motion.PerformanceOf("BCS3")), "WEST", destination, nil,
			wire.TelemetrySnapshot{COM1FreqMHz: channel, ActiveCOM: 1})
		r.change(id, func(f *flown) { f.flight.State.OnGround = onGround })
		require.NoError(t, r.cockpit.Board(t.Context(), aipilot.Aircraft{FlightID: id, Callsign: name}, r.fleet.position(id)))
	}
	near := motion.At(45, -73.5)
	put("NEAR", " east ", near, false, 132.45)
	put("FAR", "EAST", motion.Destination(worldEast, 270, 201), false, 132.45)
	put("LOST", "ZZZZ", near, false, 132.45)
	put("DOWN", "EAST", near, true, 119.1)
	f := spawnedDeparture(1, spawnedNoon).Flight
	require.NoError(t, r.file(t.Context(), "ai:op:NEAR:1", f, nil, time.Now()))

	pilots := arrival{Field: "EAST", ToGoNM: 30}
	with := r.aloftNow(t.Context(), []realPilot{{Position: worldWest}, {Position: worldEast, Arriving: &pilots}})
	assert.Equal(t, []arrival{pilots, {Field: "EAST", Runway: "25", ToGoNM: motion.DistanceNM(near, worldEast)}}, with.arrivals)
	assert.Equal(t, map[contract.FrequencyHz]int{worldCentre: 3, 119_100_000: 1}, with.onChannel)
}

// The runway a flight filed to land on is read from its plan once: the plan
// does not change under it, and a tick asks about the whole fleet.
func TestTheRunwayAFlightFiledToLandOnIsReadOnce(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	r.landing = nil
	assert.Empty(t, r.landingRunway(t.Context(), "ai:tt:1:20261224"), "nothing filed yet")
	require.NoError(t, r.file(t.Context(), "ai:tt:1:20261224", spawnedDeparture(1, 0).Flight, nil, time.Now()))
	assert.Equal(t, "25", r.landingRunway(t.Context(), "ai:tt:1:20261224"))

	r.plans = redisstore.NewFlightPlanStore(r.lost(t), 0)
	assert.Equal(t, "25", r.landingRunway(t.Context(), "ai:tt:1:20261224"), "not asked again")
	assert.Empty(t, r.landingRunway(t.Context(), "ai:tt:2:20261224"), "a plan that cannot be read names none")
	assert.Empty(t, (&spawner{}).landingRunway(t.Context(), "ai:tt:1:20261224"), "nor does a console with no plans")
}

// A flight is an arrival within two hundred miles of a field somebody publishes.
func TestAFlightIsAnArrivalNearItsDestination(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	f := spawnedDeparture(1, 0).Flight
	f.Destination = " east "
	got, arriving := r.arrivalOf(t.Context(), f, "ai:tt:1:20261224", motion.Destination(worldEast, 270, 199))
	assert.True(t, arriving)
	assert.Equal(t, "EAST", got.Field)
	assert.Equal(t, "25", got.Runway)
	assert.InDelta(t, 199, got.ToGoNM, 0.01)
	_, arriving = r.arrivalOf(t.Context(), f, "ai:tt:1:20261224", motion.Destination(worldEast, 270, 201))
	assert.False(t, arriving)
	f.Destination = "ZZZZ"
	_, arriving = r.arrivalOf(t.Context(), f, "ai:tt:1:20261224", worldEast)
	assert.False(t, arriving)
}

// Two flights whose filed runway is not in use are spaced on the runways the
// field gives them, not on the ones they filed nor as if on one runway.
func TestArrivalsAreSpacedOnTheRunwaysTheFieldGivesThem(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	r.landing = nil
	r.field = landsOn{"ai:tt:1:20261224": "24L", "ai:tt:2:20261224": "24R"}
	f := spawnedDeparture(1, 0).Flight
	require.NoError(t, r.file(t.Context(), "ai:tt:1:20261224", f, nil, time.Now()))
	assert.Equal(t, "24L", r.landingRunway(t.Context(), "ai:tt:1:20261224"))
	next, arriving := r.arrivalOf(t.Context(), f, "ai:tt:2:20261224", motion.Destination(worldEast, 270, 30))
	require.True(t, arriving)
	assert.Equal(t, "24R", next.Runway)
}

// landsOn is a field that gives each flight the runway listed for it.
type landsOn map[string]string

func (l landsOn) InUse(_ context.Context, _ string, query contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	runway, known := l[query.FlightID]
	return contract.RunwayInUse{Runway: runway}, known, nil
}
