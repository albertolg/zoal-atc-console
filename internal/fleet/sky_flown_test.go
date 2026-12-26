package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// flownCruising is an aircraft level at eight thousand feet, heading east.
func flownCruising(at motion.Point) *motion.Flight {
	return motion.Airborne(motion.State{Position: at, AltitudeFt: 8000, HeadingDeg: 90, GroundspeedKts: 250},
		motion.PerformanceOf("A320"))
}

// flownParked is an aircraft on its stand at WEST.
func flownParked(at motion.Point) *motion.Flight {
	return motion.Parked(at, 90, 150, motion.PerformanceOf("A320"))
}

// A flight in the air is bound for its destination, named as every published
// field is; one on the ground, and one nobody here flies, are bound for
// nowhere yet.
func TestOnlyAFlightInTheAirIsBoundForItsDestination(t *testing.T) {
	f := newSky(&nowhere{}, nil)
	f.add("ai:aloft", flownCruising(worldEast), "WEST", " east ", nil, wire.TelemetrySnapshot{})
	f.add("ai:parked", flownParked(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})

	destination, at, flying := f.boundFor("ai:aloft")
	assert.True(t, flying)
	assert.Equal(t, "EAST", destination)
	assert.Equal(t, worldEast, at)

	for _, id := range []string{"ai:parked", "ai:nobody"} {
		destination, _, flying = f.boundFor(id)
		assert.False(t, flying, id)
		assert.Empty(t, destination, id)
	}
}

// An aircraft given somewhere to go turns for it on its own navigation, with
// nobody on the radio telling it to.
func TestAFlightAddedTowardAPlaceTurnsForIt(t *testing.T) {
	f := newSky(&nowhere{}, nil)
	north := motion.Destination(worldWest, 0, 60)
	f.add("ai:toward", flownCruising(worldWest), "WEST", "EAST", &north, wire.TelemetrySnapshot{})
	f.add("ai:nowhere", flownCruising(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})
	for _, flown := range f.flights {
		for range 240 {
			flown.flight.Advance(0.5)
		}
	}
	toward, _ := f.state("ai:toward")
	straight, _ := f.state("ai:nowhere")
	assert.InDelta(t, 0, motion.AngleDiff(0, toward.Flight.State.HeadingDeg), 5, "north, to where it is going")
	assert.InDelta(t, 90, straight.Flight.State.HeadingDeg, 1, "given nowhere to go, it holds its heading")
}

// A stand is chosen clear of the aircraft standing on the field, by their
// size: what is on the ground is reported with its type, what is overhead is
// not.
func TestTheAircraftOnTheGroundAreReportedWithTheirTypes(t *testing.T) {
	f := newSky(&nowhere{}, nil)
	f.add("ai:parked", flownParked(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})
	f.identify("ai:parked", "ACA451", "BCS3", 0xC18001)
	f.add("ai:aloft", flownCruising(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})

	assert.Equal(t, []parkedAircraft{{at: worldWest, icaoType: "BCS3"}}, f.onGround())
	assert.True(t, f.has("ai:parked"))
	f.remove("ai:parked")
	assert.False(t, f.has("ai:parked"))
	assert.Empty(t, f.onGround())
}

// A spot is free once the aircraft nearest it is standClear away.
func TestASpotIsOccupiedByAnAircraftWithinStandClearOfIt(t *testing.T) {
	f := newSky(&nowhere{}, nil)
	assert.False(t, f.occupied(worldWest), "nobody flown, nothing occupied")
	f.add("ai:parked", flownParked(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})

	away := func(metres float64) motion.Point {
		return motion.Destination(worldWest, 90, metres/motion.MetresPerNM)
	}
	assert.True(t, f.occupied(worldWest))
	assert.True(t, f.occupied(away(standClear-5)))
	assert.False(t, f.occupied(away(standClear+5)))
}

// A flight this console does not fly has no state, no sample, no telemetry
// and no end, and an instruction for it reaches no other aircraft: a pilot
// acts on what it read back after the aircraft may have left.
func TestAFlightThatLeftHasNothingToReport(t *testing.T) {
	f := newSky(&nowhere{}, nil)
	f.add("ai:other", flownCruising(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})
	before, _ := f.state("ai:other")

	const left = "ai:left"
	f.obey(left, []contract.Element{contract.FlyHeading(180, contract.TurnEither)})
	_, found := f.Position(left)
	assert.False(t, found)
	_, found = f.Ahead(left)
	assert.False(t, found)
	_, found = f.state(left)
	assert.False(t, found)
	assert.False(t, f.arrived(left))
	assert.Equal(t, wire.TelemetrySnapshot{}, f.position(left)(time.Now()))

	after, _ := f.state("ai:other")
	assert.Equal(t, before, after)
	assert.Equal(t, []string{"ai:other"}, f.IDs())
}

// A flight taken over from another console is where that console left it until
// it is first stepped, on the radar and in its own telemetry: its last sample
// is in the past, and an empty report in between would put it off the map.
func TestAFlightTakenOverIsWhereItWasLeftUntilItIsStepped(t *testing.T) {
	a, b := newSky(&nowhere{}, nil), newSky(&nowhere{}, nil)
	a.add("ai:over", flownCruising(worldWest), "WEST", "EAST", nil,
		wire.TelemetrySnapshot{COM1FreqMHz: 132.45, ActiveCOM: 1, TransponderCode: 4776})
	left, ok := a.state("ai:over")
	require.True(t, ok)
	left.Simulated = time.Now().Add(-10 * time.Second)
	require.NoError(t, b.resume("ai:over", &left, nil))

	at, ok := b.Position("ai:over")
	require.True(t, ok)
	assert.Equal(t, left.Flight.State, at)
	report := b.position("ai:over")(time.Now())
	assert.Equal(t, worldWest, motion.At(report.LatitudeDeg, report.LongitudeDeg))
	assert.InDelta(t, 8000, report.AltitudeFtMSL, 0.1)
	assert.InDelta(t, 132.45, report.COM1FreqMHz, 0.001, "on the radio it was left on")
	assert.Equal(t, 4776, report.TransponderCode)
}

// A flight saved by a build that knew a way of steering this one does not is
// refused, rather than flown on with nobody steering it.
func TestAFlightThatCannotBeRestoredIsNotFlown(t *testing.T) {
	f := newSky(&nowhere{}, nil)
	f.add("ai:over", flownCruising(worldWest), "WEST", "EAST", nil, wire.TelemetrySnapshot{})
	saved, _ := f.state("ai:over")
	f.remove("ai:over")
	saved.Flight.Steerer = &motion.SteererSnapshot{Kind: "from a later build"}

	require.Error(t, f.resume("ai:over", &saved, nil))
	assert.False(t, f.has("ai:over"))
}

// The pilot of a flight is done with the radio once it has departed, landed
// and taxied in to a stand; one that only stands at a stand is starting its
// day.
func TestAFlightHasArrivedOnceItDepartedLandedAndParked(t *testing.T) {
	in := motion.Snapshot{State: motion.State{Position: worldEast, OnGround: true}, Perf: motion.PerformanceOf("A320"),
		Phase: motion.PhaseStopped, Landed: true, AtStand: true}
	taxiing, neverLanded := in, in
	taxiing.Phase, taxiing.AtStand = motion.PhaseTaxiing, false
	neverLanded.Landed = false
	for _, c := range []struct {
		name    string
		state   flownState
		arrived bool
	}{
		{"in at its gate", flownState{Flight: in, Departed: true}, true},
		{"still taxiing in", flownState{Flight: taxiing, Departed: true}, false},
		{"moved from stand to stand", flownState{Flight: neverLanded, Departed: true}, false},
		{"not departed", flownState{Flight: in}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSky(&nowhere{}, nil)
			require.NoError(t, f.resume("ai:in", &c.state, nil))
			assert.Equal(t, c.arrived, f.arrived("ai:in"))
		})
	}
}

// A taxi of the fleet's stops behind another of its aircraft ahead in the
// lane, and not for one parked there, which would hold it short of the gate
// forever.
func TestATaxiStopsBehindTheFleetsOwnAircraftButNotAParkedOne(t *testing.T) {
	ahead := motion.Destination(worldWest, 90, 0.2)
	end := motion.Destination(worldWest, 90, 0.4)
	for _, c := range []struct {
		name  string
		phase motion.Phase
		stops bool
	}{
		{"stopped on the taxiway", motion.PhaseStopped, true},
		{"parked", motion.PhaseParked, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSky(&nowhere{}, nil)
			other := flownParked(ahead)
			other.Phase = c.phase
			f.add("ai:ahead", other, "WEST", "EAST", nil, wire.TelemetrySnapshot{})
			taxi := flownParked(worldWest)
			taxi.Taxi([]motion.Point{worldWest, end}, nil)
			f.add("ai:taxi", taxi, "WEST", "EAST", nil, wire.TelemetrySnapshot{})
			for range 1200 {
				f.keepDistance()
				taxi.Advance(0.25)
			}
			assert.Less(t, taxi.State.GroundspeedKts, 0.5, "it came to rest")
			gap := motion.DistanceNM(taxi.State.Position, ahead) * motion.MetresPerNM
			if c.stops {
				assert.Equal(t, motion.PhaseTaxiing, taxi.Phase, "still on its way")
				assert.Greater(t, gap, 50.0, "behind the other, not inside it")
				assert.Less(t, motion.DistanceNM(worldWest, taxi.State.Position), 0.2)
				return
			}
			assert.Less(t, motion.DistanceNM(taxi.State.Position, end)*motion.MetresPerNM, 20.0, "at the end of its route")
		})
	}
}
