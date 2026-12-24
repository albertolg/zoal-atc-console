package approach_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Into Kennedy BSC16 was told to expect the visual, asked twice to report the
// field, and never did. The only way to a visual was the pilot finding the
// runway, in a sequence where the arrival ahead is in front of the pilot long
// before the runway is (A63). A controller calls that arrival as the traffic
// to follow, and the pilot reporting it in sight is cleared to follow it
// (FAA JO 7110.65 7-4-3 b), told to watch the wake behind a heavy (2-1-20).

// atAUSFieldWithWake is atAUSField with the published wake categories.
func atAUSFieldWithWake(t *testing.T, model contract.LanguageModel, world contract.WorldView) *scenario.Harness {
	t.Helper()
	return atAUSFieldIn(t, model, world, vfr())
}

// atAUSFieldIn is atAUSFieldWithWake with the weather given.
func atAUSFieldIn(t *testing.T, model contract.LanguageModel, world contract.WorldView, weather contract.Weather) *scenario.Harness {
	t.Helper()
	field := usField(ils08R)
	h := working(t, approach.Dependencies{
		Model: model, Stations: stations(), Weather: weather,
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
		Wake: contract.WakeCategoriesFunc(func(_ context.Context, designator string) (contract.WakeCategory, bool) {
			switch designator {
			case "B77W":
				return contract.WakeHeavy, true
			case "A320", "B738":
				return contract.WakeMedium, true
			}
			return "", false
		}),
	})
	h.World(world)
	return h
}

// arrivalOnFinal is an arrival of the type given on the 08R final, miles out.
func arrivalOnFinal(kind string, miles, altitudeFt float64) contract.Track {
	at := relativeTo(miles, 0, trueCourse08R, altitudeFt).Ownship
	return contract.Track{
		ID: "leader", Callsign: "UAL1", Class: contract.TrackParticipant, AircraftType: kind,
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: altitudeFt,
		GroundTrackDeg: trueCourse08R, GroundspeedKts: 150, Motion: contract.MotionMoving,
	}
}

// untilVectored lets the radar report every 35 seconds, for up to three and a
// half minutes, until the position is vectoring the aircraft.
func untilVectored(t *testing.T, h *scenario.Harness) {
	t.Helper()
	for tick := 0; tick < 6 && approachState(t, h).Vectoring == nil; tick++ {
		_, err := h.Advance(35*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		require.NoError(t, h.Played(context.Background()))
	}
	require.NotNil(t, approachState(t, h).Vectoring, "never vectored")
}

// flyTenSeconds is own ten seconds on: turned by turn degrees, flown along its
// new heading at its groundspeed, and down toward targetFt at 2,000 feet a
// minute.
func flyTenSeconds(own contract.AircraftState, turn, targetFt float64) contract.AircraftState {
	own.HeadingDeg = math.Mod(own.HeadingDeg+turn+360, 360)
	miles := own.GroundspeedKts / 360
	own.LatitudeDeg += miles * math.Cos(own.HeadingDeg*math.Pi/180) / 60
	own.LongitudeDeg += miles * math.Sin(own.HeadingDeg*math.Pi/180) / (60 * math.Cos(own.LatitudeDeg*math.Pi/180))
	if own.AltitudeFtMSL > targetFt {
		own.AltitudeFtMSL = math.Max(targetFt, own.AltitudeFtMSL-2000.0/6)
	}
	return own
}

// tenSecondsOn turns the aircraft toward a heading and an altitude for ten
// seconds, and returns the world then and what this position did about it.
func tenSecondsOn(t *testing.T, h *scenario.Harness, world contract.WorldView, heading, target float64) (contract.WorldView, atcruntime.Result) {
	t.Helper()
	turn := math.Max(-30, math.Min(30, math.Mod(heading-world.Ownship.HeadingDeg+540, 360)-180))
	world.Ownship = flyTenSeconds(world.Ownship, turn, target)
	heard, err := h.Advance(10*time.Second).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return world, heard
}

// flyUntil flies the vectors given, as flyVectors does, until something said
// satisfies done, and returns what was said and the world then.
func flyUntil(t *testing.T, h *scenario.Harness, world contract.WorldView, minutes int, done func(string) bool) ([]string, contract.WorldView) {
	t.Helper()
	heading, target := world.Ownship.HeadingDeg, world.Ownship.AltitudeFtMSL
	var said []string
	for step := 0; step < minutes*6; step++ {
		var heard atcruntime.Result
		world, heard = tenSecondsOn(t, h, world, heading, target)
		if heard.Transmission == nil {
			continue
		}
		require.NoError(t, h.Played(context.Background()))
		said = append(said, heard.Transmission.Text)
		if done(heard.Transmission.Text) {
			return said, world
		}
		if assigned := approachState(t, h).Assigned; assigned != nil {
			if assigned.HeadingTrueDeg > 0 {
				heading = assigned.HeadingTrueDeg
			}
			if assigned.AltitudeFt > 0 {
				target = float64(assigned.AltitudeFt)
			}
		}
	}
	return said, world
}

func TestTheArrivalAheadIsCalledToFollowAndTheVisualIsClearedBehindIt(t *testing.T) {
	start := relativeTo(14, 9, trueCourse08R+180, 4000)
	start.Ownship.GroundspeedKts = 210
	start.Tracks = []contract.Track{arrivalOnFinal("B77W", 6, 2200)}
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "traffic_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")

	said, _ := flyUntil(t, h, start, 6, func(text string) bool {
		return strings.Contains(text, "traffic to follow")
	})
	require.NotEmpty(t, said)
	called := said[len(said)-1]
	require.Contains(t, called, "traffic to follow", "the arrival ahead was never called: %q", said)
	assert.Contains(t, called, "B77W, report it in sight.")
	state := approachState(t, h)
	require.NotNil(t, state.Vectoring)
	assert.Equal(t, "leader", state.Vectoring.LeaderID)

	cleared := pilotSays(t, h, "traffic in sight")
	assert.Equal(t, "TEST123, follow the B77W, cleared visual approach runway zero eight right, "+
		"caution wake turbulence.", cleared)
	state = approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Equal(t, "visual", state.Approach.Kind)
	assert.Equal(t, "B77W", state.Approach.Following)
	assert.False(t, state.FieldInSight, "the traffic, not the field")
}

// Traffic in sight with nothing called to follow is only acknowledged.
func TestTrafficInSightWithNothingToFollowIsAcknowledged(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "traffic_in_sight", Confidence: 0.95},
	}}, relativeTo(-30, 4, 250, 9000))
	pilotSays(t, h, "approach, test one two three with you")

	assert.Equal(t, "TEST123, roger.", pilotSays(t, h, "traffic in sight"))
	assert.Nil(t, approachState(t, h).Approach)
}

// deteriorating is the field VFR until the weather is let down, then a seven
// hundred foot ceiling and two miles.
func deteriorating() (contract.Weather, func()) {
	down := false
	weather := contract.WeatherFunc(func(ctx context.Context, station string) (contract.Observation, bool, error) {
		if down {
			return marginal().Observed(ctx, station)
		}
		return vfr().Observed(ctx, station)
	})
	return weather, func() { down = true }
}

// clearedForTheILS flies an arrival that never reports the field to its ILS
// clearance.
func clearedForTheILS(t *testing.T, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	return clearedForTheILSIn(t, vfr(), turns...)
}

func clearedForTheILSIn(t *testing.T, weather contract.Weather, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	start := relativeTo(14, 9, trueCourse08R+180, 4000)
	start.Ownship.GroundspeedKts = 210
	h := atAUSFieldIn(t, &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)}, start, weather)
	pilotSays(t, h, "approach, test one two three with you")
	said := flyVectors(t, h, start, 14)
	require.NotEmpty(t, said)
	require.Contains(t, said[len(said)-1], "cleared ILS runway zero eight right approach", "%q", said)
	return h
}

// Into Kennedy a field in sight after the ILS clearance would have been
// answered with the whole ILS clearance again, to be read back again. On the
// localizer the clearance stands and the report is acknowledged.
func TestTheFieldInSightOnTheLocalizerIsAcknowledged(t *testing.T) {
	h := clearedForTheILS(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	h.World(relativeTo(8, 0, trueCourse08R, 3000))

	assert.Equal(t, "TEST123, roger.", pilotSays(t, h, "field in sight"))
	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Equal(t, "ils", strings.ToLower(state.Approach.Kind))
}

// Cleared for the ILS and not yet on it, the visual replaces it: the
// approach a controller in visual conditions would rather run.
func TestTheFieldInSightBeforeTheLocalizerIsClearedForTheVisual(t *testing.T) {
	h := clearedForTheILS(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	h.World(relativeTo(11, 3, trueCourse08R+30, 3000))

	assert.Equal(t, "TEST123, cleared visual approach runway zero eight right.", pilotSays(t, h, "field in sight"))
	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Equal(t, "visual", state.Approach.Kind)
}

// On vectors thirty miles out the field is noted and the visual waits until
// the aircraft is inside twenty, where it would otherwise navigate itself
// through the rest of the sequence. Inside twenty and still on the downwind,
// the vectors carry on: the visual goes with the turn onto final (A82).
func TestAFieldReportedFarOutIsClearedOnceTheAircraftIsCloser(t *testing.T) {
	far := relativeTo(30, 10, trueCourse08R, 9000)
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, far)
	pilotSays(t, h, "approach, test one two three with you")
	untilVectored(t, h)

	assert.Equal(t, "TEST123, roger, expect visual approach runway zero eight right.", pilotSays(t, h, "field in sight"))
	state := approachState(t, h)
	assert.Nil(t, state.Approach)
	assert.True(t, state.FieldInSight)

	near := relativeTo(15, 6, approachState(t, h).Assigned.HeadingTrueDeg, 5000)
	cleared, err := h.Advance(2*time.Minute).World(near).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission, cleared.NoActionReason)
	assert.NotContains(t, cleared.Transmission.Text, "cleared visual")
	assert.Contains(t, cleared.Transmission.Text, "heading")
	state = approachState(t, h)
	assert.Nil(t, state.Approach)
	assert.NotNil(t, state.Vectoring)
	assert.True(t, state.FieldInSight)
}

// Into Kennedy the field was pointed out at 19:39, and the ILS was first
// mentioned at 19:53 in the same breath as the clearance for it. A pilot who
// has not reported the field three minutes after being shown it is told the
// approach to expect on its own, base or no base.
func TestThreeMinutesWithoutTheFieldIsTheInstrumentApproachToExpect(t *testing.T) {
	start := relativeTo(4, 8, trueCourse08R+180, 3000)
	start.Ownship.GroundspeedKts = 110
	h := atAUSField(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, start)
	pilotSays(t, h, "approach, test one two three with you")

	said := flyVectors(t, h, start, 14)
	pointed, expected := -1, -1
	for index, text := range said {
		if strings.Contains(text, "report it in sight") && pointed < 0 {
			pointed = index
		}
		if strings.Contains(text, "expect ILS runway zero eight right approach") && expected < 0 {
			expected = index
		}
	}
	require.GreaterOrEqual(t, pointed, 0, "%q", said)
	require.GreaterOrEqual(t, expected, 0, "%q", said)
	assert.Less(t, pointed, expected, "%q", said)
	assert.NotContains(t, said[expected], "cleared", "said before the clearance, not with it: %q", said)
}

// Never into bad weather (A63). Cleared for the ILS, a field in sight with
// the field below VFR keeps the ILS.
func TestTheILSIsNotTradedForAVisualBelowVFR(t *testing.T) {
	weather, letDown := deteriorating()
	h := clearedForTheILSIn(t, weather, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	letDown()
	h.World(relativeTo(11, 3, trueCourse08R+30, 3000))

	assert.Equal(t, "TEST123, roger.", pilotSays(t, h, "field in sight"))
	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Equal(t, "ils", strings.ToLower(state.Approach.Kind))
}

// With no report for the field, the ILS is not traded either: "weather not
// available" is for a pilot asking, not for this position changing a working
// approach.
func TestTheILSIsNotTradedForAVisualOnNoReport(t *testing.T) {
	reported := true
	weather := contract.WeatherFunc(func(ctx context.Context, station string) (contract.Observation, bool, error) {
		if !reported {
			return contract.Observation{}, false, nil
		}
		return vfr().Observed(ctx, station)
	})
	h := clearedForTheILSIn(t, weather, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	reported = false
	h.World(relativeTo(11, 3, trueCourse08R+30, 3000))

	assert.Equal(t, "TEST123, roger.", pilotSays(t, h, "field in sight"))
	assert.Equal(t, "ils", strings.ToLower(approachState(t, h).Approach.Kind))
}

// A field reported far out in VFR, with the weather down by the time the
// aircraft is close: no visual, and no refusal said on every tick.
func TestAFieldReportedFarOutIsNotClearedIntoWeatherThatWentDown(t *testing.T) {
	weather, letDown := deteriorating()
	far := relativeTo(30, 10, trueCourse08R, 9000)
	h := atAUSFieldIn(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, far, weather)
	pilotSays(t, h, "approach, test one two three with you")
	untilVectored(t, h)
	require.Contains(t, pilotSays(t, h, "field in sight"), "expect visual approach")
	letDown()

	near := relativeTo(15, 6, approachState(t, h).Assigned.HeadingTrueDeg, 5000)
	h.Advance(2 * time.Minute)
	for range 4 {
		result, err := h.Advance(10*time.Second).World(near).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "visual approach", result.Transmission.Text)
		}
	}
	assert.Nil(t, approachState(t, h).Approach)
}

// The traffic to follow is not offered into weather that would refuse the
// visual it leads to.
func TestNoTrafficToFollowIsCalledBelowVFR(t *testing.T) {
	weather, letDown := deteriorating()
	start := relativeTo(14, 9, trueCourse08R+180, 4000)
	start.Ownship.GroundspeedKts = 210
	start.Tracks = []contract.Track{arrivalOnFinal("B77W", 6, 2200)}
	h := atAUSFieldIn(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, start, weather)
	pilotSays(t, h, "approach, test one two three with you")
	said, _ := flyUntil(t, h, start, 6, func(text string) bool { return strings.Contains(text, "report it in sight") })
	require.NotEmpty(t, said)
	require.Contains(t, said[len(said)-1], "report it in sight", "the field was never pointed out: %q", said)
	letDown()

	said, _ = flyUntil(t, h, start, 6, func(string) bool { return false })
	for _, text := range said {
		assert.NotContains(t, text, "traffic to follow", "%q", said)
	}
}

// Pointed out the field and then the field went below VFR: the instrument
// approach to expect is said on the next sweep, not after the point-out has
// waited out its three minutes (A64).
func TestAFieldThatGoesDownAfterThePointOutIsTheILSToExpectAtOnce(t *testing.T) {
	weather, letDown := deteriorating()
	start := relativeTo(14, 9, trueCourse08R+180, 4000)
	start.Ownship.GroundspeedKts = 210
	h := atAUSFieldIn(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, start, weather)
	pilotSays(t, h, "approach, test one two three with you")
	said, world := flyUntil(t, h, start, 6, func(text string) bool { return strings.Contains(text, "report it in sight") })
	require.NotEmpty(t, said)
	require.Contains(t, said[len(said)-1], "report it in sight", "%q", said)
	letDown()

	next, err := h.Advance(10*time.Second).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, next.Transmission, next.NoActionReason)
	assert.Equal(t, "TEST123, expect ILS runway zero eight right approach.", next.Transmission.Text)
	assert.True(t, approachState(t, h).Vectoring.InstrumentExpected)
}

// Vectored for the visual far out and the field below VFR before it was in
// range to point out: it is never pointed out, and the ILS to expect is said.
func TestAFieldThatGoesDownBeforeThePointOutIsNeverPointedOut(t *testing.T) {
	weather, letDown := deteriorating()
	far := relativeTo(30, 10, trueCourse08R, 9000)
	h := atAUSFieldIn(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, far, weather)
	pilotSays(t, h, "approach, test one two three with you")
	untilVectored(t, h)
	vectoring := approachState(t, h).Vectoring
	require.True(t, vectoring.Visual, "vectored for the visual in VFR")
	require.False(t, vectoring.PointedOut)
	letDown()

	said, _ := flyUntil(t, h, far, 3, func(text string) bool { return strings.Contains(text, "expect ILS") })
	require.NotEmpty(t, said)
	for _, text := range said {
		assert.NotContains(t, text, "in sight", "%q", said)
	}
	assert.Contains(t, said[len(said)-1], "expect ILS runway zero eight right approach", "%q", said)
}
