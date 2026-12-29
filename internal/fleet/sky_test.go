package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

type nowhere struct{}

func (*nowhere) Runway(string, string) (motion.Runway, bool)                            { return motion.Runway{}, false }
func (*nowhere) Fix(string, motion.Point) (motion.Point, bool)                          { return motion.Point{}, false }
func (*nowhere) Procedure(string, string, string) ([]motion.Leg, bool)                  { return nil, false }
func (*nowhere) ApproachFrom(string, string, string, string) ([]motion.Leg, bool)       { return nil, false }
func (*nowhere) MissedApproach(string, string, string) ([]motion.Leg, bool)             { return nil, false }
func (*nowhere) HoldShort(string, []motion.Point, []string) []motion.Point              { return nil }
func (*nowhere) Variation(motion.Point) float64                                         { return 0 }
func (*nowhere) Exit(string, string, motion.Point, float64, motion.Size) []motion.Point { return nil }

// The fleet flies Lead ahead of the clock, and what it has computed is never
// taken back, even when the pilot acts on a new instruction in between
// (docs/architecture/traffic.md, "Time").
func TestTheFleetFliesAheadAndNeverRewritesThePast(t *testing.T) {
	ctx := t.Context()
	f := newSky(&nowhere{}, nil)
	f.every = 50 * time.Millisecond
	flight := motion.Airborne(motion.State{Position: motion.At(45, -75), AltitudeFt: 8000, HeadingDeg: 90, GroundspeedKts: 250},
		motion.Performance{ClimbKts: 250, CruiseKts: 450, ClimbFPM: 2000, DescentFPM: 1800})
	f.add("ai:test", flight, "CYOW", "CYYZ", nil, wire.TelemetrySnapshot{})
	go func() { _ = f.run(ctx) }()

	require.Eventually(t, func() bool {
		ahead, ok := f.Ahead("ai:test")
		return ok && time.Until(ahead.At) > Lead-200*time.Millisecond
	}, time.Second, 10*time.Millisecond, "the newest sample is about Lead ahead")
	promised, _ := f.Ahead("ai:test")

	f.obey("ai:test", []contract.Element{contract.FlyHeading(180, contract.TurnEither)})
	time.Sleep(Lead + 300*time.Millisecond)
	lived, ok := f.Position("ai:test")
	require.True(t, ok)
	f.mu.Lock()
	kept, found := f.flights["ai:test"].trajectory.At(promised.At)
	f.mu.Unlock()
	require.True(t, found)
	assert.Equal(t, promised.State, kept, "the sample published before the turn is the one that was lived")
	assert.Greater(t, lived.HeadingDeg, 90.0, "and the turn came after it")
}

// What a cockpit is sent for an AI aircraft is its newest sample, about Lead
// ahead of the clock, under its own identity.
func TestTheFleetDrawsItsAircraftAhead(t *testing.T) {
	ctx := t.Context()
	drawn := traffic.NewMemoryStore(nil)
	f := newSky(&nowhere{}, drawn)
	f.every = 50 * time.Millisecond
	flight := motion.Airborne(motion.State{Position: motion.At(45, -75), AltitudeFt: 8000, HeadingDeg: 90, GroundspeedKts: 250},
		motion.Performance{ClimbKts: 250, CruiseKts: 450, ClimbFPM: 2000, DescentFPM: 1800})
	f.add("ai:test", flight, "CYOW", "CYYZ", nil, wire.TelemetrySnapshot{})
	f.identify("ai:test", "JZA450", "CRJ9", 0xC18001)
	go func() { _ = f.run(ctx) }()

	require.Eventually(t, func() bool {
		all, _ := drawn.Participants(ctx, time.Now(), time.Minute)
		return len(all) == 1 && time.Until(all[0].ObservedAt) > Lead-700*time.Millisecond
	}, 3*time.Second, 50*time.Millisecond)
	all, _ := drawn.Participants(ctx, time.Now(), time.Minute)
	assert.Equal(t, "JZA450", all[0].Callsign)
	assert.Equal(t, uint32(0xC18001), all[0].ModeS)
	assert.InDelta(t, 8000, all[0].State.AltFtMSL, 1)
}

// How often each AI aircraft is written for drawing follows what it is doing
// (docs/architecture/traffic.md, "How often: measured").
func TestAnAIAircraftIsDrawnAsOftenAsWhatItIsDoingNeeds(t *testing.T) {
	perf := motion.PerformanceOf("A320")
	stand := motion.At(45.33, -75.66)

	parked := motion.Parked(stand, 160, 374, perf)
	assert.Equal(t, drawEveryStill, drawInterval(parked), "standing still")
	assert.Equal(t, drawEveryMoving, dueIn(parked, false), "just stopped: said at once")
	assert.Equal(t, drawEveryStill, dueIn(parked, true), "still since it was last written")

	pushed := motion.Parked(stand, 160, 374, perf)
	pushed.Pushback([]motion.Point{stand, motion.Destination(stand, 340, 0.03)}, 70)
	assert.Equal(t, drawEvery, drawInterval(pushed), "pushed back: a tug turns it at once")

	taxiing := motion.Parked(stand, 160, 374, perf)
	taxiing.Taxi([]motion.Point{stand, motion.At(45.325, -75.65)}, nil)
	for range 40 {
		taxiing.Advance(0.25)
	}
	assert.Equal(t, drawEveryMoving, drawInterval(taxiing), "taxiing, its nosewheel eased")

	high := motion.Airborne(motion.State{Position: motion.At(45.0, -75.0), AltitudeFt: 8000, HeadingDeg: 250, GroundspeedKts: 250}, perf)
	assert.Equal(t, drawEveryMoving, drawInterval(high), "flying")
}
