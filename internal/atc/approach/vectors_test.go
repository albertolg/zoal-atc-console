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
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A runway shaped like Vancouver's 08R: it runs 099 true, its ILS publishes a
// final course of 083 magnetic — so the field's variation is sixteen east — and
// the localizer is joined at three thousand feet at BUBUL and TAVPI.
var (
	threshold08R  = contract.RunwayEnd{Ident: "08R", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692}
	trueCourse08R = 99.0
)

func farEnd() contract.RunwayEnd {
	east, north := math.Sin(trueCourse08R*math.Pi/180)*2, math.Cos(trueCourse08R*math.Pi/180)*2
	return contract.RunwayEnd{Ident: "26L",
		LatitudeDeg:  threshold08R.LatitudeDeg + north/60,
		LongitudeDeg: threshold08R.LongitudeDeg + east/(60*math.Cos(threshold08R.LatitudeDeg*math.Pi/180)),
	}
}

var ils08R = contract.Procedure{
	Kind: contract.ProcedureApproach, Ident: "I08R", Approach: contract.ApproachILS,
	Runways: []string{"08R"},
	Segments: []contract.ProcedureSegment{{
		Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "BUBUL", Path: "IF", AltitudeFt: 3000, AltitudeRule: "@"},
			{Fix: "TAVPI", Path: "CF", CourseDeg: 83, AltitudeFt: 3000, AltitudeRule: "@"},
			{Fix: "RW08R", Path: "CF", CourseDeg: 83, AltitudeFt: 65, AltitudeRule: "@"},
		},
	}},
}

// relativeTo is the aircraft a number of miles out on 08R's final, a number of
// miles left of it (north, flying the course), pointing somewhere.
func relativeTo(outboundNM, leftNM, headingTrue, altitudeFt float64) contract.WorldView {
	unitEast, unitNorth := math.Sin(trueCourse08R*math.Pi/180), math.Cos(trueCourse08R*math.Pi/180)
	east := -unitEast*outboundNM - unitNorth*leftNM
	north := -unitNorth*outboundNM + unitEast*leftNM
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg:   threshold08R.LatitudeDeg + north/60,
		LongitudeDeg:  threshold08R.LongitudeDeg + east/(60*math.Cos(threshold08R.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, HeadingDeg: headingTrue, GroundspeedKts: 200,
	}}
}

func vectoring(t *testing.T, model contract.LanguageModel, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h := vectoringFor(t, model, world, ils08R)
	require.True(t, approachState(t, h).Identified)
	return h
}

// vectorsReadBack is an arrival placed at start that has asked for vectors for the
// 08R ILS and read back the heading and altitude it was given. Each of
// readbacks is one readback the model reads, the first of them that one.
func vectorsReadBack(t *testing.T, start contract.WorldView, readbacks int) *scenario.Harness {
	t.Helper()
	model := requestingTheILS()
	for range readbacks {
		model.turns = append(model.turns, judgementStub{Intent: "readback", Confidence: 0.95})
	}
	h := vectorsRequested(t, model, start)
	_, err := h.Pilot(context.Background(), "heading and three thousand, test one two three")
	require.NoError(t, err)
	return h
}

// clearedAndReadBack is an arrival on 08R's final that asked for the ILS, was
// cleared for it and read the clearance back. then is what the model reads
// next.
func clearedAndReadBack(t *testing.T, then judgementStub) (*scenario.Harness, *speaking) {
	t.Helper()
	model := requestingTheILS()
	model.turns = append(model.turns,
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}}, then)
	h := vectoring(t, model, relativeTo(17, -3, 99, 3000))
	cleared, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.Contains(t, cleared.Transmission.Text, "cleared ILS")
	_, err = h.Pilot(context.Background(), "three thousand until established, cleared ILS zero eight right, test one two three")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Approach.ReadBack)
	return h, model
}

// vectorsRequested is an arrival placed at start that has asked for vectors
// for the 08R ILS.
func vectorsRequested(t *testing.T, model contract.LanguageModel, start contract.WorldView) *scenario.Harness {
	t.Helper()
	h := vectoring(t, model, start)
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	return h
}

// at08R is an Approach position at field, in visual conditions, landing 08R
// with threshold as its near end.
func at08R(model contract.LanguageModel, field contract.Airport, threshold contract.RunwayEnd) approach.Dependencies {
	return approach.Dependencies{
		Model: model, Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	}
}

// placedAndCheckedIn is a position working deps with the aircraft placed in world and
// checked in.
func placedAndCheckedIn(t *testing.T, deps approach.Dependencies, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h := working(t, deps)
	h.World(world)
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	return h
}

// flown is the time between two positions a test puts an aircraft at: long
// enough to have read the last instruction back and turned to it, which is what
// a controller waits for before the next one (A22).
const flown = 2 * time.Minute

func requestingTheILS() *speaking {
	return &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
	}}
}

// Ten miles northeast of a final that lies to the west: not somewhere to be
// cleared from. Into Vancouver this was "cleared ILS runway zero eight right
// approach" and "contact Tower" in the same second. It is vectors, a descent to
// the intercept altitude, and what they are for.
func TestAnArrivalOnTheWrongSideIsVectoredRatherThanCleared(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	text := result.Transmission.Text
	assert.Contains(t, text, "heading")
	// In five-degree steps: into Miami this was "turn right heading two five
	// three", which no controller says.
	assert.Equal(t, 0, approachState(t, h).Assigned.HeadingDeg%5, "heading %d", approachState(t, h).Assigned.HeadingDeg)
	// The descent came with the identification (A43); the vector does not
	// say it again.
	assert.NotContains(t, text, "descend")
	assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)
	assert.Contains(t, text, "vectors ILS runway zero eight right approach")
	assert.NotContains(t, text, "cleared")
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Nil(t, approachState(t, h).Approach)
	require.NotNil(t, approachState(t, h).Vectoring)

	// Still on the wrong side: no clearance, and no Tower.
	quiet, err := h.World(relativeTo(-8, 4, 280, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if quiet.Transmission != nil {
		assert.NotContains(t, quiet.Transmission.Text, "cleared")
		assert.NotContains(t, quiet.Transmission.Text, "Tower")
	}
}

// At the end of the downwind the radar turns them onto a base, square to
// final toward the centreline (A14), and once they are pointed at final turns
// them in and clears them on the same transmission (7110.65 5-9-4), in
// magnetic: course 083, thirty degrees onto it from the left side is 113,
// said as 110 toward the course.
func TestTheEndOfTheDownwindIsTheTurnOntoFinal(t *testing.T) {
	h := vectorsRequested(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))

	base, err := h.Advance(flown).World(relativeTo(15, 4, 279, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, base.Transmission)
	assert.Equal(t, "TEST123, turn left heading one seven five.", base.Transmission.Text)
	assert.Nil(t, approachState(t, h).Approach, "a base is not the clearance")

	turned, err := h.Advance(flown).World(relativeTo(15, 2, trueCourse08R+90, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Equal(t,
		"TEST123, turn left heading one one zero, maintain three thousand until established on the localizer, cleared ILS runway zero eight right approach.",
		turned.Transmission.Text)
	require.NotNil(t, approachState(t, h).Approach)
	assert.Nil(t, approachState(t, h).Vectoring)
}

// onTheBase is an arrival vectored for the ILS and given its base, fifteen
// miles out and four beside final.
func onTheBase(t *testing.T) *scenario.Harness {
	t.Helper()
	h := vectorsRequested(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	base, err := h.Advance(flown).World(relativeTo(15, 4, 279, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, base.Transmission)
	require.True(t, approachState(t, h).Vectoring.Base)
	return h
}

// The base given at the end of an extension carries the aircraft past the
// window while it turns. Into Chicago it rolled out twenty-five and a half miles
// out and flew straight through the final course (A30); it is turned in from
// its base.
func TestABaseThatCarriedTheAircraftPastTheWindowIsStillTurnedIn(t *testing.T) {
	h := onTheBase(t)

	turned, err := h.Advance(flown).World(relativeTo(25.5, 2, trueCourse08R+90, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Contains(t, turned.Transmission.Text, "cleared ILS runway zero eight right approach")
}

// Already positioned to join, the turn and the clearance come at once.
func TestAnArrivalPositionedToJoinIsTurnedOnAndCleared(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(17, -3, 99, 4000))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// Right of final: thirty degrees onto 083 from that side is 053.
	assert.Equal(t,
		"TEST123, turn left heading zero five five, maintain three thousand until established on the localizer, cleared ILS runway zero eight right approach.",
		result.Transmission.Text)
}

// Tower gets the aircraft once it is on the localizer, not when it is cleared.
func TestTowerTakesAnInstrumentArrivalOnceEstablished(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns, judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}})
	h := vectoring(t, model, relativeTo(17, -3, 99, 4000))
	cleared, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared")
	_, err = h.Pilot(context.Background(), "three thousand until established, cleared ILS runway zero eight right approach")
	require.NoError(t, err)

	off, err := h.World(relativeTo(9, -3, 69, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if off.Transmission != nil {
		assert.NotContains(t, off.Transmission.Text, "Tower", "three miles off the centreline is not on final")
	}

	on, err := h.World(relativeTo(8, 0.2, 99, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, on.Transmission)
	assert.Contains(t, on.Transmission.Text, "contact Tower")
}

// "Request lower" before a clearance is brought down to where the approach is
// joined. Into Vancouver every one was "unable lower".
func TestARequestForLowerIsTheInterceptAltitude(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "descent_request", Confidence: 0.92},
	}}
	h := vectoring(t, model, relativeTo(25, 5, 280, 9000))

	result, err := h.Pilot(context.Background(), "request lower")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, descend and maintain three thousand.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
}

// Cleared, read back, handed to Tower, and then reporting on the localizer:
// the tower again, not the clearance. Into Chicago "on localizer for runway
// 27R" was answered with the intercept heading given four minutes earlier
// (A31).
func TestAnEstablishedReportIsNotAnsweredWithTheClearanceAgain(t *testing.T) {
	h, _ := clearedAndReadBack(t, judgementStub{Intent: "check_in", Confidence: 0.94, Slots: map[string]string{"runway": "08R"}})

	handed, err := h.Advance(flown).World(relativeTo(8, 0.2, 99, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Tower")

	report, err := h.Pilot(context.Background(), "approach, test one two three, on the localizer runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, report.Transmission)
	assert.Contains(t, report.Transmission.Text, "contact Tower")
	assert.NotContains(t, report.Transmission.Text, "heading")
	assert.NotContains(t, report.Transmission.Text, "cleared")
}

// Into Incheon AC21 was turned in from a base 12.3 miles out and 3.8 beside
// the ILS 16L: thirty degrees from there meets final 6.6 miles further in,
// inside the approach gate and with the glideslope already below the altitude
// it was held at, and it arrived 600 feet high (A33). On the base, the turn
// waits until it joins two miles outside the approach gate.
func TestTheTurnOnWaitsUntilFinalIsJoinedOutsideTheGate(t *testing.T) {
	h := onTheBase(t)

	// Four miles beside final: joined now, it would meet it at about 8 miles,
	// inside the gate this approach's 3,000-foot intercept puts near 9.
	early, err := h.Advance(flown).World(relativeTo(15, 3.8, trueCourse08R+90, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if early.Transmission != nil {
		assert.NotContains(t, early.Transmission.Text, "cleared", "joined inside the gate")
	}
	assert.Nil(t, approachState(t, h).Approach)

	turned, err := h.Advance(flown).World(relativeTo(15, 2, trueCourse08R+90, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Contains(t, turned.Transmission.Text, "maintain three thousand until established on the localizer, cleared ILS")
}

// Already converging at the intercept angle, waiting changes nothing: the
// aircraft meets final at the same point whenever it is turned, so it is
// cleared rather than left to fly through the localizer uncleared.
func TestAnAircraftAlreadyInterceptingIsClearedWherever(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(13, -3, trueCourse08R-30, 3000))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared ILS runway zero eight right approach")
}

// Into Chengdu "established on the localizer 20R" came after a correct
// readback of the clearance, was judged a readback, and was told "negative"
// with the whole clearance said again (A36). Read back already, it is a report.
func TestALocalizerReportJudgedAReadbackIsNotCheckedAgain(t *testing.T) {
	h, model := clearedAndReadBack(t, judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}})

	// Checked against the clearance again, a report would be "incorrect".
	model.readback = readbackVerdict{Verdict: "incorrect", Confidence: 0.95, Element: "heading", Missing: true}
	report, err := h.World(relativeTo(9, 0.2, 99, 3000)).Pilot(context.Background(),
		"established on the localizer zero eight right, test one two three")
	require.NoError(t, err)
	require.NotNil(t, report.Transmission)
	assert.NotContains(t, report.Transmission.Text, "negative")
	assert.NotContains(t, report.Transmission.Text, "cleared ILS")
	assert.True(t, approachState(t, h).Approach.ReadBack, "the clearance stands read back")
}

// Into Sydney ANZ1551 was crossing toward final at 115 degrees and 266 knots
// and was turned onto the intercept 1.7 miles beside the localizer, which it
// flew through (A48). The turn is given where the aircraft
// will roll out near the course on its own side, over four miles beside it at
// that speed.
func TestAFastArrivalCrossingTowardFinalIsTurnedInWithALead(t *testing.T) {
	crossing := func(outbound, left float64) contract.WorldView {
		world := relativeTo(outbound, left, math.Mod(trueCourse08R+115, 360), 3000)
		world.Ownship.GroundspeedKts = 265
		return world
	}
	h := vectoring(t, requestingTheILS(), crossing(9, 14))
	first, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	t.Log(first.Transmission.Text)

	early, err := h.Advance(flown).World(crossing(14.2, 5.1)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if early.Transmission != nil {
		assert.NotContains(t, early.Transmission.Text, "cleared ILS", "too early: it would join inside the gate")
	}

	due, err := h.Advance(flown).World(crossing(14.5, 4.4)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, due.Transmission)
	assert.Contains(t, due.Transmission.Text, "cleared ILS runway zero eight right approach")
}

// A downwind that ends beyond the last base, out at the end of an extension,
// is turned back toward the window final is joined in, not square to final:
// square from forty miles, it crosses the centreline where nothing turns it
// in. Into Toronto on 1 December ROU2003 was given "turn left heading three
// two five" at the end of its extension and flew it into Manitoba (#1292).
func TestABaseBeyondTheWindowTurnsBackIntoIt(t *testing.T) {
	h := vectorsRequested(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))

	base, err := h.Advance(flown).World(relativeTo(40, 5, 279, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, base.Transmission)
	state := approachState(t, h)
	require.True(t, state.Vectoring.Base)
	back := state.Assigned.HeadingTrueDeg
	assert.Less(t, math.Abs(angleTo(back, trueCourse08R)), 30.0,
		"pointed back along final toward the field, not across it: %v", back)

	turned, err := h.Advance(flown).World(relativeTo(24, 2, back, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Contains(t, turned.Transmission.Text, "cleared ILS runway zero eight right approach")
}

// On a base beyond the window and flying off the way back into it, the
// aircraft is turned back, rather than left to fly on.
func TestAnAircraftOnABaseBeyondTheWindowIsNotLeftToFlyOn(t *testing.T) {
	h := vectorsRequested(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	_, err := h.Advance(flown).World(relativeTo(40, 5, 279, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Vectoring.Base)
	require.NoError(t, h.Played(context.Background()))
	key, owed := h.ReadbackKey(context.Background())
	require.True(t, owed)
	_, err = h.Press(context.Background(), key)
	require.NoError(t, err)
	require.True(t, approachState(t, h).Assigned.ReadBack)

	across, err := h.Advance(flown).World(relativeTo(40, -3, trueCourse08R+90, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, across.Transmission, "turned back toward final")
	assert.Contains(t, across.Transmission.Text, "heading")
}

func angleTo(a, b float64) float64 { return math.Mod(a-b+540, 360) - 180 }
