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
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// relief is the height of the ground at a point. Its minimum is a thousand feet
// above the highest.
type relief func(at geo.Point) float64

func (r relief) Ground(_ context.Context, path []geo.Point) (float64, bool, error) {
	highest := math.Inf(-1)
	for _, at := range path {
		highest = max(highest, r(at))
	}
	return highest, len(path) > 0, nil
}

func (r relief) Minimum(ctx context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	highest, known, _ := r.Ground(ctx, query.Path)
	if !known {
		return contract.TerrainMinimum{}, nil
	}
	return contract.TerrainMinimum{AltitudeFt: int(math.Ceil(highest/100)*100) + 1000, Basis: contract.TerrainMesh, At: query.Path[0]}, nil
}

// rising is ground that comes up once the aircraft is on its way.
type rising struct {
	feet float64
	// over is where it does, on 08R's final; nil is everywhere.
	over func(outboundNM, leftNM float64) bool
	up   bool
}

func (r *rising) relief() relief {
	return func(at geo.Point) float64 {
		if r.up && (r.over == nil || r.over(onFinal08R(at))) {
			return r.feet
		}
		return 400
	}
}

// warned is an arrival at a field with an ILS to 08R, which has asked for it.
type warned struct {
	country string
	weather *contract.Observation
	terrain contract.Terrain
	levels  contract.Levels
	turns   []judgementStub
	verdict readbackVerdict
	// tower is the channel of the field's Tower, where it is not its own.
	tower contract.FrequencyHz
	// sectorFt is the field's published sector altitude, where it has one.
	sectorFt int
}

var (
	// onTheDownwind is given a heading, and besideTheFinal the turn onto it
	// with its clearance.
	onTheDownwind  = relativeTo(-10, 4, 279, 8000)
	besideTheFinal = relativeTo(17, -3, 99, 4000)
)

// asking is two minutes after its heading or its clearance.
func (w *warned) asking(t *testing.T, from contract.WorldView) *scenario.Harness {
	t.Helper()
	return w.asked(t, from).Advance(flown)
}

func (w *warned) asked(t *testing.T, from contract.WorldView) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Country = w.country
	field.Procedures = []contract.Procedure{ils08R}
	if w.sectorFt > 0 {
		field.SafeAltitudes = sectorAltitude(w.sectorFt)
	}
	model := requestingTheILS()
	model.turns = append(model.turns, w.turns...)
	model.readback = w.verdict
	h := working(t, approach.Dependencies{
		Model: model, Terrain: w.terrain, Levels: w.levels,
		Stations: contract.StationsFunc(func(ctx context.Context, icao string) ([]contract.StationView, error) {
			if w.tower == 0 {
				return stations().At(ctx, icao)
			}
			return []contract.StationView{{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: w.tower}}, nil
		}),
		Weather: contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
			if w.weather == nil {
				return contract.Observation{}, false, nil
			}
			return *w.weather, true, nil
		}),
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
	})
	h.World(from)
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()))
	acknowledged(t, h)
	return h
}

func sinkingAt(world contract.WorldView, altitudeFt, fpm float64) contract.WorldView {
	world.Ownship.AltitudeFtMSL, world.Ownship.VerticalSpeedFpm = altitudeFt, -fpm
	return world
}

func setting(hPa, inHg float64) *contract.Observation {
	observation := contract.Observation{Station: "CYOW", ObservedAt: observedAt, AltimeterUnit: contract.PressureHPa, AltimeterHPa: hPa}
	if inHg > 0 {
		observation.AltimeterUnit, observation.AltimeterInHg = contract.PressureInHg, inHg
	}
	return &observation
}

// An aircraft on this position's heading is told to climb to the minimum along
// it, in the words of the field's state. That is its level from then on, and the
// heading stays.
func TestAnAircraftOnAVectorIsToldToClimb(t *testing.T) {
	for name, want := range map[string]struct {
		country string
		weather *contract.Observation
		says    string
	}{
		"FAA":    {"USA United States", setting(0, 30.12), "TEST123, low altitude alert, check your altitude immediately, the minimum vectoring altitude in your area is six thousand, climb and maintain six thousand."},
		"Canada": {"CAN Canada", setting(0, 30.12), "TEST123, terrain warning, immediate safe altitude six thousand."},
		"ICAO":   {"CHN China", setting(1013, 0), "TEST123, terrain alert, climb to six thousand feet, QNH one zero one three."},
		"UK":     {"GBR United Kingdom", setting(1013, 0), "TEST123, terrain alert, climb to altitude six thousand feet, QNH one zero one three."},
	} {
		t.Run(name, func(t *testing.T) {
			hills := &rising{feet: 5000}
			h := (&warned{country: want.country, weather: want.weather, terrain: hills.relief()}).asking(t, onTheDownwind)
			before := *approachState(t, h).Assigned
			require.NotZero(t, before.HeadingDeg)
			hills.up = true
			text, alert := observed(t, h, sinkingAt(onTheDownwind, 5500, 1000))
			require.NotNil(t, alert)
			assert.Equal(t, want.says, text)
			assert.Equal(t, contract.CategorySafetyAlert, alert.Category)
			assert.True(t, alert.RequiresReadback)
			assert.Equal(t, []contract.Element{contract.Climb(contract.FeetOf(6000))}, alert.Elements)
			state := approachState(t, h)
			assert.Equal(t, 6000, state.Assigned.AltitudeFt)
			assert.Equal(t, before.HeadingTrueDeg, state.Assigned.HeadingTrueDeg)
			assert.False(t, state.Assigned.ReadBack)
			assert.NotNil(t, state.Vectoring)
		})
	}
}

// One established on its approach is told of the warning and to check its
// altitude, and nothing is assigned: the approach stands.
func TestAnAircraftOnItsApproachIsToldToCheckItsAltitude(t *testing.T) {
	for name, want := range map[string]struct {
		country string
		weather *contract.Observation
		says    string
	}{
		"FAA":              {"USA United States", setting(0, 30.12), "TEST123, low altitude alert, check your altitude immediately."},
		"unknown":          {"", setting(0, 30.12), "TEST123, low altitude alert, check your altitude immediately."},
		"Canada":           {"CAN Canada", setting(0, 30.12), "TEST123, low altitude alert, verify your altitude immediately, Ottawa altimeter three zero one two."},
		"Canada, no METAR": {"CAN Canada", nil, "TEST123, low altitude alert, verify your altitude immediately."},
		"ICAO":             {"CHN China", setting(1013, 0), "TEST123, low altitude warning, check your altitude immediately, QNH is one zero one three."},
		"UK":               {"GBR United Kingdom", setting(1013, 0), "TEST123, terrain alert, check your altitude, QNH one zero one three."},
	} {
		t.Run(name, func(t *testing.T) {
			hills := &rising{feet: 2500}
			h := (&warned{country: want.country, weather: want.weather, terrain: hills.relief()}).asking(t, besideTheFinal)
			require.NotNil(t, approachState(t, h).Approach)
			hills.up = true
			text, alert := observed(t, h, sinkingAt(relativeTo(12, 0, trueCourse08R, 0), 2600, 1000))
			require.NotNil(t, alert)
			assert.Equal(t, want.says, text)
			assert.False(t, alert.RequiresReadback)
			assert.Empty(t, alert.Elements)
			assert.NotNil(t, approachState(t, h).Approach)
		})
	}
}

// Still on the turn onto final, it is where this position pointed it: it climbs,
// and the approach goes with the climb.
func TestAnAircraftTurningOntoFinalClimbsAndItsApproachIsCancelled(t *testing.T) {
	hills := &rising{feet: 3500}
	h := (&warned{terrain: hills.relief()}).asking(t, besideTheFinal)
	hills.up = true
	text, alert := observed(t, h, sinkingAt(relativeTo(16, -2.5, 99, 0), 3400, 800))
	require.NotNil(t, alert)
	assert.Contains(t, text, "climb and maintain four thousand five hundred, cancel approach clearance.")
	require.Len(t, alert.Elements, 2)
	assert.Equal(t, contract.ElementCancelApproach, alert.Elements[0].Kind)
	state := approachState(t, h)
	assert.Nil(t, state.Approach)
	assert.Equal(t, 4500, state.Assigned.AltitudeFt)

	// Never played, the approach is still the one it is flying, and both are
	// said once more.
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: alert.ID, Reason: "no audio"})
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Approach)
	text, _ = observed(t, h.Advance(2*time.Second), sinkingAt(relativeTo(15.9, -2.4, 99, 0), 3400, 800))
	assert.Contains(t, text, "cancel approach clearance.")
}

// The climb is never to a level under the aircraft.
func TestTheClimbIsNeverBelowTheAircraft(t *testing.T) {
	hills := &rising{feet: 5000}
	h := (&warned{terrain: hills.relief()}).asking(t, onTheDownwind)
	hills.up = true
	text, _ := observed(t, h, sinkingAt(onTheDownwind, 7200, 6000))
	assert.Contains(t, text, "climb and maintain")
	assert.GreaterOrEqual(t, approachState(t, h).Assigned.AltitudeFt, 7200)
}

// An aircraft in an emergency has the say over its own altitude.
func TestAnEmergencyIsWarnedAndNotToldToClimb(t *testing.T) {
	hills := &rising{feet: 5000}
	h := (&warned{terrain: hills.relief(), turns: []judgementStub{{Intent: "distress", Confidence: 0.95,
		Slots: map[string]string{"problem": "engine failure"}}}}).asking(t, onTheDownwind)
	_, err := h.Pilot(context.Background(), "mayday mayday mayday, engine failure")
	require.NoError(t, err)
	hills.up = true
	text, alert := observed(t, h, sinkingAt(onTheDownwind, 5500, 1000))
	require.NotNil(t, alert)
	assert.Contains(t, text, "low altitude alert, check your altitude immediately")
	assert.NotContains(t, text, "climb")
	assert.Empty(t, alert.Elements)
}

// Said once, until the aircraft is clear of the ground, and once more where the
// cockpit never played it.
func TestTheTerrainAlertIsSaidOnceUntilClear(t *testing.T) {
	hills := &rising{feet: 2500, up: true}
	h := (&warned{terrain: hills.relief()}).asking(t, besideTheFinal)
	low := sinkingAt(relativeTo(12, 0, trueCourse08R, 0), 2600, 1000)
	relativeToClear := relativeTo(12, 0, trueCourse08R, 4200)
	report := func(world contract.WorldView) (string, *contract.Transmission) {
		return observed(t, h.Advance(2*time.Second), world)
	}
	first, _ := report(low)
	assert.Contains(t, first, "low altitude alert")
	again, _ := report(low)
	assert.NotContains(t, again, "altitude alert")

	report(relativeToClear)
	assert.Nil(t, approachState(t, h).TerrainAlert)
	second, said := report(low)
	assert.Contains(t, second, "low altitude alert", "again after being clear")

	for _, resent := range []bool{true, false} {
		_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: said.ID, Reason: "no audio"})
		require.NoError(t, err)
		text, next := report(low)
		assert.Equal(t, resent, strings.Contains(text, "low altitude alert"))
		if resent {
			said = next
		}
	}
}

// Only on this frequency, and only on a position report.
func TestNoTerrainAlertOffTheFrequency(t *testing.T) {
	hills := &rising{feet: 5000}
	low := sinkingAt(onTheDownwind, 5500, 1000)
	h := (&warned{terrain: hills.relief()}).asking(t, onTheDownwind)
	hills.up = true
	h.Tune(towerChannel)
	text, _ := observed(t, h, low)
	assert.Empty(t, text)

	h.Tune(approachChannel)
	result, err := h.World(low).RunwayChanged(context.Background(), "08R", false)
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "altitude alert")
	}
	assert.Nil(t, approachState(t, h).TerrainAlert)
}

// What the pilot says next is the answer to the alert, and gets silence.
func TestTheAnswerToTheTerrainAlertIsTakenInSilence(t *testing.T) {
	for _, intent := range []string{"readback", "off_procedure"} {
		hills := &rising{feet: 2500, up: true}
		h := (&warned{terrain: hills.relief(), turns: []judgementStub{{Intent: intent, Confidence: 0.95}}}).asking(t, besideTheFinal)
		_, alert := observed(t, h, sinkingAt(relativeTo(12, 0, trueCourse08R, 0), 2600, 1000))
		require.NotNil(t, alert)
		answer, err := h.Pilot(context.Background(), "checking altitude, test one two three")
		require.NoError(t, err)
		assert.Nil(t, answer.Transmission, intent)
		assert.True(t, approachState(t, h).TerrainAlert.Answered)
	}
}

// The climb is an instruction, and its readback is checked as one.
func TestTheTerrainClimbIsReadBack(t *testing.T) {
	ctx := context.Background()
	for _, right := range []bool{true, false} {
		hills := &rising{feet: 5000}
		scene := warned{terrain: hills.relief(), turns: []judgementStub{{Intent: "readback", Confidence: 0.95}}}
		if !right {
			scene.verdict = readBackWrongly("altitude", "6000", "8000")
		}
		h := scene.asking(t, onTheDownwind)
		hills.up = true
		_, alert := observed(t, h, sinkingAt(onTheDownwind, 5500, 1000))
		require.NotNil(t, alert)
		require.NoError(t, h.Played(ctx))
		answer, err := h.Pilot(ctx, "climbing six thousand, test one two three")
		require.NoError(t, err)
		if right {
			assert.Nil(t, answer.Transmission)
			assert.True(t, approachState(t, h).Assigned.ReadBack)
			continue
		}
		require.NotNil(t, answer.Transmission)
		assert.Equal(t, "TEST123, negative. climb and maintain six thousand.", answer.Transmission.Text)
	}
}

// Two alerts due on one report: the ground first, and the traffic on the next.
func TestTheGroundIsSaidBeforeTheTraffic(t *testing.T) {
	hills := &rising{feet: 3000, up: true}
	h := (&warned{terrain: hills.relief()}).asking(t, besideTheFinal)
	low := sinkingAt(besideOnFinal(12, 3050, 3000), 3050, 1200)
	low.Ownship.AltitudeFtMSL = 2750
	text, _ := observed(t, h, low)
	assert.Contains(t, text, "low altitude alert")
	assert.NotContains(t, text, "traffic")
	text, _ = observed(t, h.Advance(2*time.Second), low)
	assert.Contains(t, text, "traffic")
}

// Nothing sends the aircraft down for a minute after it was told it is too low:
// not its own request, and not an approach.
func TestNoDescentIsGivenRightAfterTheTerrainAlert(t *testing.T) {
	ctx := context.Background()
	wanting := judgementStub{Intent: "descent_request", Confidence: 0.95, Slots: map[string]string{"altitude": "3000"}}
	fly := func(up bool, wait time.Duration) string {
		hills := &rising{feet: 5000}
		h := (&warned{terrain: hills.relief(), turns: []judgementStub{wanting}}).asking(t, onTheDownwind)
		hills.up = up
		low := sinkingAt(onTheDownwind, 5500, 1000)
		_, alert := observed(t, h, low)
		require.Equal(t, up, alert != nil)
		if up {
			require.NoError(t, h.Played(ctx))
			acknowledged(t, h)
		}
		// The ground is behind it, and nothing else holds the level.
		hills.up = false
		level := onTheDownwind
		level.Ownship.AltitudeFtMSL = 5800
		h.Advance(wait).World(level)
		result, err := h.Pilot(ctx, "request three thousand")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		return result.Transmission.Text
	}
	assert.Contains(t, fly(false, 10*time.Second), "three thousand", "given here")
	assert.NotContains(t, fly(true, 10*time.Second), "descend")
	assert.Contains(t, fly(true, 2*time.Minute), "descend and maintain")
}

// Nor an approach it asks for, nor a turn this position would give of its own
// accord, until the minute is up.
func TestNoTurnOrApproachIsGivenRightAfterTheTerrainAlert(t *testing.T) {
	ctx := context.Background()
	after := func(t *testing.T, feet float64, low contract.WorldView) *scenario.Harness {
		hills := &rising{feet: feet}
		h := (&warned{terrain: hills.relief(), turns: []judgementStub{requestingTheILS().turns[1]}}).asking(t, onTheDownwind)
		hills.up = true
		_, alert := observed(t, h, low)
		require.NotNil(t, alert)
		require.NoError(t, h.Played(ctx))
		acknowledged(t, h)
		return h
	}
	t.Run("asked", func(t *testing.T) {
		h := after(t, 5000, sinkingAt(onTheDownwind, 5500, 1000))
		result, err := h.Advance(10*time.Second).Pilot(ctx, "request the ILS runway zero eight right")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Contains(t, result.Transmission.Text, "expect ILS runway zero eight right approach")
	})
	t.Run("unasked", func(t *testing.T) {
		// Level again, and neither clear of the ground nor too close to it.
		abeam := relativeTo(14, 4, 279, 2400)
		h := after(t, 1900, sinkingAt(relativeTo(12, 4, 279, 0), 2300, 1000))
		text, _ := observed(t, h.Advance(50*time.Second), abeam)
		assert.Empty(t, text)
		text, _ = observed(t, h.Advance(20*time.Second), abeam)
		assert.Contains(t, text, "heading")
	})
}

// An aircraft in an emergency is still given its runway, with the heading and
// no descent for that minute.
func TestAnEmergencyIsVectoredAndNotSentDownRightAfterTheTerrainAlert(t *testing.T) {
	ctx := context.Background()
	hills := &rising{feet: 5000}
	h := (&warned{terrain: hills.relief(), turns: []judgementStub{{Intent: "distress", Confidence: 0.97,
		Slots: map[string]string{"problem": "engine failure", "runway": "08R"}}}}).asking(t, onTheDownwind)
	hills.up = true
	_, alert := observed(t, h, sinkingAt(onTheDownwind, 5500, 1000))
	require.NotNil(t, alert)
	hills.up = false
	result, err := h.Advance(10*time.Second).World(relativeTo(-10, 4, 279, 5500)).
		Pilot(ctx, "mayday mayday, engine failure, request runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "heading")
	assert.Contains(t, result.Transmission.Text, "runway zero eight right")
	assert.NotContains(t, result.Transmission.Text, "three thousand")
}

// Traffic met on the climb does not stop it short of the ground's minimum: the
// traffic is called, and the climb stands.
func TestTrafficDoesNotStopTheClimbForTheGround(t *testing.T) {
	hills := &rising{feet: 9000}
	h := (&warned{terrain: hills.relief()}).asking(t, onTheDownwind)
	hills.up = true
	low := sinkingAt(onTheDownwind, 5500, 1000)
	_, alert := observed(t, h, low)
	require.NotNil(t, alert)
	require.Equal(t, 10000, approachState(t, h).Assigned.AltitudeFt)
	text, traffic := observed(t, h.Advance(2*time.Second), trafficAt(sinkingAt(low, 5500, 0), 279, 1, 5300, 99))
	require.NotNil(t, traffic)
	assert.Contains(t, text, "traffic alert")
	assert.Empty(t, traffic.Elements)
	assert.Equal(t, 10000, approachState(t, h).Assigned.AltitudeFt)
}

// A descent about to stop at its level is not one into the ground.
func TestADescentStoppingAtItsLevelIsNotAlerted(t *testing.T) {
	for feet, alerted := range map[float64]bool{2400: false, 2900: true} {
		hills := &rising{feet: feet}
		h := (&warned{terrain: hills.relief()}).asking(t, onTheDownwind)
		assigned := float64(approachState(t, h).Assigned.AltitudeFt)
		require.Equal(t, 3000.0, assigned)
		hills.up = true
		text, _ := observed(t, h, sinkingAt(onTheDownwind, assigned+200, 2500))
		assert.Equal(t, alerted, strings.Contains(text, "altitude alert"), "%.0f", feet)
	}
}

// An aircraft given a turn is flown round it, not on into a hill it will never
// reach, and a hill on the new heading is seen before it points at it.
func TestTheTerrainAlertFollowsTheTurn(t *testing.T) {
	south := relativeTo(-10, 4, 190, 5100)
	for name, tc := range map[string]struct {
		over    func(out, left float64) bool
		alerted bool
	}{
		"straight on":      {func(_, left float64) bool { return left < 2 }, false},
		"round the turn":   {func(out, left float64) bool { return out > -9.5 && left > 2 }, true},
		"somewhere beside": {func(out, _ float64) bool { return out < -10.8 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			hills := &rising{feet: 5000, over: tc.over}
			h := (&warned{terrain: hills.relief()}).asked(t, south)
			require.Greater(t, math.Abs(approachTurn(approachState(t, h).Assigned.HeadingTrueDeg, 190)), 60.0)
			hills.up = true
			text, _ := observed(t, h.Advance(5*time.Second), south)
			assert.Equal(t, tc.alerted, strings.Contains(text, "altitude alert"), text)
		})
	}
}

// alongTheZulu is a point on the last part of Queenstown's RNAV Zulu, at its
// published altitudes, coming down at them.
func alongTheZulu(from, to string, part, fromFt, toFt float64) contract.WorldView {
	a, b := queenstownFixes[from], queenstownFixes[to]
	if to == "RW23" {
		b = geo.At(-45.0165444, 168.7577278)
	}
	at := geo.At(a.LatitudeDeg+(b.LatitudeDeg-a.LatitudeDeg)*part, a.LongitudeDeg+(b.LongitudeDeg-a.LongitudeDeg)*part)
	world := flyingAt(at, a.BearingTo(b), fromFt+(toFt-fromFt)*part)
	world.Ownship.GroundspeedKts = 150
	world.Ownship.VerticalSpeedFpm = -(fromFt - toFt) / a.DistanceNM(b) * 150 / 60
	return world
}

// Queenstown's RNAV Zulu curves, two miles off the runway's centreline seven
// miles out, between mountains as close below it as the approach allows and,
// inside three miles, higher than the aircraft in the half-mile cell it is over.
// The whole of it is flown with nothing said; flown a thousand feet under the
// path, it is.
func TestACurvedApproachIsNotAlertedOnItsOwnPath(t *testing.T) {
	legs := []struct {
		from, to     string
		fromFt, toFt float64
	}{{"ATVUP", "QN760", 6700, 5100}, {"QN760", "APEXA", 5100, 4200}, {"APEXA", "LARAV", 4200, 3300}, {"LARAV", "RW23", 3300, 1221}}
	threshold := geo.At(-45.0165444, 168.7577278)
	valley := relief(func(at geo.Point) float64 {
		out := at.DistanceNM(threshold)
		if out <= 2.9 {
			// The mesh here is up to 661 feet higher than the aircraft.
			return 1171 + 300*out + 600
		}
		nearest, height := math.Inf(1), 0.0
		for _, leg := range legs {
			for part := 0.0; part <= 1; part += 0.02 {
				on := alongTheZulu(leg.from, leg.to, part, leg.fromFt, leg.toFt).Ownship
				position := on.Position()
				if off := position.DistanceNM(at); off < nearest {
					nearest, height = off, on.AltitudeFtMSL-450
				}
			}
		}
		return height
	})
	fly := func(below float64) (alerts int) {
		h, _ := (&queenstown{route: anz115Route, terrain: valley}).identified(t, between("UBDAM", "LADIP", 0.4, 11400))
		observed(t, h.Advance(time.Minute), between("UBDAM", "LADIP", 0.5, 11400))
		require.NotNil(t, approachState(t, h).Approach)
		require.NoError(t, h.Played(context.Background()))
		acknowledged(t, h)
		h.Advance(5 * time.Minute)
		for _, leg := range legs {
			for part := 0.0; part < 1; part += 0.1 {
				world := alongTheZulu(leg.from, leg.to, part, leg.fromFt, leg.toFt)
				world.Ownship.AltitudeFtMSL -= below
				if text, _ := observed(t, h.Advance(5*time.Second), world); strings.Contains(text, "altitude warning") {
					alerts++
				}
			}
		}
		return alerts
	}
	assert.Zero(t, fly(0))
	assert.Equal(t, 1, fly(1000))
}

// Over a short runway and about to touch down, with no clearance from here, an
// aircraft is not alerted, although its descent projected past the far end goes
// into the ground.
func TestTouchingDownUnclearedIsNotAlerted(t *testing.T) {
	ctx := context.Background()
	threshold08RPosition := threshold08R.Position()
	end := farEnd()
	course := threshold08RPosition.BearingTo(end.Position())
	short := threshold08RPosition.Ahead(course, 0.5, time.Hour)
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Stations: stations(),
		Terrain: relief(func(geo.Point) float64 { return cyow.ElevationFt }),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			field := cyow
			field.Procedures = nil
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
				threshold08R, {Ident: "26L", LatitudeDeg: short.LatitudeDeg, LongitudeDeg: short.LongitudeDeg}}}}}, true, nil
		}),
	})
	h.World(relativeTo(1, 0, course, cyow.ElevationFt+370))
	_, err := h.Pilot(ctx, "approach, test one two three with you")
	require.NoError(t, err)
	for _, past := range []float64{0.07, 0.14} {
		world := relativeTo(-past, 0, course, cyow.ElevationFt+36-past*150)
		world.Ownship.GroundspeedKts, world.Ownship.VerticalSpeedFpm = 140, -400
		result, err := h.Advance(2*time.Second).World(world).WorldChanged(ctx, contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotEqual(t, contract.CategorySafetyAlert, result.Transmission.Category, result.Transmission.Text)
		}
	}
}

// An aircraft landing on one of two parallels under a mile apart is judged
// against its own runway, though the other's threshold is well past it and so
// the other's final still looks like the one it is on.
func TestALandingOnOneOfTwoParallelsIsNotAlerted(t *testing.T) {
	ctx := context.Background()
	threshold, far := threshold08R, farEnd()
	thresholdPosition := threshold.Position()
	course := thresholdPosition.BearingTo(far.Position())
	ahead := thresholdPosition.Ahead(course, 0.8, time.Hour)
	beyond := ahead.Ahead(course-90, 0.8, time.Hour)
	end := beyond.Ahead(course, 1.5, time.Hour)
	for name, expected := range map[string]string{"cleared": "08R", "cleared to the other": "08L", "not cleared": ""} {
		t.Run(name, func(t *testing.T) {
			h := working(t, approach.Dependencies{
				Model:    judging("check_in", 0.95, nil),
				Terrain:  relief(func(geo.Point) float64 { return cyow.ElevationFt }),
				Stations: stations(),
				Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
					field := cyow
					left := ils08R
					left.Ident, left.Runways = "I08L", []string{"08L"}
					field.Procedures = []contract.Procedure{ils08R, left}
					if expected == "" {
						field.Procedures = nil
					}
					return field, strings.EqualFold(icao, "CYOW"), nil
				}),
				Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
					return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
						{Ends: []contract.RunwayEnd{threshold, far}},
						{Ends: []contract.RunwayEnd{
							{Ident: "08L", LatitudeDeg: beyond.LatitudeDeg, LongitudeDeg: beyond.LongitudeDeg},
							{Ident: "26R", LatitudeDeg: end.LatitudeDeg, LongitudeDeg: end.LongitudeDeg}}},
					}}, true, nil
				}),
				Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
					return contract.RunwayInUse{Runway: expected}, expected != "", nil
				}),
			})
			landing := func(outNM, aboveFt, fpm float64) contract.WorldView {
				thresholdPosition := threshold.Position()
				world, at := relativeTo(0, 0, course, cyow.ElevationFt+aboveFt), thresholdPosition.Ahead(course, -outNM, time.Hour)
				world.Ownship.LatitudeDeg, world.Ownship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
				world.Ownship.GroundTrackDeg, world.Ownship.GroundTrackKnown = course, true
				world.Ownship.GroundspeedKts, world.Ownship.VerticalSpeedFpm = 121, fpm
				return world
			}
			h.World(landing(3, 1000, -640))
			_, err := h.Pilot(ctx, "approach, test one two three with you")
			require.NoError(t, err)
			alerted := func(world contract.WorldView) bool {
				result, err := h.Advance(2*time.Second).World(world).WorldChanged(ctx, contract.WorldPositionReport, "")
				require.NoError(t, err)
				return result.Transmission != nil && result.Transmission.Category == contract.CategorySafetyAlert
			}
			for out := 0.9; out > -0.3; out -= 0.06 {
				assert.False(t, alerted(landing(out, max(50+out*318, 10), -640)), "%.2f miles out", out)
			}
			assert.True(t, alerted(landing(3, 200, -640)), "and low on that final it still is")
		})
	}
}

// Going around, low past the runway and climbing, it is doing what the alert
// would ask, whether or not the pilot has said so yet.
func TestAClimbingMissedApproachIsNotAlerted(t *testing.T) {
	for fpm, alerted := range map[float64]bool{1500: false, 0: true} {
		hills := &rising{feet: 900, up: true}
		h := (&warned{terrain: hills.relief()}).asking(t, besideTheFinal)
		text, _ := observed(t, h, sinkingAt(relativeTo(-4, 0, trueCourse08R, 0), 950, -fpm))
		assert.Equal(t, alerted, strings.Contains(text, "altitude alert"), "%.0f feet a minute", fpm)
	}
}

// failingRelief answers nothing but an error.
type failingRelief struct{ relief }

func (*failingRelief) Ground(context.Context, []geo.Point) (float64, bool, error) {
	return 15000, true, context.DeadlineExceeded
}

func (*failingRelief) Minimum(context.Context, contract.TerrainQuery) (contract.TerrainMinimum, error) {
	return contract.TerrainMinimum{}, context.DeadlineExceeded
}

// Over flat ground, and with no answer about it, an arrival hears exactly what
// it does with no terrain source.
func TestTheTerrainAlertChangesNothingAtAFlatField(t *testing.T) {
	for _, start := range arrivals() {
		without := startingAt(start)
		without.flown(t, arrivalOver(t, nil, start, ils08R), nil)
		require.NotEmpty(t, without.heard)
		for name, terrain := range map[string]contract.Terrain{
			"flat": relief(func(geo.Point) float64 { return 374 }), "failing": &failingRelief{},
		} {
			with := startingAt(start)
			with.flown(t, arrivalOver(t, terrain, start, ils08R), nil)
			assert.Equal(t, without.words(), with.words(), name)
		}
	}
}

// Sent on to a Tower on this same channel, the aircraft is Tower's to warn;
// sent to another, it is warned here until it leaves.
func TestAnAircraftSentOnOnThisChannelIsNotWarnedHere(t *testing.T) {
	for channel, alerted := range map[contract.FrequencyHz]bool{approachChannel: false, towerChannel: true} {
		hills := &rising{feet: 1600}
		h := (&warned{terrain: hills.relief(), tower: channel}).asking(t, besideTheFinal)
		observed(t, h, sinkingAt(relativeTo(7, 0, trueCourse08R, 0), 2600, 700))
		state := approachState(t, h)
		require.Equal(t, string(contract.RoleTower), state.HandedTo)
		require.Equal(t, channel, state.HandedFrequencyHz)
		hills.up = true
		text, _ := observed(t, h.Advance(10*time.Second), sinkingAt(relativeTo(6.5, 0, trueCourse08R, 0), 1650, 700))
		assert.Equal(t, alerted, strings.Contains(text, "altitude alert"))
	}
}

// Both forms in the pilot's own language, with the decision still in English.
func TestTheTerrainAlertIsSaidInThePilotsLanguage(t *testing.T) {
	for language, words := range map[contract.Language]string{"es": "terreno", "fr": "relief", "it": "terreno"} {
		for from, at := range map[*contract.WorldView]contract.WorldView{
			&onTheDownwind: onTheDownwind, &besideTheFinal: relativeTo(12, 0, trueCourse08R, 0)} {
			hills := &rising{feet: 2500}
			h := (&warned{terrain: hills.relief(), country: "GBR United Kingdom", weather: setting(1013, 0)}).asking(t, *from)
			h.Speaking(language)
			hills.up = true
			_, alert := observed(t, h, sinkingAt(at, 2600, 1000))
			require.NotNil(t, alert)
			assert.Contains(t, alert.Spoken, words)
			assert.Contains(t, alert.Text, "terrain alert")
		}
	}
}

// A cockpit that played none of the last instructions is left alone for a minute, and
// not by this alert.
func TestASilentCockpitIsAlertedToTheGroundAtOnce(t *testing.T) {
	hills := &rising{feet: 2500}
	h := (&warned{terrain: hills.relief()}).asking(t, relativeTo(8, 4, 279, 3000))
	for range 2 {
		_, turn := observed(t, h.Advance(5*time.Second), relativeTo(14, 4, 279, 3000))
		require.NotNil(t, turn)
		_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: turn.ID, Reason: "aircraft_speech_unavailable"})
		require.NoError(t, err)
	}
	_, more := observed(t, h.Advance(5*time.Second), relativeTo(14.3, 4, 279, 3000))
	require.Nil(t, more, "left alone")
	hills.up = true
	_, alert := observed(t, h.Advance(5*time.Second), sinkingAt(relativeTo(14.6, 4, 279, 0), 2600, 1000))
	require.NotNil(t, alert)
	assert.Equal(t, contract.CategorySafetyAlert, alert.Category)
}

// After the two tries it goes on being given while the ground is still ahead, as an
// ordinary call every 30 seconds. One that plays ends that.
func TestATerrainAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead(t *testing.T) {
	for name, flown := range map[string]struct {
		start, from contract.WorldView
		groundFt    float64
	}{
		"told to climb":    {onTheDownwind, sinkingAt(onTheDownwind, 5500, 1000), 5000},
		"told to check it": {besideTheFinal, sinkingAt(relativeTo(12, 0, trueCourse08R, 0), 2600, 1000), 2500},
	} {
		t.Run(name, func(t *testing.T) {
			hills, from := &rising{feet: flown.groundFt}, flown.from
			h := (&warned{terrain: hills.relief()}).asking(t, flown.start)
			hills.up = true
			var at []int
			for second := 0; second <= 120; second += 5 {
				text, next := observed(t, h.Advance(5*time.Second), from)
				if !strings.Contains(text, "altitude alert") {
					require.Nil(t, next, "nothing else is said meanwhile: %s", text)
					continue
				}
				at = append(at, second)
				if len(at) <= 2 {
					assert.Equal(t, contract.CategorySafetyAlert, next.Category)
				} else {
					assert.NotEqual(t, contract.CategorySafetyAlert, next.Category, "ahead of nobody")
					assert.False(t, next.Separates)
				}
				_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: next.ID, Reason: "aircraft_speech_unavailable"})
				require.NoError(t, err)
				assert.LessOrEqual(t, approachState(t, h).TerrainAlert.Attempts, 2)
			}
			assert.Equal(t, []int{0, 5, 35, 65, 95}, at)

			heard := 0
			for range 24 {
				if text, _ := observed(t, h.Advance(5*time.Second), from); strings.Contains(text, "altitude alert") {
					heard++
					require.NoError(t, h.Played(context.Background()))
				}
			}
			assert.Equal(t, 1, heard, "one that played is not given again")
		})
	}
}
