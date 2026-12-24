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

// Speed in the sequence, and the speeds an arrival publishes (A55).
//
// Into Ottawa on 19 November ACA252 came off DEANS4 at 345 knots through 9,900
// feet, flew its downwind at 250 and heard one speed in twenty-six minutes,
// the one seven zero with the clearance. A speed was given only behind an
// arrival already established on the same final, which is not where a
// sequence is built, and the vector off DEANS4 cancelled its published 250 and
// 210 without a word.

// downwindArrival is an arrival flown down 08R's downwind that ends without
// joining the approach, as DEANS4's runway 14 branch ends "from PETLU, expect
// vectors": two five zero or less at ENTRY, two three zero or less abeam the
// field and two one zero at the end of the downwind.
func downwindArrival() (contract.Procedure, contract.Fixes) {
	fixes := map[string]contract.Fix{
		"ENTRY": pointAt("ENTRY", -25, 6),
		"ABEAM": pointAt("ABEAM", 0, 6),
		"DWEND": pointAt("DWEND", 12, 6),
	}
	star := contract.Procedure{
		Kind: contract.ProcedureSTAR, Ident: "TEST2A", Runways: []string{"08R"},
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentRunway, Transition: "RW08R", Runways: []string{"08R"}, Legs: []contract.ProcedureLeg{
				{Fix: "ENTRY", Path: "IF", SpeedKts: 250, SpeedRule: "-"},
				{Fix: "ABEAM", Path: "TF", SpeedKts: 230, SpeedRule: "-"},
				{Fix: "DWEND", Path: "TF", SpeedKts: 210, SpeedRule: "@"},
				{Fix: "DWEND", Path: "FM", CourseDeg: 263},
			}},
		},
	}
	return star, contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := fixes[strings.ToUpper(ident)]
		return fix, found, nil
	})
}

// unpublishedDownwindArrival is downwindArrival with no speeds published, so
// the arrival holds the aircraft to nothing.
func unpublishedDownwindArrival() (contract.Procedure, contract.Fixes) {
	star, fixes := downwindArrival()
	for i := range star.Segments[0].Legs {
		star.Segments[0].Legs[i].SpeedKts, star.Segments[0].Legs[i].SpeedRule = 0, ""
	}
	return star, fixes
}

// sequencedOn is a jet identified on an arrival into CYOW, with the
// characteristics that say it is one.
func sequencedOn(t *testing.T, star contract.Procedure, fixes contract.Fixes, world contract.WorldView) *scenario.Harness {
	t.Helper()
	return sequencedIn(t, "", star, fixes, world)
}

// sequencedIn is sequencedOn at a field publishing a country, so it works to
// that state's order.
func sequencedIn(t *testing.T, country string, star contract.Procedure, fixes contract.Fixes, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h, _ := identifiedIn(t, country, star, fixes, world)
	return h
}

// identifiedIn is sequencedIn, with what the identification said.
func identifiedIn(t *testing.T, country string, star contract.Procedure, fixes contract.Fixes,
	world contract.WorldView) (*scenario.Harness, *contract.Transmission) {
	t.Helper()
	field := cyow
	field.Country = country
	field.Procedures = []contract.Procedure{ils08R, star}
	h := working(t, approach.Dependencies{
		Model: requestingTheILS(), Stations: stations(), Weather: vfr(), Sizes: characteristics(),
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
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: "CYOW", Route: "DCT ENTRY " + star.Ident}, true, nil
		}),
		Fixes: fixes,
	})
	h.World(world)
	checkIn, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Identified)
	return h, checkIn.Transmission
}

// tick is the radar a while later, with the aircraft and everyone else where
// the world puts them.
func tick(t *testing.T, h *scenario.Harness, world contract.WorldView) contract.Outcome {
	t.Helper()
	result, err := h.Advance(flown).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result.Outcome
}

// Twenty-odd flying miles behind an arrival six miles out on final, a jet
// gains nothing by flying slower: the one ahead will have landed long before
// it gets there. Speed is the minimum necessary (5-7-1).
func TestAJetFarBehindInTheSequenceIsGivenNoSpeed(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withLeader(flying(relativeTo(-10, 4, 250, 8000), "A319", 250), 6),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
}

// An arrival on its base for the same runway, not on any final yet, is ahead in
// the sequence. Before A55 nobody was anybody's leader until established on the
// final course.
func TestAJetBehindAnArrivalOnItsBaseIsSlowed(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withArrival(flying(relativeTo(15, 4, 279, 3000), "A319", 250), "base", 12, -5, 9, 3000),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "reduce speed to two one zero")
	assert.Equal(t, 210, approachState(t, h).SpeedKts)
}

// highBehindAnother is an arrival at twelve thousand feet and 300 knots, with
// another eight miles ahead of it.
func highBehindAnother() contract.WorldView {
	return withArrival(flying(relativeTo(-26, 6, 279, 12000), "A319", 300), "ahead", -18, 6, 279, 9000)
}

// Above 10,000 feet the floor is two five zero (5-7-3), given on its own to an
// arrival still on its arrival with somebody ahead; and once the one ahead has
// gone and it has fallen well behind, it is told the speed is over (5-7-4).
func TestAHighArrivalIsSlowedToTwoFiveZeroAndReleased(t *testing.T) {
	star, fixes := unpublishedDownwindArrival()
	h := sequencedOn(t, star, fixes, highBehindAnother())

	slowed := tick(t, h, highBehindAnother())
	require.NotNil(t, slowed.Transmission)
	assert.Equal(t, "TEST123, reduce speed to two five zero.", slowed.Transmission.Text)
	assert.Equal(t, 250, approachState(t, h).SpeedKts)

	released := tick(t, h, flying(relativeTo(-26, 6, 279, 11000), "A319", 250))
	require.NotNil(t, released.Transmission)
	assert.Equal(t, "TEST123, resume normal speed.", released.Transmission.Text)
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// Still on an arrival that publishes a speed lower than the sequence wants, the
// arrival's speed already holds the aircraft back: nothing is said.
func TestAPublishedSpeedLowerThanTheSequenceIsLeftToTheArrival(t *testing.T) {
	star, fixes := downwindArrival()
	h := sequencedOn(t, star, fixes, highBehindAnother())

	result := tick(t, h, highBehindAnother())
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "speed")
	}
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// A vector off an arrival cancels its published speeds (5-7-1, 5-6-2). With an
// arrival ahead in the sequence, the speed the arrival was holding the aircraft
// to is restated with the vector rather than let go and given back later.
func TestTheVectorOffAnArrivalKeepsItsPublishedSpeedBehindTraffic(t *testing.T) {
	star, fixes := downwindArrival()
	// On the downwind past ABEAM's two three zero or less, already slowed
	// for DWEND's two one zero, with an arrival on final far enough ahead
	// that the sequence asks for no speed of its own.
	world := func() contract.WorldView {
		return withLeader(flying(relativeTo(2, 6, 279, 3000), "A319", 212), 4)
	}
	h := sequencedOn(t, star, fixes, world())

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// The level it keeps is said again off the arrival (5-6-2, Doc 4444
	// 6.5.2.4.5), and the speed after it.
	assert.Contains(t, result.Transmission.Text,
		", maintain three thousand, maintain two one zero knots, vectors ILS runway zero eight right approach")
	assert.Equal(t, 210, approachState(t, h).SpeedKts)
}

// With nobody ahead, the vector cancels the arrival's speeds and that is all:
// no speed is needed, so none is said.
func TestTheVectorOffAnArrivalWithNobodyAheadSaysNoSpeed(t *testing.T) {
	star, fixes := downwindArrival()
	h := sequencedOn(t, star, fixes, flying(relativeTo(2, 6, 279, 3000), "A319", 228))

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
	assert.NotContains(t, result.Transmission.Text, "knots")
	assert.Contains(t, result.Transmission.Text, ", maintain three thousand, vectors ILS",
		"the vector cancels the arrival's levels too, so the level it keeps is said")
}

// What each state's order says, where they differ (A55).

// ICAO slows a turbojet below FL 150 to no less than its minimum clean speed,
// about 220 knots, rather than the FAA's 210 below 10,000 feet, and its phrase
// carries the unit (Doc 4444 4.6.3.5, 12.4.1.6).
func TestUnderICAOAJetBelowFL150IsSlowedToTwoTwoZeroKnots(t *testing.T) {
	star, fixes := unpublishedDownwindArrival()
	at := func() contract.WorldView {
		return withArrival(flying(relativeTo(-26, 6, 279, 12000), "A319", 280), "ahead", -18, 6, 279, 9000)
	}
	h := sequencedIn(t, "DEU Germany", star, fixes, at())

	slowed := tick(t, h, at())
	require.NotNil(t, slowed.Transmission)
	assert.Equal(t, "TEST123, reduce speed to two two zero knots.", slowed.Transmission.Text)

	faa := sequencedIn(t, "USA United States", star, fixes, at())
	slowed = tick(t, faa, at())
	require.NotNil(t, slowed.Transmission)
	assert.Equal(t, "TEST123, reduce speed to two five zero.", slowed.Transmission.Text,
		"above 10,000 feet the FAA's floor is two five zero (5-7-3)")
}

// Ending a speed on an arrival that publishes its own: the FAA and ICAO send
// the aircraft back to the published speeds by name (5-7-4, 12.4.1.6 k). In
// Canada "resume normal speed" already leaves the procedure's speeds in force
// (TC AIM RAC 9.7.3), and there is no other phrase.
func TestResumingOnAnArrivalIsSaidTheStatesWay(t *testing.T) {
	star, fixes := downwindArrival()
	behind := func() contract.WorldView {
		return withArrival(flying(relativeTo(-26, 6, 279, 9000), "A319", 250), "ahead", -18, 6, 279, 8000)
	}
	alone := func() contract.WorldView { return flying(relativeTo(-26, 6, 279, 9000), "A319", 210) }
	for country, want := range map[string]string{
		"USA United States": "TEST123, resume published speed.",
		"DEU Germany":       "TEST123, resume published speed.",
		"CAN Canada":        "TEST123, resume normal speed.",
	} {
		h := sequencedIn(t, country, star, fixes, behind())
		slowed := tick(t, h, behind())
		require.NotNil(t, slowed.Transmission, country)
		require.Contains(t, slowed.Transmission.Text, "reduce speed to two", country)

		released := tick(t, h, alone())
		require.NotNil(t, released.Transmission, country)
		assert.Equal(t, want, released.Transmission.Text, country)
	}
}

// Under ICAO a clearance to an aircraft on a STAR with restrictions still ahead
// says whether they stand (Doc 4444 6.5.2.4.1): the levels are cancelled, as
// "descend and maintain" cancels them under the FAA, and the speeds kept. With
// only speeds ahead it is "descend via STAR" alone.
func TestUnderICAOTheDescentOnASTARSaysWhatOfItStands(t *testing.T) {
	star, fixes := downwindArrival()
	world := flying(relativeTo(-26, 6, 279, 9000), "A319", 250)

	_, said := identifiedIn(t, "DEU Germany", star, fixes, world)
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "Descend via STAR to three thousand feet.")

	withLevels := star
	withLevels.Segments = []contract.ProcedureSegment{star.Segments[0]}
	withLevels.Segments[0].Legs = append([]contract.ProcedureLeg(nil), star.Segments[0].Legs...)
	withLevels.Segments[0].Legs[2].AltitudeFt, withLevels.Segments[0].Legs[2].AltitudeRule = 4000, "+"
	_, said = identifiedIn(t, "DEU Germany", withLevels, fixes, world)
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "Descend via STAR to three thousand feet, cancel level restrictions.")

	_, said = identifiedIn(t, "USA United States", withLevels, fixes, world)
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "Descend and maintain three thousand.",
		"under the FAA the words already cancel the levels and keep the speeds (4-5-7)")
}

// A propeller aircraft behind an arrival on its base is slowed at its own
// floor, two hundred outside twenty flying miles (FAA JO 7110.65 5-7-3) (A55).
func TestATurbopropBehindAnArrivalIsSlowedAtItsOwnFloor(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withArrival(flying(relativeTo(15, 4, 279, 3000), "DH8D", 240), "base", 12, -5, 9, 3000),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "reduce speed to two zero zero")
	assert.Equal(t, 200, approachState(t, h).SpeedKts)
}

// A propeller aircraft already slower than its floor is told nothing.
func TestATurbopropAlreadySlowIsNotSlowed(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withArrival(flying(relativeTo(15, 4, 279, 3000), "DH8D", 190), "base", 12, -5, 9, 3000),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
	assert.NotContains(t, result.Transmission.Text, "knots")
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// The UK keeps two one zero below FL 150 rather than ICAO's two two zero, and
// says the unit (CAP 493 Section 1 Chapter 12 2.4, CAP 413 6.24); a speed no
// longer needed is "no ATC speed restriction" (CAP 413 6.3); and a descent on
// a STAR is the plain one, since CAP 413 has no "descend via".
func TestTheUKSlowsAJetToTwoOneZeroKnotsBelowFL150(t *testing.T) {
	star, fixes := unpublishedDownwindArrival()
	at := func() contract.WorldView {
		return withArrival(flying(relativeTo(-26, 6, 279, 12000), "A319", 280), "ahead", -18, 6, 279, 9000)
	}
	h, said := identifiedIn(t, "GBR United Kingdom", star, fixes, at())
	require.NotNil(t, said)
	assert.NotContains(t, said.Text, "via STAR")

	slowed := tick(t, h, at())
	require.NotNil(t, slowed.Transmission)
	assert.Equal(t, "TEST123, reduce speed to two one zero knots.", slowed.Transmission.Text)

	released := tick(t, h, flying(relativeTo(-26, 6, 279, 11000), "A319", 210))
	require.NotNil(t, released.Transmission)
	assert.Equal(t, "TEST123, no ATC speed restriction.", released.Transmission.Text)
}

// oneLevel is a shared level record holding one assignment.
type oneLevel struct{ assignment contract.LevelAssignment }

func (*oneLevel) Assign(context.Context, contract.LevelAssignment) error { return nil }
func (l *oneLevel) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	return l.assignment, flightID == l.assignment.FlightID, nil
}

// The radar cannot tell a departure turning crosswind from an arrival on a
// base. The level somebody assigned it can: an aircraft cleared to climb is
// not landing ahead of anybody (A55).
func TestAClimbingDepartureIsNobodysLeader(t *testing.T) {
	world := func() contract.WorldView {
		view := withArrival(flying(relativeTo(15, 4, 279, 3000), "A319", 250), "base", 12, -5, 9, 3000)
		view.Tracks[len(view.Tracks)-1].FlightID = "other-flight"
		return view
	}
	for _, tc := range []struct {
		name     string
		assigned contract.LevelAssignment
		slowed   bool
	}{
		{"descending to it", contract.LevelAssignment{FlightID: "other-flight", AltitudeFt: 3000, Role: contract.RoleApproach}, true},
		{"climbing", contract.LevelAssignment{FlightID: "other-flight", AltitudeFt: 9000, Role: contract.RoleApproach}, false},
		{"Departure's", contract.LevelAssignment{FlightID: "other-flight", AltitudeFt: 3000, Role: contract.RoleDeparture}, false},
	} {
		field := cyow
		field.Procedures = []contract.Procedure{ils08R}
		h := working(t, approach.Dependencies{
			Model: requestingTheILS(), Stations: stations(), Weather: vfr(), Sizes: characteristics(),
			Levels: &oneLevel{tc.assigned},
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
		h.World(world())
		_, err := h.Pilot(context.Background(), "approach, test one two three with you")
		require.NoError(t, err, tc.name)
		result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
		require.NoError(t, err, tc.name)
		require.NotNil(t, result.Transmission, tc.name)
		assert.Equal(t, tc.slowed, strings.Contains(result.Transmission.Text, "reduce speed"), tc.name)
	}
}
