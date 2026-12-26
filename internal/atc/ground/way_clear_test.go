package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// reportAfter is the aircraft's next position report, some time after the last.
func reportAfter(t *testing.T, h *scenario.Harness, after time.Duration, world contract.WorldView) atcruntime.Result {
	t.Helper()
	h.Advance(after)
	result, err := h.World(world).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result
}

// clearForLongEnough is a held aircraft's reports of this way ahead, clear, up
// to the one that sends it on.
func clearForLongEnough(t *testing.T, h *scenario.Harness, world contract.WorldView) atcruntime.Result {
	t.Helper()
	require.Nil(t, reportAfter(t, h, 0, world).Transmission)
	require.Nil(t, reportAfter(t, h, 8*time.Second, world).Transmission)
	return reportAfter(t, h, 2*time.Second, world)
}

// At a simulated O'Hare most holds ended as the aircraft ahead turned out of the
// 45 degrees that count, and one in six was given again within ten seconds. An
// aircraft out of them for a moment has not gone.
func TestAnAircraftAheadThatSlipsAsideForAMomentKeepsTheHold(t *testing.T) {
	h := heldForSpacing(t, judgementStub{Intent: "readback", Confidence: 0.9})
	_, err := h.Pilot(t.Context(), "hold position, test one two three")
	require.NoError(t, err)
	since := groundState(t, h).SpacingHeldAt

	aside := along(t, 80, false)
	aside.Ownship.HeadingDeg += 60
	for range 3 {
		require.Nil(t, reportAfter(t, h, 2*time.Second, aside).Transmission)
		require.Nil(t, reportAfter(t, h, 6*time.Second, aside).Transmission)
		require.Nil(t, reportAfter(t, h, 2*time.Second, along(t, 80, false)).Transmission)
	}
	state := groundState(t, h)
	assert.Equal(t, "ac23", state.SpacingHeld)
	assert.True(t, state.HoldReadBack, "the same hold, already read back")
	assert.Equal(t, since, state.SpacingHeldAt, "and the wait to be routed round it is no longer")

	going := clearForLongEnough(t, h, aside)
	require.NotNil(t, going.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
}

// An aircraft whose reports have stopped has not gone, so it keeps a hold, for
// as long as surveillance would keep it. It never begins one.
func TestAnOldReportKeepsAHoldForAWhileAndNeverBeginsOne(t *testing.T) {
	seen := func(world contract.WorldView, at time.Time, class contract.TrackClass) contract.WorldView {
		world.Tracks[0].ObservedAt, world.Tracks[0].Class = at, class
		return world
	}
	h := heldForSpacing(t)
	for range 7 {
		result := reportAfter(t, h, 17*time.Second, seen(along(t, 80, false), scenarioNow, contract.TrackStaleParticipant))
		require.Nil(t, result.Transmission)
		require.True(t, groundState(t, h).ClearSince.IsZero())
	}
	require.Nil(t, reportAfter(t, h, 2*time.Second, seen(along(t, 80, false), scenarioNow, contract.TrackStaleParticipant)).Transmission)
	going := reportAfter(t, h, 10*time.Second, seen(along(t, 80, false), scenarioNow, contract.TrackStaleParticipant))
	require.NotNil(t, going.Transmission, "two minutes on it is taken to have gone")
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)

	free := taxiing(t)
	old := reportAfter(t, free, 30*time.Second, seen(along(t, 80, true), scenarioNow, contract.TrackStaleParticipant))
	assert.Nil(t, old.Transmission)
	assert.Empty(t, groundState(t, free).SpacingHeld)
}

// Traffic that comes and goes in front of a held aircraft must not start its
// wait again, or two nose to nose would never be routed round each other.
func TestAFlickeringStandoffIsStillRoutedRound(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 27"}), zones)
	h.World(onRamp("l1", "e", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to runway two seven")
	require.NoError(t, err)
	zones.give(rampZone("aca763", "e", "l1"))

	now := scenarioNow
	nose := func(speed float64) contract.WorldView {
		return onRamp("l1", "e", speed, rampAircraft("aca763", "A320", "l1", "e", 0.35, now))
	}
	require.NotNil(t, reportAfter(t, h, 0, nose(12)).Transmission)
	for range 15 {
		now = now.Add(10 * time.Second)
		if result := reportAfter(t, h, 6*time.Second, onRamp("l1", "e", 0)); result.Transmission != nil {
			t.Fatalf("sent on into it: %s", result.Transmission.Text)
		}
		if result := reportAfter(t, h, 4*time.Second, nose(0)); result.Transmission != nil {
			assert.Contains(t, result.Transmission.Text, "traffic ahead, new route")
			return
		}
		if result := reportAfter(t, h, 0, nose(0)); result.Transmission != nil {
			assert.Contains(t, result.Transmission.Text, "traffic ahead, new route")
			return
		}
	}
	t.Fatal("never routed round")
}

// An arrival giving way takes its pavement back when the lane clears, gives it
// back when somebody else comes out, and is sent on once.
func TestALaneThatClearsForAMomentIsStillGivenWayTo(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}), zones)
	h.World(onRamp("sw", "w", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to gate one")
	require.NoError(t, err)

	const lane = "segment:R_L1|R_W"
	pushed := rampAircraft("jza780", "CRJ7", "l1", "l1", 0, scenarioNow)
	held := reportAfter(t, h, 0, onRamp("w", "l1", 12, pushed))
	require.NotNil(t, held.Transmission)
	heard(t, h, held.Transmission.ID)
	require.Nil(t, reportAfter(t, h, 2*time.Second, onRamp("w", "l1", 0)).Transmission)
	assert.Contains(t, zones.placesAt("RAMP", "flight-1"), lane)
	require.Nil(t, reportAfter(t, h, 2*time.Second, onRamp("w", "l1", 0, pushed)).Transmission)
	assert.NotContains(t, zones.placesAt("RAMP", "flight-1"), lane)
	assert.NotNil(t, clearForLongEnough(t, h, onRamp("w", "l1", 0)).Transmission)
}

// An old report keeps a hold, but not one of an aircraft behind. At O'Hare
// SKW4991 came off 27C with UAL2465 behind it. Held for an aircraft in front, it
// goes on once that has gone, whatever was last seen of the one behind.
func TestAnOldReportOfAnAircraftBehindKeepsNoHold(t *testing.T) {
	for name, motion := range map[string]contract.TrackMotion{"stopped": contract.MotionStopped, "moving away": contract.MotionMoving} {
		t.Run(name, func(t *testing.T) {
			h, err := scenario.New(ground.New(ground.Dependencies{
				Model: judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}),
				Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
					return ohareEchoTwo(), true, nil
				}),
				Zones: newAuthority(),
			}))
			require.NoError(t, err)
			h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel}).Tune(groundChannel)
			world := standingAt(41.987802, -87.914992)
			world.Ownship.HeadingDeg = 241.9
			issuedTaxi(t, h, world)

			aircraft := func(id string, lat, lon float64) contract.Track {
				return contract.Track{
					ID: "participant:" + id, FlightID: id, AircraftType: "B738", Class: contract.TrackParticipant,
					Identification: contract.IdentificationReported, LatitudeDeg: lat, LongitudeDeg: lon, OnGround: true,
					ObservedAt: scenarioNow, Actor: contract.ActorAircraft, Motion: contract.MotionStopped,
				}
			}
			behind := aircraft("ual2465", 41.988031, -87.914262)
			behind.Motion = motion
			if motion == contract.MotionMoving {
				behind.GroundspeedKts, behind.GroundTrackDeg = 10, 61.9
			}
			world.Tracks = []contract.Track{aircraft("rpa3653", 41.98760, -87.91550)}
			held := reportAfter(t, h, 2*time.Second, world)
			require.NotNil(t, held.Transmission)
			heard(t, h, held.Transmission.ID)

			front := world.Tracks[0]
			world.Tracks = []contract.Track{front, behind}
			require.Nil(t, reportAfter(t, h, 40*time.Second, world).Transmission)
			require.True(t, groundState(t, h).ClearSince.IsZero(), "an old report of the one in front")

			world.Tracks = []contract.Track{behind}
			going := clearForLongEnough(t, h, world)
			require.NotNil(t, going.Transmission)
			assert.Contains(t, going.Transmission.Text, "continue taxi")
		})
	}
}
