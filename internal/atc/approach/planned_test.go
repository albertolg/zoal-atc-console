package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A43: the descent goes with the identification, not at twenty-five miles.
func TestTheIdentificationCarriesTheDescent(t *testing.T) {
	_, said := expecting(t, judging("check_in", 0.95, nil), relativeTo(40, 6, 99, 11000))

	assert.Equal(t, "TEST123, radar contact, four zero miles west of Ottawa. "+
		"Descend and maintain three thousand. Expect ILS runway zero eight right approach.", said)
}

// The descent with the identification stops where it would meet traffic, and
// the rest is owed (5-5-4).
func TestTheIdentificationDescentStopsAboveTraffic(t *testing.T) {
	world := relativeTo(40, 6, 99, 9000)
	// A mile ahead: inside the mile and a half an aircraft nobody here works
	// is kept from (7-9-4, A62).
	ahead := relativeTo(39, 6, 99, 5000).Ownship
	world.Tracks = []contract.Track{{
		ID: "ahead", Callsign: "JZA9", AircraftType: "DH8D", Class: contract.TrackParticipant,
		LatitudeDeg: ahead.LatitudeDeg, LongitudeDeg: ahead.LongitudeDeg, AltitudeFtMSL: 5000,
		GroundTrackDeg: 99, GroundspeedKts: 200, Motion: contract.MotionMoving,
	}}
	h, said := expecting(t, judging("check_in", 0.95, nil), world)

	assert.Contains(t, said, "Descend and maintain six thousand, expect lower.")
	state := approachState(t, h)
	assert.Equal(t, 6000, state.Assigned.AltitudeFt)
	assert.Equal(t, 3000, state.WantedFt, "the rest is owed")
}

// A45: one seven zero is spacing. A jet still at 250 knots is turned on and
// cleared with no speed when nobody is ahead of it.
func TestNoOneSeventyWithNobodyAhead(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(), flying(relativeTo(8, -3, 99, 3000), "A319", 250),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared ILS runway zero eight right approach.")
	assert.NotContains(t, result.Transmission.Text, "knots")
}

// The ILS 08R with an initial approach fix, WESTI, eighteen miles out and
// eight north of final, whose transition runs to BUBUL, the intermediate fix,
// and down final to TAVPI, the final approach fix.
func ilsWithTransition(holdInLieu bool) contract.Procedure {
	transition := []contract.ProcedureLeg{
		{Fix: "WESTI", Path: "IF", AltitudeFt: 4000, AltitudeRule: "+", Role: contract.FixInitialApproach},
	}
	if holdInLieu {
		transition = append(transition, contract.ProcedureLeg{Fix: "WESTI", Path: "HM", CourseDeg: 63})
	}
	transition = append(transition, contract.ProcedureLeg{Fix: "BUBUL", Path: "TF", AltitudeFt: 3000, AltitudeRule: "+"})
	ils := ils08R
	ils.Transitions = []string{"WESTI"}
	ils.Segments = []contract.ProcedureSegment{
		{Kind: contract.SegmentEnroute, Transition: "WESTI", Legs: transition},
		{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "BUBUL", Path: "IF", AltitudeFt: 3000, AltitudeRule: "@", Role: contract.FixIntermediate},
			{Fix: "TAVPI", Path: "CF", CourseDeg: 83, AltitudeFt: 3000, AltitudeRule: "@", Role: contract.FixFinalApproach},
			{Fix: "RW08R", Path: "CF", CourseDeg: 83, AltitudeFt: 65, AltitudeRule: "@"},
		}},
	}
	return ils
}

// ilsWithoutInitialFix is the same approach with no transition: BUBUL, the
// intermediate fix, is where it starts.
func ilsWithoutInitialFix() contract.Procedure {
	ils := ilsWithTransition(false)
	ils.Transitions = nil
	ils.Segments = ils.Segments[1:]
	return ils
}

func approachFixes() contract.Fixes {
	fixes := map[string]contract.Fix{
		"WESTI": pointAt("WESTI", 18, 8),
		"BUBUL": pointAt("BUBUL", 12, 0),
		"TAVPI": pointAt("TAVPI", 9, 0),
	}
	return contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := fixes[strings.ToUpper(ident)]
		return fix, found, nil
	})
}

func directing(t *testing.T, world contract.WorldView, procedure contract.Procedure) *scenario.Harness {
	t.Helper()
	return directingWith(t, world, procedure, requestingTheILS(), "")
}

// directingWith is directing with the turns the model hears, on an arrival where
// the route names one.
func directingWith(t *testing.T, world contract.WorldView, procedure contract.Procedure, model contract.LanguageModel, route string) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{procedure, {Kind: contract.ProcedureSTAR, Ident: "DEANS4"}}
	h := working(t, approach.Dependencies{
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: "CYOW", Route: route}, route != "", nil
		}),
		Model: model, Stations: stations(), Weather: vfr(), Fixes: approachFixes(),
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
	h.World(world)
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Identified)
	return h
}

// A47: inbound to the initial approach fix within ninety degrees and low
// enough for a normal descent from there, the arrival is cleared direct to it
// and flies the approach as published (FAA JO 7110.65 4-8-1, 5-9-4).
func TestAnArrivalIsClearedDirectToTheInitialApproachFix(t *testing.T) {
	h := directing(t, relativeTo(33, 10, 99, 9000), ilsWithTransition(false))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Regexp(t, `^TEST123, [a-z ]+ miles from WESTI, cleared direct WESTI, `+
		`cross WESTI at or above four thousand, cleared ILS runway zero eight right approach\.$`,
		result.Transmission.Text)
	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Nil(t, state.Vectoring, "nobody is vectored")
}

// Where the chart has a hold in lieu of a procedure turn at the fix, the
// clearance says it is not flown (4-8-1).
func TestADirectClearanceOverAHoldInLieuIsStraightIn(t *testing.T) {
	h := directing(t, relativeTo(33, 10, 99, 9000), ilsWithTransition(true))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared straight-in ILS runway zero eight right approach.")
}

// A fix behind the aircraft is more than ninety degrees from the course
// leaving it, and the arrival is vectored instead.
func TestNoDirectToAFixPastNinetyDegrees(t *testing.T) {
	h := directing(t, relativeTo(10, 12, trueCourse08R+180, 5000), ilsWithTransition(false))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared direct")
	assert.Contains(t, result.Transmission.Text, "vectors ILS runway zero eight right approach")
}

// Too high for a normal descent from the fix to the final approach fix, the
// arrival is not cleared direct to it.
func TestNoDirectToAFixTooHighToDescendFrom(t *testing.T) {
	h := directing(t, relativeTo(26, 9, 99, 16000), ilsWithTransition(false))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared direct")
}

// Traffic at the crossing altitude on the way to the fix: vectors instead.
func TestNoDirectToAFixThroughTraffic(t *testing.T) {
	world := relativeTo(33, 10, 99, 4000)
	between := relativeTo(25, 9, trueCourse08R+180, 4000).Ownship
	world.Tracks = []contract.Track{{
		ID: "opposite", Callsign: "JZA9", AircraftType: "DH8D", Class: contract.TrackParticipant,
		LatitudeDeg: between.LatitudeDeg, LongitudeDeg: between.LongitudeDeg, AltitudeFtMSL: 4000,
		GroundTrackDeg: trueCourse08R + 180, GroundspeedKts: 200, Motion: contract.MotionMoving,
	}}
	h := directing(t, world, ilsWithTransition(false))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "cleared direct")
	}

	// The same aircraft with the sky empty is cleared direct: the traffic is
	// the reason.
	world.Tracks = nil
	directingClear := directing(t, world, ilsWithTransition(false))
	result, err = directingClear.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared direct WESTI")
}

// The intermediate fix is not cleared direct to where the approach publishes
// an initial approach fix, because the pilot must have been told to expect it
// (4-8-1); where it publishes none, it is.
func TestTheIntermediateFixOnlyWhereNoInitialFixIsPublished(t *testing.T) {
	where := relativeTo(14, 10, trueCourse08R+150, 4500)

	withInitial := directing(t, where, ilsWithTransition(false))
	result, err := withInitial.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared direct BUBUL")

	without := directing(t, where, ilsWithoutInitialFix())
	result, err = without.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared direct BUBUL, cross BUBUL at or above three thousand")
}

// #1444: an aircraft with an arrival to fly is vectored, as it was at every
// runway whose name no file of fixes has, and goes direct where its pilot asks.
func TestOnAnArrivalDirectIsForAPilotWhoAsks(t *testing.T) {
	ctx := context.Background()
	asking := func(direct string) *speaking {
		slots := map[string]string{"approach": "ils", "runway": "08R"}
		if direct != "" {
			slots["direct"] = direct
		}
		return &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95},
			{Intent: "approach_request", Confidence: 0.95, Slots: slots}}, readback: readBackCorrectly()}
	}
	for name, tc := range map[string]struct{ direct, want, not string }{
		"the approach alone": {"", "vectors ILS runway zero eight right approach", "direct"},
		"the fix":            {"westi", "cleared direct WESTI, cross WESTI", "unable"},
		"no fix named":       {"yes", "cleared direct WESTI, cross WESTI", "unable"},
		"a fix not heard":    {"WESTEE", "cleared direct WESTI, cross WESTI", "unable"},
		"not a starting fix": {"BUBUL", "unable direct BUBUL, ", "cleared direct"},
	} {
		t.Run(name, func(t *testing.T) {
			h := directingWith(t, relativeTo(33, 10, 99, 9000), ilsWithTransition(false), asking(tc.direct), "DCT DEANS4")
			result, err := h.Pilot(ctx, "request")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, tc.want)
			assert.NotContains(t, result.Transmission.Text, tc.not)
		})
	}
}

// The button is offered on the arrival while the fix can be given, and gives it.
func TestDirectIsAButtonOnAnArrival(t *testing.T) {
	ctx := context.Background()
	h := directingWith(t, relativeTo(33, 10, 99, 9000), ilsWithTransition(false), requestingTheILS(), "DCT DEANS4")
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	key := ""
	for _, item := range menu.Items {
		if strings.HasPrefix(item.Key, "direct:") {
			key = item.Key
		}
	}
	require.NotEmpty(t, key)
	result, err := h.Press(ctx, key)
	require.NoError(t, err)
	assert.Contains(t, result.Transmission.Text, "cleared direct WESTI")

	h = directing(t, relativeTo(33, 10, 99, 9000), ilsWithTransition(false))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	for _, item := range menu.Items {
		assert.NotContains(t, item.Key, "direct:", "given without asking")
	}
}
