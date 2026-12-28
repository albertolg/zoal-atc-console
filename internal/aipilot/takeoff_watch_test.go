package aipilot_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

const takeoffWarning = "ai aircraft cleared for takeoff has not moved"

// departure is a pilot at 08R whose clock and speed the test sets.
type departure struct {
	pilots *aipilot.Pilots
	log    *lockedLog
	ahead  atomic.Int64
	moving atomic.Bool
}

func (d *departure) now() time.Time { return time.Now().Add(time.Duration(d.ahead.Load())) }

// later moves the clock on and gives the pilots time to look.
func (d *departure) later(by time.Duration) {
	d.ahead.Add(int64(by))
	time.Sleep(100 * time.Millisecond)
}

func (d *departure) hears(kinds ...contract.ElementKind) {
	var elements []contract.Element
	for _, kind := range kinds {
		elements = append(elements, contract.OnRunway(kind, "08R"))
	}
	d.pilots.Heard(aipilot.Heard{FlightID: aircraft.FlightID, Generation: 1, At: d.now(), Elements: elements})
	time.Sleep(100 * time.Millisecond)
}

func atMiami(t *testing.T) *departure {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	_, own, streams := openConsole(t)
	d := &departure{log: &lockedLog{}}
	pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a"},
		aipilot.PilotsConfig{Every: 10 * time.Millisecond, Now: d.now,
			Standing: func(string) (motion.Standing, bool) {
				return motion.Standing{Phase: motion.PhaseTaxiing, Position: motion.At(25.8, -80.3), Runway: "08R",
					Waiting: motion.WaitingTraffic, Neighbour: "ai:tt:240547"}, true
			}}, slog.New(slog.NewTextHandler(d.log, nil)))
	require.NoError(t, err)
	d.pilots = pilots
	require.NoError(t, cockpit.Board(ctx, aircraft, func(time.Time) wire.TelemetrySnapshot {
		kts := 0.0
		if d.moving.Load() {
			kts = 12
		}
		return wire.TelemetrySnapshot{LatitudeDeg: 25.8, LongitudeDeg: -80.3, OnGround: true, GroundspeedKts: kts, COM1FreqMHz: 118.3}
	}))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
	go func() { _ = pilots.Run(ctx) }()
	return d
}

// AAL1445 at Miami on 27 December was cleared for takeoff on 08R, read it back and
// never moved, and the log did not say what it waited for.
func TestAnAircraftClearedForTakeoffThatStandsIsReportedOnce(t *testing.T) {
	d := atMiami(t)
	d.hears(contract.ElementClearedTakeoff)
	d.later(aipilot.TakeoffStandsAfter / 2)
	assert.Zero(t, d.log.count(takeoffWarning))
	d.later(aipilot.TakeoffStandsAfter)
	d.later(aipilot.TakeoffStandsAfter)
	assert.Equal(t, 1, d.log.count(takeoffWarning), "once, not each tick")
	for _, said := range []string{"phase=taxiing", "runway=08R", "waiting_for=traffic_ahead", "neighbour=ai:tt:240547", "latitude=25.8"} {
		assert.Equal(t, 1, d.log.count(said), said)
	}

	d.moving.Store(true)
	d.later(time.Second)
	d.moving.Store(false)
	d.later(time.Second)
	d.later(2 * aipilot.TakeoffStandsAfter)
	assert.Equal(t, 2, d.log.count(takeoffWarning), "and again when it stops again")
}

// One waiting as it was told is not reported.
func TestAnAircraftWhoseTakeoffWasTakenBackIsNotReported(t *testing.T) {
	d := atMiami(t)
	d.hears(contract.ElementLineUpAndWait)
	d.later(2 * aipilot.TakeoffStandsAfter)
	d.hears(contract.ElementClearedTakeoff)
	d.later(aipilot.TakeoffStandsAfter / 2)
	d.hears(contract.ElementHoldPosition, contract.ElementHoldShort)
	d.later(2 * aipilot.TakeoffStandsAfter)
	assert.Zero(t, d.log.count(takeoffWarning))
}

// The console that flies the aircraft on goes on counting, and one that already
// reported it is not followed by another saying the same.
func TestAStandingDepartureIsStillWatchedAfterAHandover(t *testing.T) {
	d := atMiami(t)
	d.hears(contract.ElementClearedTakeoff)
	d.later(aipilot.TakeoffStandsAfter / 2)

	resume := func() {
		snapshot, found := d.pilots.Snapshot(aircraft.FlightID)
		require.True(t, found)
		kept, err := json.Marshal(snapshot)
		require.NoError(t, err)
		var restored aipilot.MindSnapshot
		require.NoError(t, json.Unmarshal(kept, &restored))
		d.pilots.Resume(aircraft.FlightID, restored)
	}
	resume()
	d.later(aipilot.TakeoffStandsAfter * 2 / 3)
	assert.Equal(t, 1, d.log.count(takeoffWarning))
	resume()
	d.later(aipilot.TakeoffStandsAfter)
	assert.Equal(t, 1, d.log.count(takeoffWarning))
}
