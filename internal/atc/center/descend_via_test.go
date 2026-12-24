package center_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The fixes on CANUC7 where the file puts them.
var canucFixes = map[string]contract.Fix{
	"BOOTH": {Ident: "BOOTH", LatitudeDeg: 49.522369, LongitudeDeg: -122.045139},
	"VITEV": {Ident: "VITEV", LatitudeDeg: 49.4708, LongitudeDeg: -122.173519},
	"STAVE": {Ident: "STAVE", LatitudeDeg: 49.401539, LongitudeDeg: -122.347997},
	"GOPAD": {Ident: "GOPAD", LatitudeDeg: 49.356053, LongitudeDeg: -122.426872},
	// A hundred miles due east of BOOTH: where an arrival's transition begins
	// for an aircraft whose route joined it long ago.
	"EASTA": {Ident: "EASTA", LatitudeDeg: 49.522369,
		LongitudeDeg: -122.045139 + 100/(60*math.Cos(49.522369*math.Pi/180))},
	// Thirty miles due west of BOOTH, for an arrival whose only restriction is
	// below ten thousand feet.
	"WESTA": {Ident: "WESTA", LatitudeDeg: 49.522369,
		LongitudeDeg: -122.045139 - 30/(60*math.Cos(49.522369*math.Pi/180))},
}

// canuc7 is Vancouver's CANUC7 as the CIFP draws it: off 08 and 13, VITEV at or
// below flight level one niner zero; off 26L and 26R, nothing at VITEV and
// STAVE between one two thousand and niner thousand.
var canuc7 = contract.Procedure{
	Kind: contract.ProcedureSTAR, Ident: "CANUC7",
	Runways: []string{"08L", "08R", "13", "26L", "26R"},
	Segments: []contract.ProcedureSegment{
		{Kind: contract.SegmentRunway, Transition: "RW08B", Runways: []string{"08L", "08R"}, Legs: []contract.ProcedureLeg{
			{Fix: "BOOTH", Path: "IF"},
			{Fix: "VITEV", Path: "TF", AltitudeFt: 19000, AltitudeRule: "-"},
			{Fix: "STAVE", Path: "TF"},
		}},
		{Kind: contract.SegmentRunway, Transition: "RW26B", Runways: []string{"26L", "26R"}, Legs: []contract.ProcedureLeg{
			{Fix: "BOOTH", Path: "IF"},
			{Fix: "VITEV", Path: "TF"},
			{Fix: "STAVE", Path: "TF", AltitudeFt: 12000, AltitudeRule: "B"},
			{Fix: "GOPAD", Path: "TF", AltitudeFt: 9000, AltitudeRule: "+"},
		}},
	},
}

var vancouver = contract.Airport{
	ICAO: "CYVR", Name: "Vancouver Intl", City: "Vancouver",
	LatitudeDeg: 49.194697, LongitudeDeg: -123.182533,
	Procedures: []contract.Procedure{canuc7},
}

func intoVancouver(t *testing.T, runway string, world contract.WorldView) *scenario.Harness {
	t.Helper()
	return intoVancouverOn(t, runway, "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, world)
}

func intoVancouverOn(t *testing.T, runway, route string, field contract.Airport, world contract.WorldView) *scenario.Harness {
	t.Helper()
	return intoVancouverHearing(t, judging("check_in", 0.95, map[string]string{}), runway, route, field, world)
}

func intoVancouverHearing(t *testing.T, model contract.LanguageModel, runway, route string, field contract.Airport, world contract.WorldView) *scenario.Harness {
	t.Helper()
	return intoVancouverFiled(t, model, runway, route, field, 0, world)
}

// intoVancouverFiled is intoVancouverHearing for a strip with a filed cruise
// level.
func intoVancouverFiled(t *testing.T, model contract.LanguageModel, runway, route string, field contract.Airport, cruiseFt int, world contract.WorldView) *scenario.Harness {
	t.Helper()
	var inUse contract.Configuration
	if runway != "" {
		inUse = contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, true, nil
		})
	}
	return intoVancouverUsing(t, model, inUse, route, field, cruiseFt, world)
}

// intoVancouverUsing is intoVancouverFiled with the field's runway in use
// answered by inUse, which may change as the test goes.
func intoVancouverUsing(t *testing.T, model contract.LanguageModel, inUse contract.Configuration, route string, field contract.Airport, cruiseFt int, world contract.WorldView) *scenario.Harness {
	t.Helper()
	airports := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		return field, icao == "CYVR", nil
	})
	fixes := contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := canucFixes[strings.ToUpper(ident)]
		return fix, found, nil
	})
	deps := center.Dependencies{
		Model: model,
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{
				ID: "CZVR_CTR", Facility: "CZVR", Name: "VANCOUVER",
				Role: contract.RoleCenter, FrequencyHz: centreChannel,
			}, true, nil
		}),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true,
			DestinationICAO: "CYVR", Route: route,
			AltitudeFt: 36000, CruiseAltitudeFt: cruiseFt,
			SquawkCode: "1374", ClearanceID: "cx-1", IssuedBy: "CYOW_DEL",
		}},
		Airports: airports, Fixes: fixes,
		Stations: contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
			if airportID != "CYVR" {
				return nil, nil
			}
			return []contract.StationView{{
				// As apt.dat publishes it: the sector, and not the place.
				ID: "CYVR_APP", Facility: "CYVR", Name: "Arrival Low Inner",
				Role: contract.RoleApproach, FrequencyHz: 133100000,
			}}, nil
		}),
		Field: inUse,
	}
	h, err := scenario.New(center.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZVR_CTR", Facility: "CZVR", Name: "VANCOUVER", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(world)
	_, err = h.Pilot(context.Background(), "Vancouver centre, test one two three with you")
	require.NoError(t, err)
	h.World(world)
	return h
}

// eastOfBooth is the aircraft westbound at FL388 a number of miles before BOOTH.
func eastOfBooth(miles, groundspeedKts float64) contract.WorldView {
	booth := canucFixes["BOOTH"]
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg:   booth.LatitudeDeg,
		LongitudeDeg:  booth.LongitudeDeg + miles/(60*math.Cos(booth.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: 38800, HeadingDeg: 270, GroundspeedKts: groundspeedKts,
	}}
}

func observed(t *testing.T, h *scenario.Harness, world contract.WorldView) *contract.Transmission {
	t.Helper()
	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result.Transmission
}

// Off 08, VITEV at or below FL190 is six miles past BOOTH. From FL388 that is
// 59 miles of descent plus 15 flown at 440 knots while it is said: due with
// about 74 track miles to VITEV, not at 90, and once.
func TestAnArrivalIsDescendedViaWhereItHasToStartDown(t *testing.T) {
	h := intoVancouver(t, "08R", eastOfBooth(140, 440))

	far := observed(t, h, eastOfBooth(140, 440))
	if far != nil {
		assert.NotContains(t, far.Text, "cleared via", "no route-only clearance ahead of the descent")
		assert.NotContains(t, far.Text, "descend")
	}
	early := observed(t, h, eastOfBooth(84, 440))
	if early != nil {
		assert.NotContains(t, early.Text, "descend")
	}

	due := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, due)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", due.Text)
	assert.Equal(t, contract.CategoryClearance, due.Category)
	assert.True(t, due.RequiresReadback)
	assert.True(t, centerState(t, h).DescendVia)
	assert.Equal(t, "CANUC7", centerState(t, h).Arrival)

	later := observed(t, h, eastOfBooth(40, 440))
	if later != nil {
		assert.NotContains(t, later.Text, "descend", "the published altitudes are the descent")
	}
}

// The groundspeed is what moves the point: the same miles out is due for an
// aircraft covering twenty of them while the clearance is read back, and not
// for one covering ten.
func TestAFasterAircraftIsToldEarlier(t *testing.T) {
	fast := intoVancouver(t, "08R", eastOfBooth(73, 600))
	quick := observed(t, fast, eastOfBooth(73, 600))
	require.NotNil(t, quick)
	assert.Contains(t, quick.Text, "descend via the CANUC seven arrival")

	slow := intoVancouver(t, "08R", eastOfBooth(73, 300))
	if waited := observed(t, slow, eastOfBooth(73, 300)); waited != nil {
		assert.NotContains(t, waited.Text, "descend")
	}
}

// The runway decides the restriction. Landing 26, STAVE at or below twelve
// thousand is the one to meet and it needs the descent sooner than VITEV does
// off 08; with no runway known, the more demanding of the two plans it.
func TestTheRunwayInUseDecidesWhichRestrictionPlansTheDescent(t *testing.T) {
	west := intoVancouver(t, "26L", eastOfBooth(80, 440))
	due := observed(t, west, eastOfBooth(80, 440))
	require.NotNil(t, due)
	assert.Contains(t, due.Text, "descend via the CANUC seven arrival")

	east := intoVancouver(t, "08R", eastOfBooth(80, 440))
	if waited := observed(t, east, eastOfBooth(80, 440)); waited != nil {
		assert.NotContains(t, waited.Text, "descend")
	}

	unknown := intoVancouver(t, "", eastOfBooth(80, 440))
	planned := observed(t, unknown, eastOfBooth(80, 440))
	require.NotNil(t, planned)
	assert.Contains(t, planned.Text, "descend via the CANUC seven arrival")
}

// Handed to the terminal controller, an aircraft descending via the arrival is
// going to the lowest altitude it publishes, not to the cruise level it was
// last assigned: off 26 that is GOPAD at niner thousand.
func TestTheHandoffAfterDescendViaCarriesTheArrivalsBottom(t *testing.T) {
	h := intoVancouver(t, "26L", eastOfBooth(80, 440))
	due := observed(t, h, eastOfBooth(80, 440))
	require.NotNil(t, due)
	require.Contains(t, due.Text, "descend via")
	assert.Equal(t, 9000, centerState(t, h).DescendViaFt)

	// Inside fifty miles of the field, where the terminal facility takes it.
	result, err := h.Advance(flown).World(eastOfBooth(-5, 300)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// Called the way a pilot calls it, not the way the field files it.
	assert.Equal(t, "TEST123, contact Vancouver Arrival one three three point one.", result.Transmission.Text)
	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"altitudeFt":9000`)
}

// Asked what they are cleared to, a pilot descending via the arrival is told
// that, not a level.
func TestAPilotDescendingViaIsToldTheArrivalWhenAskedTheirAltitude(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"assigned_level_ft"},
		preface: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}
	h := intoVancouverHearing(t, model, "26L",
		"DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, eastOfBooth(80, 440))
	due := observed(t, h, eastOfBooth(80, 440))
	require.NotNil(t, due)
	require.True(t, centerState(t, h).DescendVia)

	heard, err := h.Pilot(context.Background(), "confirm our altitude")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing west.", answered.Text)
}

// A descent through ten thousand feet has to slow to two hundred and fifty
// knots before it can carry on down: a mile for every ten knots, from the
// airspeed the aircraft is flying. The same distance out is due at 300 knots
// and not yet at 250.
func TestADescentThroughTenThousandAllowsForSlowingDown(t *testing.T) {
	westa := contract.Procedure{
		Kind: contract.ProcedureSTAR, Ident: "WESTA1", Runways: []string{"08R"},
		Segments: []contract.ProcedureSegment{{
			Kind: contract.SegmentRunway, Transition: "RW08B", Runways: []string{"08R"},
			Legs: []contract.ProcedureLeg{
				{Fix: "BOOTH", Path: "IF"},
				{Fix: "WESTA", Path: "TF", AltitudeFt: 5500, AltitudeRule: "@"},
			},
		}},
	}
	field := vancouver
	field.Procedures = []contract.Procedure{westa}
	// From FL388 to 5,500 at 440 knots: 99.9 miles of descent and 14.7 flown
	// while it is said, so due at 114.6 track miles — and 119.6 at 300 knots
	// indicated. 87 miles before BOOTH is 117 to WESTA.
	at := func(iasKts float64) contract.WorldView {
		world := eastOfBooth(87, 440)
		world.Ownship.IndicatedAirspeedKts = iasKts
		return world
	}

	fast := intoVancouverOn(t, "08R", "DCT BOOTH WESTA1", field, at(300))
	due := observed(t, fast, at(300))
	require.NotNil(t, due)
	assert.Contains(t, due.Text, "descend via the WESTA one arrival")

	slow := intoVancouverOn(t, "08R", "DCT BOOTH WESTA1", field, at(250))
	if waited := observed(t, slow, at(250)); waited != nil {
		assert.NotContains(t, waited.Text, "descend")
	}
}

// askingForLower is a pilot who checks in and then asks to come down without
// naming a level, as many times as the scenario asks.
func askingForLower(times int) *speaking {
	turns := []judgementStub{{Intent: "check_in", Confidence: 0.95}}
	for range times {
		turns = append(turns, judgementStub{
			Intent: "altitude_request", Confidence: 0.92,
			Slots: map[string]string{"direction": "lower"},
		})
	}
	return &speaking{turns: turns}
}

func intoVancouverAsking(t *testing.T, model contract.LanguageModel, world contract.WorldView) *scenario.Harness {
	t.Helper()
	return intoVancouverHearing(t, model, "08R",
		"DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, world)
}

// Into Vancouver, "requests lower altitude" was answered "say requested
// altitude" a minute before Center descended the aircraft on its own. The
// descent was planned; the pilot is told how far until it.
func TestARequestForLowerBeforeTheDescentIsToldWhenToExpectIt(t *testing.T) {
	h := intoVancouverAsking(t, askingForLower(1), eastOfBooth(140, 440))

	// Off 08 the descent is due at about 73.5 track miles before VITEV, which is
	// 146 miles on: 72 miles to go, said as the five above it.
	heard, err := h.Pilot(context.Background(), "Vancouver centre, test one two three, request lower")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, expect descent in seven five miles.", heard.Transmission.Text)
	assert.False(t, centerState(t, h).DescendVia, "telling them when clears nothing")
}

// Asked once the descent is due, it is given.
func TestARequestForLowerWhenTheDescentIsDueGetsIt(t *testing.T) {
	h := intoVancouverAsking(t, askingForLower(1), eastOfBooth(66, 440))

	heard, err := h.Pilot(context.Background(), "Vancouver centre, test one two three, request lower")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", heard.Transmission.Text)
	assert.True(t, heard.Transmission.RequiresReadback)
	assert.True(t, centerState(t, h).DescendVia)
}

// Already descending via the arrival, the answer is the clearance they have.
func TestARequestForLowerWhileDescendingViaHearsTheClearanceAgain(t *testing.T) {
	h := intoVancouverAsking(t, askingForLower(1), eastOfBooth(66, 440))
	due := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, due)
	require.True(t, centerState(t, h).DescendVia)

	heard, err := h.Pilot(context.Background(), "request lower")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", heard.Transmission.Text)
}

// A request for higher, or one with no plan behind it, is still asked for the
// level they want.
func TestARequestForHigherIsStillAskedForTheLevel(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "altitude_request", Confidence: 0.9, Slots: map[string]string{"direction": "higher"}},
	}}
	h := intoVancouverAsking(t, model, eastOfBooth(140, 440))

	heard, err := h.Pilot(context.Background(), "any chance of higher")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, say requested altitude.", heard.Transmission.Text)
}

// Off 26 the transition is the west one, and the clearance says so; with no
// runway known it says nothing it cannot back.
func TestDescendViaNamesTheLandingDirection(t *testing.T) {
	west := intoVancouver(t, "26L", eastOfBooth(80, 440))
	due := observed(t, west, eastOfBooth(80, 440))
	require.NotNil(t, due)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing west.", due.Text)
	assert.Equal(t, "landing west", centerState(t, west).DescendViaLanding)
	// The runway goes with the clearance as data, because an arrival that
	// publishes its altitudes only on runway transitions cannot be flown
	// without it: POE420 into Toronto found no BOXUM7 legs and climbed on.
	assert.Equal(t, []contract.Element{{Kind: contract.ElementDescendVia, Procedure: "CANUC7", Runway: "26L"}}, due.Elements)

	unknown := intoVancouver(t, "", eastOfBooth(80, 440))
	planned := observed(t, unknown, eastOfBooth(80, 440))
	require.NotNil(t, planned)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival.", planned.Text)
}

// Where two runways landing the same way fly different transitions, the
// direction does not say which, so the runway transition is named.
func TestDescendViaNamesTheRunwayTransitionWhereTheDirectionIsAmbiguous(t *testing.T) {
	split := canuc7
	split.Segments = append([]contract.ProcedureSegment{}, canuc7.Segments...)
	split.Segments[1] = contract.ProcedureSegment{
		Kind: contract.SegmentRunway, Transition: "RW26L", Runways: []string{"26L"},
		Legs: canuc7.Segments[1].Legs,
	}
	split.Segments = append(split.Segments, contract.ProcedureSegment{
		Kind: contract.SegmentRunway, Transition: "RW26R", Runways: []string{"26R"},
		Legs: []contract.ProcedureLeg{
			{Fix: "BOOTH", Path: "IF"},
			{Fix: "STAVE", Path: "TF", AltitudeFt: 11000, AltitudeRule: "-"},
		},
	})
	field := vancouver
	field.Procedures = []contract.Procedure{split}
	h := intoVancouverOn(t, "26L", "DCT BOOTH CANUC7", field, eastOfBooth(80, 440))

	due := observed(t, h, eastOfBooth(80, 440))
	require.NotNil(t, due)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, runway two six left transition.", due.Text)
}

// AC21's route out of Ottawa joins IMEBA9 at TUKIR, just southwest of the
// field. Over Lake Ontario, about a hundred miles from Toronto with TUKIR far
// behind, Center counted from the aircraft back to TUKIR and on along the
// arrival, and answered "request lower" with "expect descent in one four five
// miles" while the FMC put the top of descent five miles ahead. The miles are
// counted from where the aircraft is on the arrival, not from where the
// arrival begins.
func TestTheDescentIsPlannedFromWhereTheAircraftIsOnTheArrival(t *testing.T) {
	joined := canuc7
	joined.Segments = []contract.ProcedureSegment{{
		Kind: contract.SegmentRunway, Transition: "RW08B", Runways: []string{"08L", "08R"},
		Legs: []contract.ProcedureLeg{
			{Fix: "EASTA", Path: "IF"},
			{Fix: "BOOTH", Path: "TF"},
			{Fix: "VITEV", Path: "TF", AltitudeFt: 19000, AltitudeRule: "-"},
			{Fix: "STAVE", Path: "TF"},
		},
	}}
	field := vancouver
	field.Procedures = []contract.Procedure{joined}

	// Thirty miles short of BOOTH, seventy past EASTA: VITEV is thirty-six
	// track miles ahead, and from FL388 the descent to FL190 needs seventy-four.
	h := intoVancouverOn(t, "08R", "DCT EASTA CANUC7", field, eastOfBooth(30, 440))
	said := observed(t, h, eastOfBooth(30, 440))
	require.NotNil(t, said, "the descent is due, not a hundred and forty miles away")
	assert.Contains(t, said.Text, "descend via the CANUC seven arrival")
}

// splitRunways is CANUC7 with 26L and 26R flying different transitions, so the
// landing direction alone does not say which.
func splitRunways(country string) contract.Airport {
	split := canuc7
	split.Segments = append([]contract.ProcedureSegment{}, canuc7.Segments...)
	split.Segments[1] = contract.ProcedureSegment{
		Kind: contract.SegmentRunway, Transition: "RW26L", Runways: []string{"26L"},
		Legs: canuc7.Segments[1].Legs,
	}
	split.Segments = append(split.Segments, contract.ProcedureSegment{
		Kind: contract.SegmentRunway, Transition: "RW26R", Runways: []string{"26R"},
		Legs: []contract.ProcedureLeg{
			{Fix: "BOOTH", Path: "IF"},
			{Fix: "STAVE", Path: "TF", AltitudeFt: 11000, AltitudeRule: "-"},
		},
	})
	field := vancouver
	field.Country = country
	field.Procedures = []contract.Procedure{split}
	return field
}

// Into CYUL on HABBS7 this position said "runway zero six left transition".
// That is FAA phraseology; a Canadian controller names a STAR's transitions
// only by their enroute fix and gives the runway as the one to expect (NAV
// CANADA RNAV phraseology). At a Canadian field the runway is said that way,
// whether or not the landing direction alone would have named the transition
// (C31).
func TestACanadianArrivalIsToldTheRunwayToExpect(t *testing.T) {
	split := intoVancouverOn(t, "26L", "DCT BOOTH CANUC7", splitRunways("CAN Canada"), eastOfBooth(80, 440))
	due := observed(t, split, eastOfBooth(80, 440))
	require.NotNil(t, due)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, expect runway two six left.", due.Text)

	field := vancouver
	field.Country = "CAN Canada"
	west := intoVancouverOn(t, "26L", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", field, eastOfBooth(80, 440))
	due = observed(t, west, eastOfBooth(80, 440))
	require.NotNil(t, due)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, expect runway two six left.", due.Text)
}

// And in the United States the runway transition is named, as the FAA says it.
func TestAUSArrivalIsToldTheRunwayTransition(t *testing.T) {
	h := intoVancouverOn(t, "26L", "DCT BOOTH CANUC7", splitRunways("USA United States"), eastOfBooth(80, 440))
	due := observed(t, h, eastOfBooth(80, 440))
	require.NotNil(t, due)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, runway two six left transition.", due.Text)
}

// below is eastOfBooth at a lower level.
func below(world contract.WorldView, altitudeFt float64) contract.WorldView {
	world.Ownship.AltitudeFtMSL = altitudeFt
	return world
}

// An aircraft whose arrival descent is already due is not climbed to its
// filed cruise on check-in. Toronto Center gave ACA122 "climb and maintain
// flight level three six zero" at FL355, and "descend via the IMEBA niner
// arrival" two seconds later.
func TestACheckInWithTheDescentDueIsNotClimbedToCruise(t *testing.T) {
	due := below(eastOfBooth(50, 440), 35500)
	h := intoVancouverFiled(t, judging("check_in", 0.95, map[string]string{}),
		"08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, 38000, due)

	state := centerState(t, h)
	assert.True(t, state.Identified)
	assert.Nil(t, state.Assigned, "no climb to a cruise the arrival has replaced")
}

// Still short of the descent, the climb to cruise is owed as before.
func TestACheckInShortOfTheDescentIsStillClimbedToCruise(t *testing.T) {
	far := below(eastOfBooth(200, 440), 35500)
	h := intoVancouverFiled(t, judging("check_in", 0.95, map[string]string{}),
		"08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, 38000, far)

	state := centerState(t, h)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 38000, state.Assigned.AltitudeFt)
}

// "Descend via" replaces a level still waiting to be read back: the level's
// reminder is cancelled and its readback no longer expected.
func TestDescendViaReplacesALevelStillAwaitingItsReadback(t *testing.T) {
	far := below(eastOfBooth(200, 440), 35500)
	h := intoVancouverFiled(t, judging("check_in", 0.95, map[string]string{}),
		"08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, 38000, far)
	level := centerState(t, h).Assigned
	require.NotNil(t, level)
	require.False(t, level.ReadBack)

	result, err := h.World(below(eastOfBooth(50, 440), 35500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "descend via")

	assert.Nil(t, centerState(t, h).Assigned)
	cancelled := false
	for _, timer := range result.Timers {
		if timer.Cancel && timer.ID == level.ID+":readback" {
			cancelled = true
		}
	}
	assert.True(t, cancelled, "the level's reminder is cancelled")
}
