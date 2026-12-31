package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// leasedStands is a standBook whose holds run out, as the ones in Redis do.
type leasedStands struct {
	standBook
	now time.Time
}

func (l *leasedStands) Hold(ctx context.Context, hold contract.StandHold) (contract.StandHold, bool, error) {
	l.mu.Lock()
	for key, standing := range l.holds {
		if !standing.Until.After(l.now) {
			delete(l.holds, key)
		}
	}
	l.mu.Unlock()
	return l.standBook.Hold(ctx, hold)
}

// gateBound is an arrival that has heard its taxi to Gate 21, as UAL1047 had its taxi to
// A52 at Denver (kden/13), and the stand authority it is held in.
type gateBound struct {
	t     *testing.T
	h     *scenario.Harness
	book  *leasedStands
	world contract.WorldView
}

func boundForGate(t *testing.T) *gateBound {
	t.Helper()
	return boundForGateOver(t, nil)
}

func boundForGateOver(t *testing.T, zones contract.SurfaceZones) *gateBound {
	t.Helper()
	b := &gateBound{t: t, world: landedAs("A339"), book: &leasedStands{
		standBook: standBook{holds: map[string]contract.StandHold{}},
		now:       time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}}
	b.h = gatedGroundIn(t, judging("taxi_request", 0.94, map[string]string{"destination": "gate"}), b.book, zones)
	given, err := b.h.World(b.world).Pilot(t.Context(), "request taxi to gate")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	require.Contains(t, given.Transmission.Text, "taxi to Gate 21")
	require.NoError(t, b.h.Played(t.Context()))
	return b
}

// after lets time pass and reports the aircraft's position at the end of it.
func (b *gateBound) after(wait time.Duration) atcruntime.Result {
	b.t.Helper()
	b.wait(wait)
	return tick(b.t, b.h, b.world)
}

func (b *gateBound) wait(wait time.Duration) {
	b.h.Advance(wait)
	b.book.now = b.book.now.Add(wait)
}

// wanted is whether another flight can have a stand now.
func (b *gateBound) wanted(stand string) bool {
	b.t.Helper()
	_, given, err := b.book.Hold(b.t.Context(), contract.StandHold{
		Facility: "FAA-COMPLEX", Stand: stand, FlightID: "another", Until: b.book.now.Add(30 * time.Minute),
	})
	require.NoError(b.t, err)
	return given
}

func (b *gateBound) parkedAt(motion contract.TrackMotion, latitudeDeg, longitudeDeg float64) {
	b.world.Tracks = []contract.Track{{
		ID: "participant:another", FlightID: "another", Callsign: "SWA2079", AircraftType: "A319",
		OnGround: true, Motion: motion, LatitudeDeg: latitudeDeg, LongitudeDeg: longitudeDeg,
	}}
}

// UAL1047 was given A52 at minute 50.7 and was still taxiing at 81.9, some of it on
// Tower's channel to cross a runway, when Ground gave A52 to SWA2079.
func TestAnArrivalKeepsItsGateHoweverLongItsTaxiTakes(t *testing.T) {
	b := boundForGate(t)
	for range 15 {
		require.Nil(t, b.after(time.Minute).Transmission)
	}
	b.h.Tune(towerChannel)
	for range 25 {
		require.Nil(t, b.after(time.Minute).Transmission)
	}
	assert.False(t, b.wanted("Gate 21"), "the gate is still held 40 minutes after it was given")

	b.wait(31 * time.Minute)
	assert.True(t, b.wanted("Gate 21"), "with nothing more heard of the aircraft, the hold runs out")
}

// Where the hold was lost all the same, the arrival is sent to another gate.
func TestAnArrivalWhoseGateIsHeldForAnotherIsSentToAnotherGate(t *testing.T) {
	b := boundForGate(t)
	b.wait(31 * time.Minute)
	require.True(t, b.wanted("Gate 21"))

	b.h.Tune(towerChannel)
	require.Nil(t, b.after(time.Second).Transmission, "it is on Tower's channel")
	b.h.Tune(groundChannel)
	changed := b.after(time.Second)
	require.NotNil(t, changed.Transmission)
	assert.Contains(t, changed.Transmission.Text, "TEST123, Gate 21 is occupied, taxi to Gate 20")
	assert.Equal(t, "another", b.book.holder("Gate 21"))
	assert.Equal(t, "flight-1", b.book.holder("Gate 20"))
	assert.Equal(t, "Gate 20", groundState(t, b.h).Stand)

	require.NoError(t, b.h.Played(t.Context()))
	assert.Nil(t, b.after(time.Minute).Transmission, "it is told once")
}

// UAL1047 was told "continue taxi to Gate A52" with SWA2079 parked on it, and stood 75
// metres off for forty minutes.
func TestAnArrivalWithAnotherAircraftOnItsGateIsSentToAnotherGate(t *testing.T) {
	b := boundForGate(t)
	b.parkedAt(contract.MotionStopped, 39.0078, -103.9868)

	changed := b.after(time.Second)
	require.NotNil(t, changed.Transmission)
	assert.Contains(t, changed.Transmission.Text, "TEST123, Gate 21 is occupied, taxi to Gate 20")
	assert.Equal(t, "flight-1", b.book.holder("Gate 20"))
	assert.Empty(t, b.book.holder("Gate 21"), "its own goes back")
}

func TestAnAircraftNotParkedOnTheGateLeavesItToTheArrival(t *testing.T) {
	for name, there := range map[string]struct {
		motion      contract.TrackMotion
		latitudeDeg float64
	}{
		"rolling past it":     {contract.MotionMoving, 39.0078},
		"beside it, 33 m off": {contract.MotionStopped, 39.0081},
	} {
		t.Run(name, func(t *testing.T) {
			b := boundForGate(t)
			b.parkedAt(there.motion, there.latitudeDeg, -103.9868)
			b.after(time.Second)
			state := groundState(t, b.h)
			assert.Equal(t, "Gate 21", state.Stand)
			assert.Zero(t, state.StandLostAt)
		})
	}
}

// With no other gate to give, nothing is said, no other gate is left held, and the
// aircraft's own stays its own for when the one on it leaves.
func TestWithNoOtherGateTheArrivalKeepsItsTaxi(t *testing.T) {
	b := boundForGate(t)
	for _, node := range gatedField().Nodes {
		if node.Kind == contract.SurfaceParking && node.Name != "Gate 21" {
			require.True(t, b.wanted(node.Name))
		}
	}
	b.parkedAt(contract.MotionStopped, 39.0078, -103.9868)

	b.after(time.Second)
	state := groundState(t, b.h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "Gate 21", state.Taxi.Destination)
	assert.Equal(t, "Gate 21", state.Stand)
	assert.Equal(t, "flight-1", b.book.holder("Gate 21"))
	looked := state.StandLostAt
	require.NotZero(t, looked)

	b.after(5 * time.Second)
	assert.Equal(t, looked, groundState(t, b.h).StandLostAt, "it does not look again on every report")
	b.after(11 * time.Second)
	assert.True(t, groundState(t, b.h).StandLostAt.After(looked))
}

// Another gate that is free, with the way to it held by a push, is not given now, and is
// not kept from anybody else. The aircraft's own is still held for it.
func TestAGateThatCannotBeReachedNowIsNotLeftHeld(t *testing.T) {
	zones := newAuthority()
	b := boundForGateOver(t, zones)
	for _, node := range gatedField().Nodes {
		if node.Kind == contract.SurfaceParking && node.Name != "Gate 21" && node.Name != "Gate 20" {
			require.True(t, b.wanted(node.Name))
		}
	}
	pushing, err := zones.Reserve(t.Context(), contract.ZonesAlong("FAA-COMPLEX", "pusher", "pushback",
		time.Now().Add(time.Hour), []string{"G20", "FAA_COMPLEX_A2"}))
	require.NoError(t, err)
	require.True(t, pushing.Granted)
	b.parkedAt(contract.MotionStopped, 39.0078, -103.9868)

	b.after(time.Second)
	state := groundState(t, b.h)
	require.NotZero(t, state.StandLostAt)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "Gate 21", state.Taxi.Destination)
	assert.Equal(t, "Gate 21", state.Stand)
	assert.Equal(t, "flight-1", b.book.holder("Gate 21"))
	assert.Empty(t, b.book.holder("Gate 20"))
}
