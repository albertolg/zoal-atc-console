package approach_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// besideFinal is where an aircraft is relative to 08R's final: miles out along
// the extended centreline and miles left of it, the inverse of relativeTo.
func besideFinal(own contract.AircraftState) (outboundNM, leftNM float64) {
	return onFinal08R(own.Position())
}

// flownArrival is one simulated arrival: what was said, and where the aircraft was
// across final at its worst.
type flownArrival struct {
	said []string
	// overshootNM is the furthest the aircraft went through final to the far
	// side of the one it was vectored on, before the clearance and after it.
	overshootNM float64
	cleared     bool
}

// flyLikeAnAirliner flies the aircraft on what this position tells it the way
// an airliner does: nothing for the seconds it takes to hear and answer an
// instruction, then a turn at twenty-five degrees of bank at its groundspeed,
// a descent at 1,500 feet a minute, and a speed it is given flown at, slowing a
// knot a second. Positions reach the controller every eight seconds, as the
// console sees them. After the approach clearance it flies the intercept
// heading until it meets final and then tracks the localizer, so what happens
// on the join is measured too. A wind blowing across final toward its left
// side sets the aircraft over the ground by driftLeftKts, which a controller
// working from the heading cannot see.
func flyLikeAnAirliner(t *testing.T, h *scenario.Harness, world contract.WorldView, minutes int, driftLeftKts float64, radar bool) flownArrival {
	t.Helper()
	const step = 2.0
	const responseSeconds = 8.0
	own := world.Ownship
	normalSpeed := own.GroundspeedKts
	heading, target, speed := own.HeadingDeg, own.AltitudeFtMSL, own.GroundspeedKts
	pendingHeading, pendingIn := 0.0, -1.0
	startSide := 0.0
	var result flownArrival
	onFinal := false
	elapsed := 0.0
	for elapsed < float64(minutes)*60 {
		if pendingIn >= 0 {
			pendingIn -= step
			if pendingIn < 0 {
				heading = pendingHeading
			}
		}
		if result.cleared && !onFinal {
			_, left := besideFinal(own)
			if math.Signbit(left) != math.Signbit(startSide) || math.Abs(left) < 0.1 {
				onFinal = true
			}
		}
		if onFinal {
			// Tracking the localizer: crabbed into the wind, and turned back
			// toward the centreline from either side of it.
			_, left := besideFinal(own)
			crab := math.Asin(driftLeftKts/own.GroundspeedKts) * 180 / math.Pi
			heading = trueCourse08R + crab + math.Max(-30, math.Min(30, left*30))
		}
		metres := own.GroundspeedKts * 1852 / 3600
		rate := 9.80665 * math.Tan(25*math.Pi/180) / metres * 180 / math.Pi * step
		turn := math.Mod(heading-own.HeadingDeg+540, 360) - 180
		turn = math.Max(-rate, math.Min(rate, turn))
		own.HeadingDeg = math.Mod(own.HeadingDeg+turn+360, 360)
		switch {
		case own.GroundspeedKts > speed:
			own.GroundspeedKts = math.Max(speed, own.GroundspeedKts-step)
		case own.GroundspeedKts < speed:
			own.GroundspeedKts = math.Min(speed, own.GroundspeedKts+step)
		}
		miles := own.GroundspeedKts * step / 3600
		own.LatitudeDeg += miles * math.Cos(own.HeadingDeg*math.Pi/180) / 60
		own.LongitudeDeg += miles * math.Sin(own.HeadingDeg*math.Pi/180) / (60 * math.Cos(own.LatitudeDeg*math.Pi/180))
		// A wind blowing across final, toward its left side.
		drift := driftLeftKts * step / 3600
		own.LatitudeDeg += drift * math.Sin(trueCourse08R*math.Pi/180) / 60
		own.LongitudeDeg -= drift * math.Cos(trueCourse08R*math.Pi/180) / (60 * math.Cos(own.LatitudeDeg*math.Pi/180))
		// What the radar sees: the track over the ground, the heading with
		// the drift in it (#1112).
		if radar {
			east := miles*math.Sin(own.HeadingDeg*math.Pi/180) - drift*math.Cos(trueCourse08R*math.Pi/180)
			north := miles*math.Cos(own.HeadingDeg*math.Pi/180) + drift*math.Sin(trueCourse08R*math.Pi/180)
			own.GroundTrackDeg = math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
			own.GroundTrackKnown = true
		}
		if own.AltitudeFtMSL > target {
			own.AltitudeFtMSL = math.Max(target, own.AltitudeFtMSL-1500.0/60*step)
		}
		if startSide != 0 {
			_, left := besideFinal(own)
			if math.Signbit(left) != math.Signbit(startSide) {
				result.overshootNM = math.Max(result.overshootNM, math.Abs(left))
			}
		}
		elapsed += step
		if math.Mod(elapsed, 8) != 0 || result.cleared {
			continue
		}
		world.Ownship = own
		heard, err := h.Advance(8*time.Second).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if heard.Transmission == nil {
			continue
		}
		require.NoError(t, h.Played(context.Background()))
		if testing.Verbose() {
			o, l := besideFinal(own)
			t.Logf("%5.0fs %5.1f out %5.1f left %3.0fkt %5.0fft %s", elapsed, o, l, own.GroundspeedKts, own.AltitudeFtMSL, heard.Transmission.Text)
		}
		_, err = h.Pilot(context.Background(), "wilco, test one two three")
		require.NoError(t, err)
		_, left := besideFinal(own)
		result.said = append(result.said, heard.Transmission.Text)
		state := approachState(t, h)
		if state.Assigned != nil && state.Assigned.HeadingTrueDeg > 0 {
			pendingHeading, pendingIn = state.Assigned.HeadingTrueDeg, responseSeconds
			if state.Assigned.AltitudeFt > 0 {
				target = float64(state.Assigned.AltitudeFt)
			}
		}
		if state.Approach != nil {
			result.cleared = true
			startSide = left
			if strings.Contains(heard.Transmission.Text, "heading") {
				pendingHeading, pendingIn = trueCourse08R-math.Copysign(30, -left), responseSeconds
			}
		}
		switch {
		case state.SpeedKts > 0:
			speed = float64(state.SpeedKts)
		case strings.Contains(heard.Transmission.Text, "resume normal speed"):
			speed = normalSpeed
		}
		if startSide == 0 && state.Vectoring != nil && state.Vectoring.Base {
			startSide = left
		}
	}
	return result
}

// Into Toronto on 26 November ACA252 was vectored for the ILS 05 from
// forty-six miles northeast, beyond the far end of the runway, down a right
// downwind. Corrected twice, it still ran about two miles beside final rather
// than four, and in its last five miles nothing corrects a downwind (A57). The
// base was given there and the intercept forty-two seconds later, and the
// turns carried the aircraft a mile through the localizer (A65, #1052). Flown
// here with a wind setting the downwind in toward final, the same base went
// 1.2 to 1.6 miles through; widened first, it stays inside a mile.
func TestADownwindSetInTowardFinalIsNotTurnedThroughIt(t *testing.T) {
	for _, start := range []struct {
		name  string
		speed float64
		drift float64
		radar bool
	}{
		{"still air at 250", 250, 0, false},
		{"still air at 210", 210, 0, false},
		{"fifteen knots across at 250", 250, 15, false},
		{"twenty knots across at 250", 250, 20, false},
		{"thirty knots across at 250", 250, 30, false},
		{"fifteen knots across at 250, with the track", 250, 15, true},
		{"twenty knots across at 250, with the track", 250, 20, true},
		{"thirty knots across at 250, with the track", 250, 30, true},
		{"forty knots across at 250, with the track", 250, 40, true},
	} {
		t.Run(start.name, func(t *testing.T) {
			world := relativeTo(-30, -1, trueCourse08R+180, 13000)
			world.Ownship.GroundspeedKts = start.speed
			turns := []judgementStub{{Intent: "check_in", Confidence: 0.95}}
			for range 30 {
				turns = append(turns, judgementStub{Intent: "readback", Confidence: 0.95})
			}
			h := vectoring(t, &speaking{turns: turns}, world)
			flown := flyLikeAnAirliner(t, h, world, 25, start.drift, start.radar)
			require.True(t, flown.cleared, "%q", flown.said)
			assert.Less(t, flown.overshootNM, establishedNM, "%q", flown.said)
			t.Logf("overshoot %.2f NM", flown.overshootNM)
		})
	}
}

// establishedNM is a mile either side of the localizer, where Approach counts
// an aircraft as on it.
const establishedNM = 1.0

// At the point the base is given, two miles beside final at 250 knots: the turn
// onto the intercept alone moves an airliner three and a half miles across, so
// the downwind is widened on its own side rather than turned in (A65).
func TestADownwindTwoMilesBesideFinalIsWidenedBeforeTheBase(t *testing.T) {
	h := vectorsReadBack(t, relativeTo(-10, -4, trueCourse08R+180, 8000), 1)

	tight := relativeTo(15, -2, trueCourse08R+180, 3000)
	tight.Ownship.GroundspeedKts = 250
	widened, err := h.Advance(flown).World(tight).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, widened.Transmission)
	assert.Contains(t, widened.Transmission.Text, "turn left heading", "out, away from final")
	assert.False(t, approachState(t, h).Vectoring.Base)
}

// And at four miles, at 210 knots, there is the room: the base.
func TestADownwindFourMilesBesideFinalIsGivenItsBase(t *testing.T) {
	h := vectorsReadBack(t, relativeTo(-10, -4, trueCourse08R+180, 8000), 1)

	baseGiven(t, h)
	assert.True(t, approachState(t, h).Vectoring.Base)
}
