package approach_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The aircraft arrives at the point its base is turned from, in whatever wind,
// and the turn it is given there is the base. Before A87 six of these
// fifty-two failed: five were turned away from the field there to find the
// room for a base, then back for it half a minute later, and one passed the
// point two miles to the side.
func TestADownwindInTheWindIsFlownToTheBaseTurn(t *testing.T) {
	for _, s := range []struct {
		name                          string
		out, left, off, altitude, ias float64
	}{
		{"beyond the far end", -30, -1, 180, 13000, 230},
		{"abeam right", -5, -20, 90, 9000, 230},
		{"abeam left", -5, 20, -90, 9000, 230},
		{"oblique right", -15, -15, 135, 9000, 230},
	} {
		for _, kts := range []float64{0, 25, 45, 60} {
			// Relative to the final course: zero is a headwind on final.
			for _, from := range []float64{0, 90, 180, 270} {
				if kts == 0 && from != 0 {
					continue
				}
				t.Run(fmt.Sprintf("%s, %.0f knots from %.0f", s.name, kts, from), func(t *testing.T) {
					world := relativeTo(s.out, s.left, math.Mod(trueCourse08R+s.off+360, 360), s.altitude)
					flown := flyInWind(t, world, s.ias, kts, trueCourse08R+from)
					require.True(t, flown.cleared)
					assert.Less(t, flown.passedNM, 1.2, "how far its track passes from the base turn")
					assert.False(t, flown.turnedAway, "turned away from final where its base was due")
					assert.LessOrEqual(t, flown.headings, 6)
				})
			}
		}
	}
}

// windFlight is one arrival flown in a wind: how close its track passed to
// the point its base is planned from, whether it was turned away from final
// there, and how many headings it was given.
type windFlight struct {
	passedNM   float64
	turnedAway bool
	cleared    bool
	headings   int
}

// flyInWind flies an airliner on its vectors through a wind that backs and
// falls off toward the ground, as a wind does, with the radar's track drawn
// between two sweeps and the wind its cockpit reports always zero, as the
// shipped client's is.
func flyInWind(t *testing.T, world contract.WorldView, ias, windKts, windFrom float64) windFlight {
	t.Helper()
	var result windFlight
	turns := []judgementStub{{Intent: "check_in", Confidence: 0.95}}
	for range 40 {
		turns = append(turns, judgementStub{Intent: "readback", Confidence: 0.95})
	}
	own := &world.Ownship
	rad := math.Pi / 180
	speed, normal := ias, ias
	heading, target := own.HeadingDeg, own.AltitudeFtMSL
	pending, pendingIn := 0.0, -1.0
	trackAt, trackLat, trackLon := 0.0, own.LatitudeDeg, own.LongitudeDeg
	elapsed := 0.0
	move := func(dt float64) {
		up := math.Min(own.AltitudeFtMSL, 9000) / 9000
		kts, dir := windKts*(0.33+0.67*up), math.Mod(windFrom-30*(1-up)+720, 360)
		wE, wN := -kts*math.Sin(dir*rad), -kts*math.Cos(dir*rad)
		elapsed += dt
		tas := ias * (1 + own.AltitudeFtMSL*0.0000166)
		rate := 9.80665 * math.Tan(25*rad) / (tas * 1852 / 3600) / rad * dt
		turn := math.Mod(heading-own.HeadingDeg+540, 360) - 180
		own.HeadingDeg = math.Mod(own.HeadingDeg+math.Max(-rate, math.Min(rate, turn))+360, 360)
		e, n := tas*math.Sin(own.HeadingDeg*rad)+wE, tas*math.Cos(own.HeadingDeg*rad)+wN
		own.GroundspeedKts = math.Hypot(e, n)
		own.IndicatedAirspeedKts = ias
		zero := 0.0
		own.Cockpit = &contract.Cockpit{WindDirectionDeg: &zero, WindSpeedKts: &zero}
		own.LatitudeDeg += n * dt / 3600 / 60
		own.LongitudeDeg += e * dt / 3600 / (60 * math.Cos(own.LatitudeDeg*rad))
		// The radar's track: between two sweeps, so it lags a turn.
		if elapsed-trackAt >= 4 || !own.GroundTrackKnown {
			de := (own.LongitudeDeg - trackLon) * math.Cos(own.LatitudeDeg*rad)
			own.GroundTrackDeg, own.GroundTrackKnown = math.Mod(math.Atan2(de, own.LatitudeDeg-trackLat)/rad+360, 360), true
			trackAt, trackLat, trackLon = elapsed, own.LatitudeDeg, own.LongitudeDeg
		}
		own.AltitudeFtMSL = math.Max(target, own.AltitudeFtMSL-25*dt)
		ias += math.Max(-dt, math.Min(dt, speed-ias))
	}
	move(0.01)
	h := vectoring(t, &speaking{turns: turns}, world)
	for el := 2.0; el < 1800; el += 2 {
		if pendingIn >= 0 {
			if pendingIn -= 2; pendingIn < 0 {
				heading = pending
			}
		}
		move(2)
		if math.Mod(el, 8) != 0 {
			continue
		}
		o, l := besideFinal(*own)
		if state := approachState(t, h); state.Vectoring != nil && !state.Vectoring.Base {
			if p, _, err := h.Plan(context.Background()); err == nil {
				for _, m := range p.Marks {
					if m.Kind == "turn_base" {
						// How close the track it is on passes to the point.
						ownPosition := own.Position()
						off := (ownPosition.BearingTo(m.Point) - own.GroundTrackDeg) * rad
						result.passedNM = math.Abs(ownPosition.DistanceNM(m.Point) * math.Sin(off))
					}
				}
			}
		}
		heard, err := h.Advance(8*time.Second).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if heard.Transmission == nil {
			continue
		}
		require.NoError(t, h.Played(context.Background()))
		words := heard.Transmission.Text
		t.Logf("%5.0fs %5.1f out %5.1f left hdg %3.0f gs %3.0f %5.0fft %s", el, o, l, own.HeadingDeg, own.GroundspeedKts, own.AltitudeFtMSL, words)
		if strings.Contains(words, "heading") {
			result.headings++
			away := "turn left"
			if l > 0 {
				away = "turn right"
			}
			result.turnedAway = result.turnedAway || o > 12 && strings.Contains(words, away) && !strings.Contains(words, "cleared")
		}
		_, err = h.Pilot(context.Background(), "wilco, test one two three")
		require.NoError(t, err)
		st := approachState(t, h)
		if st.Assigned != nil && st.Assigned.HeadingTrueDeg > 0 {
			pending, pendingIn = st.Assigned.HeadingTrueDeg, 8
			if st.Assigned.AltitudeFt > 0 {
				target = float64(st.Assigned.AltitudeFt)
			}
		}
		if st.SpeedKts > 0 {
			speed = float64(st.SpeedKts)
		} else {
			speed = normal
		}
		if st.Approach != nil {
			result.cleared = true
			return result
		}
	}
	return result
}

// The wind is measured from an aircraft flying straight, and kept. In a turn
// the radar's track trails the nose, which looks like a wind and is none.
func TestTheWindIsMeasuredStraightAndKeptThroughATurn(t *testing.T) {
	at := func(heading, track, ground float64) contract.WorldView {
		world := relativeTo(-5, 20, heading, 3000)
		world.Ownship.GroundspeedKts, world.Ownship.IndicatedAirspeedKts = ground, 210
		world.Ownship.GroundTrackDeg, world.Ownship.GroundTrackKnown = track, true
		return world
	}
	h := vectoring(t, saying(judgementStub{Intent: "check_in", Confidence: 0.95}), at(90, 80, 220))
	seen := func(after time.Duration, world contract.WorldView) *approach.Wind {
		_, err := h.Advance(after).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return approachState(t, h).Wind
	}
	assert.Nil(t, seen(4*time.Second, at(90, 80, 220)), "not yet known to be straight")
	wind := seen(12*time.Second, at(90, 80, 220))
	require.NotNil(t, wind)
	assert.InDelta(t, 38, wind.NorthKts, 2, "set ten degrees left at 220 knots, eastbound")

	turning := seen(4*time.Second, at(120, 95, 215))
	assert.Equal(t, wind, turning, "the track trailing a turn is not a wind")
}
