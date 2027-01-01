package fleet

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// flownKept is a parked aircraft as the fleet keeps it.
func flownKept(t *testing.T, aircraft aipilot.Aircraft, change func(*kept)) []byte {
	t.Helper()
	k := kept{Aircraft: aircraft, Radio: aipilot.Radio{Tuned: 121_900_000, Squawk: 4776},
		Flown: flownState{Flight: flownParked(worldWest).Snapshot(), Simulated: time.Now(), Origin: "WEST", Destination: "EAST"}}
	if change != nil {
		change(&k)
	}
	body, err := json.Marshal(k)
	require.NoError(t, err)
	return body
}

func flownSave(t *testing.T, store *redisstore.AIAircraftStore, flightID string, body []byte, at time.Time) {
	t.Helper()
	written, err := store.Save(t.Context(), flightID, 1, body, nil, at)
	require.NoError(t, err)
	require.True(t, written)
}

// A saved aircraft that cannot be flown on is given up, so the sweep ends its
// session rather than finding it kept forever, and it stops no other from
// being adopted.
func TestAKeptAircraftThatCannotFlyOnIsGivenUp(t *testing.T) {
	for _, c := range []struct {
		name string
		body func(t *testing.T) []byte
		age  time.Duration
	}{
		{"too long unflown", func(t *testing.T) []byte { return flownKept(t, taxiing, nil) }, keptFor + time.Second},
		{"unreadable", func(*testing.T) []byte { return []byte(`not json`) }, 0},
		{"steered as this build cannot", func(t *testing.T) []byte {
			return flownKept(t, taxiing, func(k *kept) {
				k.Flown.Flight.Steerer = &motion.SteererSnapshot{Kind: "from a later build"}
			})
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
			now := time.Now()
			flownSave(t, a.holder.store, taxiing.FlightID, c.body(t), now.Add(-c.age))
			flownSave(t, a.holder.store, scheduled.FlightID, flownKept(t, scheduled, nil), now)
			a.holder.saved = now // adopting only

			a.holder.tick(t.Context())
			require.True(t, a.holder.Holding())
			assert.Equal(t, []string{scheduled.FlightID}, a.cockpit.Aboard())
			assert.Equal(t, []string{scheduled.FlightID}, a.fleet.IDs())
			still, err := a.holder.store.Kept(t.Context(), taxiing.FlightID)
			require.NoError(t, err)
			assert.False(t, still)
		})
	}
}

// An aircraft another console still holds the lease of is not flown twice: it
// is left kept, and taken on once that console lets it go.
func TestAKeptAircraftStillHeldElsewhereIsTriedAgain(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	_, other := newFlownConsole(t, prefix, "console-b")
	lease, err := other.Claim(t.Context(), taxiing.FlightID)
	require.NoError(t, err)
	flownSave(t, a.holder.store, taxiing.FlightID, flownKept(t, taxiing, nil), time.Now())

	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	assert.Empty(t, a.fleet.IDs(), "nor drawn where the other console draws it")
	still, err := a.holder.store.Kept(t.Context(), taxiing.FlightID)
	require.NoError(t, err)
	require.True(t, still)

	require.NoError(t, other.Release(t.Context(), lease))
	a.holder.tick(t.Context())
	assert.Equal(t, []string{taxiing.FlightID}, a.cockpit.Aboard())
	radio, ok := a.cockpit.Radio(taxiing.FlightID)
	require.True(t, ok)
	assert.Equal(t, aipilot.Radio{Tuned: 121_900_000, Squawk: 4776}, radio)
}

// An aircraft the cockpit will not take is not left flying with nobody in it.
func TestAKeptAircraftTheCockpitRefusesIsNotFlown(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	flownSave(t, a.holder.store, taxiing.FlightID,
		flownKept(t, aipilot.Aircraft{FlightID: "a real pilot's", Callsign: "ACA451"}, nil), time.Now())
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	assert.Empty(t, a.fleet.IDs())
	assert.Empty(t, a.holder.aircraft())
}

// Only the fleet's holder adopts and saves, and one that could not read what
// is kept adopts it as soon as it can.
func TestKeptAircraftWaitForAHolderThatCanReadThem(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	flownSave(t, a.holder.store, taxiing.FlightID, flownKept(t, taxiing, nil), time.Now())
	a.holder.adopt(t.Context(), time.Now())
	require.Empty(t, a.cockpit.Aboard(), "it does not hold the fleet")

	working := a.holder.store
	broken, client := flownStore(t, prefix)
	require.NoError(t, client.Close())
	a.holder.store = broken
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	require.Empty(t, a.cockpit.Aboard())

	a.holder.store = working
	a.holder.tick(t.Context())
	assert.Equal(t, []string{taxiing.FlightID}, a.cockpit.Aboard())
}

// One aircraft that cannot be saved costs the others nothing: neither one
// nobody recorded boarding, nor one with no flight behind it, nor one whose
// numbers have gone bad.
func TestAnAircraftThatCannotBeSavedDoesNotStopTheRest(t *testing.T) {
	t.Parallel()
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	named := func(id string) aipilot.Aircraft {
		return aipilot.Aircraft{FlightID: "ai:op:" + id, Callsign: id, ICAOType: "BCS3"}
	}
	a.flownBoard(t, scheduled)
	unrecorded, unflown, bad := named("UNRECORDED"), named("UNFLOWN"), named("BAD")
	a.flownBoard(t, unrecorded)
	a.holder.drop(unrecorded.FlightID)
	a.flownBoard(t, unflown)
	a.fleet.remove(unflown.FlightID)
	broken := flownParked(worldWest)
	broken.State.AltitudeFt = math.NaN()
	a.fleet.add(bad.FlightID, broken, "WEST", "EAST", nil, wire.TelemetrySnapshot{COM1FreqMHz: 121.9, ActiveCOM: 1})
	require.NoError(t, a.cockpit.Board(t.Context(), bad, a.fleet.position(bad.FlightID)))
	a.holder.boarded(bad)

	assert.Empty(t, a.holder.save(t.Context(), time.Now()), "nobody newer has the fleet")
	saved, err := a.holder.store.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, scheduled.FlightID, saved[0].FlightID)
}

// An aircraft that left the cockpit has no radio to keep, and half an aircraft
// is not kept.
func TestAnAircraftOutOfItsCockpitIsNotKept(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	a.flownBoard(t, scheduled)
	_, _, ok := a.holder.keep(scheduled)
	require.True(t, ok)
	require.NoError(t, a.cockpit.Drop(t.Context(), scheduled.FlightID, "lease_lost"))
	_, _, ok = a.holder.keep(scheduled)
	assert.False(t, ok)
}

// A console without the fleet writes nothing, and a save Redis did not take is
// not a newer holder's: neither is a reason to hand the fleet over.
func TestASaveThatWritesNothingDoesNotLoseTheFleet(t *testing.T) {
	t.Parallel()
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	a.flownBoard(t, scheduled)
	working := a.holder.store
	assert.Empty(t, a.holder.save(t.Context(), time.Now()))
	saved, err := working.Load(t.Context())
	require.NoError(t, err)
	assert.Empty(t, saved, "it does not hold the fleet")

	broken, client := flownStore(t, prefix)
	require.NoError(t, client.Close())
	a.holder.store = broken
	a.holder.tick(t.Context())
	assert.True(t, a.holder.Holding())
	assert.Equal(t, []string{scheduled.FlightID}, a.cockpit.Aboard())
	a.holder.store = working
	assert.Empty(t, a.holder.save(t.Context(), time.Now()))
	still, err := working.Kept(t.Context(), scheduled.FlightID)
	require.NoError(t, err)
	assert.True(t, still, "saved once Redis is back")
}
