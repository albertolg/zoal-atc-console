package approach_test

import (
	"context"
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

// Queenstown's runway 23 as cycle 2612 publishes it, and ANZ115's way there on
// 15 December (A89).

var queenstownFixes = map[string]geo.Point{
	"DOVOT": geo.At(-44.1593, 168.939869), "POPON": geo.At(-44.354564, 168.737711),
	"UBDAM": geo.At(-44.655769444, 168.422305556), "LADIP": geo.At(-44.787077778, 168.566197222),
	"OLBUK": geo.At(-44.901233333, 168.654719444), "MABGA": geo.At(-44.904144167, 168.737427778),
	"UGPED": geo.At(-44.906541667, 168.806847222), "OSOPU": geo.At(-44.911833333, 168.972205556),
	"QN774": geo.At(-44.938236111, 169.045794444), "ATVUP": geo.At(-44.979633333, 169.068627778),
	"QN760": geo.At(-45.035772222, 169.004986111), "APEXA": geo.At(-45.027097222, 168.945530556),
	"LARAV": geo.At(-45.004872222, 168.895027778), "ATKIL": geo.At(-44.830661111, 169.243636111),
	"QN780": geo.At(-44.845263889, 169.156016667), "TOGOX": geo.At(-44.880663889, 169.084783333),
	"QN770": geo.At(-44.935638889, 169.064469444),
}

func atOrAbove(fix, path string, feet int, role contract.FixRole) contract.ProcedureLeg {
	return contract.ProcedureLeg{Fix: fix, Path: path, AltitudeFt: feet, AltitudeRule: "+", Role: role}
}

func rnav23(letter string) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureApproach, Ident: "R23-" + letter, Approach: contract.ApproachRNAV,
		Runways: []string{"23"}, Transitions: []string{"ATKIL", "UGPED"},
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "ATKIL", Legs: []contract.ProcedureLeg{
				atOrAbove("ATKIL", "IF", 10000, contract.FixInitialApproach), atOrAbove("QN780", "TF", 8600, ""),
				atOrAbove("TOGOX", "RF", 8600, ""), atOrAbove("QN770", "RF", 7500, ""),
				atOrAbove("ATVUP", "TF", 6700, contract.FixIntermediate),
			}},
			{Kind: contract.SegmentEnroute, Transition: "UGPED", Legs: []contract.ProcedureLeg{
				atOrAbove("UGPED", "IF", 10000, contract.FixInitialApproach), atOrAbove("OSOPU", "TF", 8700, ""),
				atOrAbove("QN774", "RF", 7600, ""), atOrAbove("ATVUP", "RF", 6700, contract.FixIntermediate),
			}},
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				atOrAbove("ATVUP", "IF", 6700, ""), atOrAbove("QN760", "RF", 5100, ""), atOrAbove("APEXA", "RF", 4200, ""),
				{Fix: "LARAV", Path: "TF", CourseDeg: 278, AltitudeFt: 3300, AltitudeRule: "+", Role: contract.FixFinalApproach},
				{Fix: "RW23", Path: "TF", CourseDeg: 234, AltitudeFt: 1221, Role: contract.FixMissedApproachPoint},
				{Fix: "QN727", Path: "TF", CourseDeg: 234, Missed: true},
				{Fix: "SUNGU", Path: "HM", AltitudeFt: 10000, Missed: true, Role: contract.FixHolding},
			}},
		},
	}
}

func ubda6b() contract.Procedure {
	ubdam := contract.ProcedureLeg{Fix: "UBDAM", Path: "TF", AltitudeFt: 24000, AltitudeRule: "B", SpeedKts: 250, SpeedRule: "-"}
	return contract.Procedure{
		Kind: contract.ProcedureSTAR, Ident: "UBDA6B", Runways: []string{"23"}, Transitions: []string{"DOVOT"},
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "DOVOT", Legs: []contract.ProcedureLeg{{Fix: "DOVOT", Path: "IF"}, {Fix: "POPON", Path: "TF"}, ubdam}},
			{Kind: contract.SegmentRunway, Transition: "RW23", Runways: []string{"23"}, Legs: []contract.ProcedureLeg{
				ubdam, atOrAbove("LADIP", "TF", 11000, ""), {Fix: "OLBUK", Path: "TF"}, {Fix: "MABGA", Path: "TF"}, {Fix: "UGPED", Path: "TF"},
			}},
		},
	}
}

// queenstown is the field, ICAO's phraseology and its published sectors.
type queenstown struct {
	route      string
	procedures []contract.Procedure
	country    string
	visual     bool
	turns      []judgementStub
	checkIn    map[string]string
	terrain    contract.Terrain
}

func (q *queenstown) working(t *testing.T) *scenario.Harness {
	t.Helper()
	if q.procedures == nil {
		q.procedures = []contract.Procedure{rnav23("Y"), rnav23("Z"), ubda6b()}
	}
	if q.country == "" {
		q.country = "New Zealand"
	}
	field := contract.Airport{
		ICAO: "NZQN", Name: "Queenstown", City: "Queenstown", Country: q.country, LatitudeDeg: -45.021236, LongitudeDeg: 168.739247,
		ElevationFt: 1171, TransitionAltitudeFt: 13000, MagneticVariationDeg: 24, MagneticVariationKnown: true, Procedures: q.procedures,
		SafeAltitudes: []contract.SafeAltitude{
			{CentreLatitudeDeg: -45.021236, CentreLongitudeDeg: 168.739247, Magnetic: true,
				Sectors: []contract.SafeSector{{FromBearingDeg: 180, RadiusNM: 25, AltitudeFt: 11400}}},
			{CentreLatitudeDeg: -44.984113889, CentreLongitudeDeg: 168.782647222, Magnetic: true,
				Sectors: []contract.SafeSector{{FromBearingDeg: 180, RadiusNM: 25, AltitudeFt: 9800}, {FromBearingDeg: 90, RadiusNM: 25, AltitudeFt: 11400}}},
		},
	}
	weather := contract.Observation{Station: "NZQN", ObservedAt: observedAt, VisibilityMeters: 3000,
		Clouds: []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 700}}}
	if q.visual {
		weather.VisibilityMeters, weather.Clouds = 10000, nil
	}
	h, err := scenario.New(approach.New(approach.Dependencies{
		Terrain: q.terrain,
		Model:   &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95, Slots: q.checkIn}}, q.turns...), readback: readBackCorrectly()},
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "NZQN"), nil
		}),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{{ID: "NZQN_TWR", Facility: "NZQN", Role: contract.RoleTower, FrequencyHz: towerChannel}}, nil
		}),
		Weather: contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) { return weather, true, nil }),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "NZQN", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
				{Ident: "05", LatitudeDeg: -45.02, LongitudeDeg: 168.7356889}, {Ident: "23", LatitudeDeg: -45.0165444, LongitudeDeg: 168.7577278},
			}}}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "23"}, true, nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: "NZQN", Route: q.route}, true, nil
		}),
		// No runway is in any file of fixes.
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			at, found := queenstownFixes[strings.ToUpper(ident)]
			return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, found, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "NZQN_APP", Facility: "NZQN", Name: "QUEENSTOWN APPROACH", FrequencyHz: approachChannel})
	return h.Tune(approachChannel)
}

func flyingAt(at geo.Point, track, altitudeFt float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, HeadingDeg: track, GroundTrackDeg: track,
		GroundTrackKnown: true, AltitudeFtMSL: altitudeFt, GroundspeedKts: 250, AircraftType: "A319",
	}}
}

// between is part of the way from one fix to the next, flying toward it.
func between(from, to string, part, altitudeFt float64) contract.WorldView {
	a, b := queenstownFixes[from], queenstownFixes[to]
	at := geo.At(a.LatitudeDeg+(b.LatitudeDeg-a.LatitudeDeg)*part, a.LongitudeDeg+(b.LongitudeDeg-a.LongitudeDeg)*part)
	return flyingAt(at, a.BearingTo(b), altitudeFt)
}

func (q *queenstown) identified(t *testing.T, world contract.WorldView) (*scenario.Harness, string) {
	t.Helper()
	h := q.working(t).World(world)
	result, err := h.Pilot(context.Background(), "queenstown approach, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.NoError(t, h.Played(context.Background()))
	return h, result.Transmission.Text
}

// acknowledged is the last instruction read back.
func acknowledged(t *testing.T, h *scenario.Harness) {
	t.Helper()
	key, owed := h.ReadbackKey(context.Background())
	require.True(t, owed)
	_, err := h.Press(context.Background(), key)
	require.NoError(t, err)
}

const anz115Route = "LEVR2P KAPAI Y320 DOVOT UBDA6B"

var zuluAsked = judgementStub{Intent: "approach_request", Confidence: 0.95,
	Slots: map[string]string{"approach": "rnav", "letter": "Z", "runway": "23"}}

// ANZ115's first two calls, where it made them. It was told to expect the
// Yankee, brought down to a sector altitude forty-nine miles out off the levels
// its arrival publishes, and answered "RNAV Zulu" with a heading for the Yankee.
func TestAnArrivalIntoQueenstownFliesThePublishedPath(t *testing.T) {
	ctx := context.Background()
	h, said := (&queenstown{route: anz115Route, turns: []judgementStub{zuluAsked}}).
		identified(t, flyingAt(geo.At(-44.2090, 168.889), 216.6, 30360))
	assert.Contains(t, said, "Descend via STAR to one one thousand four hundred feet")
	assert.Contains(t, said, "Expect RNAV Zulu runway two three approach")
	assert.NotContains(t, said, "xpedite")
	acknowledged(t, h)

	cleared, err := h.World(flyingAt(geo.At(-44.26, 168.835), 216.6, 29200)).Pilot(ctx, "RNAV Zulu approach runway 23, please")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, "TEST123, at UGPED, cleared RNAV Zulu runway two three approach.", cleared.Transmission.Text)
	state := approachState(t, h)
	assert.Equal(t, "R23-Z", state.Approach.Ident)
	assert.Equal(t, []contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "R23-Z", Runway: "23", Fix: "UGPED"}},
		cleared.Transmission.Elements)
	assert.Nil(t, state.Vectoring)
}

// Nobody asks: it is cleared inside the terminal area, and never vectored.
func TestTheClearanceFromTheArrivalIsGivenUnasked(t *testing.T) {
	h, _ := (&queenstown{route: anz115Route}).identified(t, between("DOVOT", "UBDAM", 0.3, 30000))
	acknowledged(t, h)
	h.Advance(time.Minute)
	text, _ := observed(t, h, between("DOVOT", "UBDAM", 0.8, 24000))
	assert.Empty(t, text, "still on its arrival, outside the terminal area")
	text, _ = observed(t, h.Advance(time.Minute), between("UBDAM", "LADIP", 0.4, 19000))
	assert.Equal(t, "TEST123, at UGPED, cleared RNAV Zulu runway two three approach.", text)
}

// The FAA's words name the arrival, and its levels are kept.
func TestAnAmericanConnectionDescendsViaTheArrival(t *testing.T) {
	_, said := (&queenstown{route: anz115Route, country: "USA United States"}).identified(t, between("DOVOT", "UBDAM", 0.3, 30000))
	assert.Contains(t, said, "Descend via the UBDA6B arrival, except after LADIP maintain one one thousand four hundred")
}

// 4-8-1: the clearance is three miles before the fix. Past that it is not given
// from the arrival.
func TestTheConnectionIsClearedThreeMilesBefore(t *testing.T) {
	h, _ := (&queenstown{route: anz115Route}).identified(t, between("MABGA", "UGPED", 0.4, 11400))
	text, _ := observed(t, h.Advance(time.Minute), between("MABGA", "UGPED", 0.5, 11400))
	assert.NotContains(t, text, "at UGPED, cleared")
}

// Another arrival three miles ahead on the same path holds the clearance.
func TestTheConnectionWaitsForTheArrivalAhead(t *testing.T) {
	h, _ := (&queenstown{route: anz115Route}).identified(t, between("UBDAM", "LADIP", 0.2, 11400))
	ahead := between("UBDAM", "LADIP", 0.5, 11000).Ownship
	track := contract.Track{ID: "ahead", FlightID: "ai:JST1", Callsign: "JST1", AircraftType: "A320", Class: contract.TrackParticipant,
		LatitudeDeg: ahead.LatitudeDeg, LongitudeDeg: ahead.LongitudeDeg, AltitudeFtMSL: 9000,
		GroundTrackDeg: ahead.HeadingDeg, GroundspeedKts: 250, Motion: contract.MotionMoving}
	text, _ := observed(t, h.Advance(time.Minute), with(between("UBDAM", "LADIP", 0.2, 11400), track))
	assert.NotContains(t, text, "cleared RNAV")
	text, _ = observed(t, h.Advance(time.Minute), between("UBDAM", "LADIP", 0.3, 11400))
	assert.Contains(t, text, "at UGPED, cleared RNAV Zulu")
}

// On no arrival: direct to a starting fix where the turn there is ninety
// degrees or less, and a heading to where it will be where it is not. The
// heading is never below the highest sector, 11,400, though the aircraft is in
// the 9,800 one.
func TestWithNoArrivalItIsTakenToAStartingFix(t *testing.T) {
	ugped := queenstownFixes["UGPED"]
	west := ugped.Ahead(273, 14, time.Hour)
	h, _ := (&queenstown{}).identified(t, flyingAt(west, 93, 11400))
	text, _ := observed(t, h.Advance(time.Minute), flyingAt(west, 93, 11400))
	assert.Contains(t, text, "cleared direct UGPED, cross UGPED at or above one one thousand four hundred, cleared RNAV Zulu runway two three approach")

	south := geo.At(-45.25, 168.80)
	h, _ = (&queenstown{}).identified(t, flyingAt(south, 0, 14000))
	if _, owed := h.ReadbackKey(context.Background()); owed {
		acknowledged(t, h)
	}
	world := flyingAt(south, 0, 14000)
	text, _ = observed(t, h.Advance(time.Minute), world)
	assert.Contains(t, text, "vectors RNAV Zulu runway two three approach")
	assert.NotContains(t, text, "nine thousand eight hundred")
	state := approachState(t, h)
	require.NotNil(t, state.Vectoring)
	assert.Equal(t, 11400, state.Assigned.AltitudeFt)
	require.NoError(t, h.Played(context.Background()))

	// Flown as given, it is cleared direct, and is told nothing else on the way.
	at, altitude := south, 14000.0
	for range 40 {
		if approachState(t, h).Approach != nil {
			break
		}
		if _, owed := h.ReadbackKey(context.Background()); owed {
			acknowledged(t, h)
		}
		heading := approachState(t, h).Assigned.HeadingTrueDeg
		at, altitude = at.Ahead(heading, 250, 30*time.Second), max(altitude-700, 11400)
		text, said := observed(t, h.Advance(30*time.Second), flyingAt(at, heading, altitude))
		if said != nil {
			require.NoError(t, h.Played(context.Background()))
			assert.NotContains(t, text, "until established")
		}
	}
	require.NotNil(t, approachState(t, h).Approach, "never cleared")
	assert.True(t, approachState(t, h).Approach.Curved)
}

// onTheZulu is cleared for the approach, read back, somewhere along it.
func onTheZulu(t *testing.T, world contract.WorldView, next ...judgementStub) *scenario.Harness {
	t.Helper()
	h, _ := (&queenstown{route: anz115Route, turns: next}).identified(t, between("UBDAM", "LADIP", 0.4, 11400))
	text, _ := observed(t, h.Advance(time.Minute), between("UBDAM", "LADIP", 0.5, 11400))
	require.Contains(t, text, "cleared RNAV Zulu")
	require.NoError(t, h.Played(context.Background()))
	acknowledged(t, h)
	return h.Advance(5 * time.Minute).World(world)
}

// An aircraft that cut the last turns is still sent to Tower.
func TestAnArrivalOffThePathIsStillSentToTowerCloseIn(t *testing.T) {
	h := onTheZulu(t, contract.WorldView{})
	off := geo.At(-44.955, 168.80)
	text, _ := observed(t, h, flyingAt(off, 215, 4000))
	assert.Contains(t, text, "Tower")
}

// Traffic at the level on the way down holds a clearance that carries one.
func TestTheClearanceWithALevelWaitsForTraffic(t *testing.T) {
	h, _ := (&queenstown{route: anz115Route}).identified(t, between("UBDAM", "LADIP", 0.3, 11400))
	high := between("UBDAM", "LADIP", 0.4, 16000)
	own := high.Ownship
	// Alongside, not on the path, at the level wanted.
	ownPosition := own.Position()
	beside := ownPosition.Ahead(own.HeadingDeg+90, 2.5, time.Hour)
	track := contract.Track{ID: "abeam", FlightID: "ai:JST1", Callsign: "JST1", AircraftType: "A320", Class: contract.TrackParticipant,
		LatitudeDeg: beside.LatitudeDeg, LongitudeDeg: beside.LongitudeDeg, AltitudeFtMSL: 11400,
		GroundTrackDeg: own.HeadingDeg, GroundspeedKts: 250, Motion: contract.MotionMoving}
	text, _ := observed(t, h.Advance(time.Minute), with(high, track))
	assert.NotContains(t, text, "cleared RNAV")
	text, _ = observed(t, h.Advance(time.Minute), high)
	assert.Contains(t, text, "cleared RNAV Zulu")
}

// Seven miles from the field and thirty to fly is not Tower's yet.
func TestTowerIsNamedTenMilesBeforeTheRunwayAlongTheApproach(t *testing.T) {
	h := onTheZulu(t, contract.WorldView{})
	text, _ := observed(t, h, between("UGPED", "OSOPU", 0.1, 10000))
	assert.NotContains(t, text, "Tower")
	text, _ = observed(t, h, between("APEXA", "LARAV", 0.5, 3900))
	assert.Contains(t, text, "Tower")
}

// Off the approach it stays on the published missed approach, and is given
// nothing else until it is above the highest sector.
func TestAMissedApproachBetweenMountainsIsThePublishedOne(t *testing.T) {
	h := onTheZulu(t, flyingAt(geo.At(-45.03, 168.72), 234, 2000), judgementStub{Intent: "missed_approach", Confidence: 0.95})
	result, err := h.Pilot(context.Background(), "going around")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, fly the published missed approach, climb to one one thousand four hundred feet, "+
		"expect RNAV Zulu runway two three approach.", result.Transmission.Text)
	require.NoError(t, h.Played(context.Background()))
	acknowledged(t, h)

	south := geo.At(-45.25, 168.80)
	text, _ := observed(t, h.Advance(3*time.Minute), flyingAt(south, 182, 8000))
	assert.Empty(t, text)
	text, _ = observed(t, h.Advance(2*time.Minute), flyingAt(south, 182, 11400))
	assert.Contains(t, text, "vectors RNAV Zulu runway two three approach")
}

// The letter asked for is the one given, said or pressed, and one that is not
// published is refused with the ones that are.
func TestTheApproachNamedIsTheOneGiven(t *testing.T) {
	ctx := context.Background()
	world := between("UBDAM", "LADIP", 0.2, 11400)
	yankee := judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "rnav", "letter": "Yankee"}}
	h, _ := (&queenstown{route: anz115Route, turns: []judgementStub{yankee}}).identified(t, world)
	result, err := h.Pilot(ctx, "request RNAV yankee")
	require.NoError(t, err)
	assert.Contains(t, result.Transmission.Text, "cleared RNAV Yankee runway two three approach")

	h, _ = (&queenstown{route: anz115Route}).identified(t, world)
	result, err = h.Press(ctx, "approach:R23-Y:23")
	require.NoError(t, err)
	assert.Contains(t, result.Transmission.Text, "cleared RNAV Yankee runway two three approach")

	xray := judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "rnav", "letter": "X"}}
	h, _ = (&queenstown{route: anz115Route, turns: []judgementStub{xray}}).identified(t, world)
	result, err = h.Pilot(ctx, "request RNAV x-ray")
	require.NoError(t, err)
	assert.Equal(t, "TEST123, unable RNAV X-ray runway two three, RNAV Yankee and RNAV Zulu approaches available.", result.Transmission.Text)
}

// A pilot not approved for it is offered the visual in weather for it, and
// asked what they intend where there is nothing else.
func TestAPilotNotAuthorisedIsOfferedSomethingElse(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		visual bool
		want   string
	}{
		"visual conditions": {true, "TEST123, expect visual approach runway two three. Report Queenstown in sight."},
		"below them":        {false, "TEST123, unable, no other approach to runway two three, say intentions."},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := (&queenstown{route: anz115Route, visual: tc.visual}).identified(t, between("UBDAM", "LADIP", 0.2, 11400))
			result, err := h.Press(ctx, "not_authorised")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, tc.want, result.Transmission.Text)
			text, _ := observed(t, h.Advance(time.Minute), between("UBDAM", "LADIP", 0.4, 11400))
			assert.NotContains(t, text, "RNAV")
		})
	}
}

// With a straight-in approach to the same runway, nothing here applies: it is
// the one expected, and it is vectored to.
func TestARunwayWithAStraightApproachIsVectoredTo(t *testing.T) {
	ils := contract.Procedure{Kind: contract.ProcedureApproach, Ident: "I23", Approach: contract.ApproachILS, Runways: []string{"23"},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			atOrAbove("LARAV", "IF", 3300, contract.FixFinalApproach), {Fix: "RW23", Path: "CF", CourseDeg: 234, AltitudeFt: 1221}}}}}
	h, said := (&queenstown{procedures: []contract.Procedure{rnav23("Y"), rnav23("Z"), ils}}).identified(t, flyingAt(geo.At(-45.25, 168.80), 0, 11400))
	assert.Contains(t, said, "Expect ILS runway two three approach")
	text, _ := observed(t, h.Advance(time.Minute), flyingAt(geo.At(-45.25, 168.80), 0, 11400))
	assert.Contains(t, text, "vectors ILS runway two three approach")
}

// "Unable RNP" where the approach in play needs no authorisation changes
// nothing that was given.
func TestDecliningAnAuthorisationNobodyNeedsCancelsNothing(t *testing.T) {
	ils := contract.Procedure{Kind: contract.ProcedureApproach, Ident: "I23", Approach: contract.ApproachILS, Runways: []string{"23"},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			atOrAbove("LARAV", "IF", 3300, contract.FixFinalApproach), {Fix: "RW23", Path: "CF", CourseDeg: 234, AltitudeFt: 1221}}}}}
	unable := judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"not_authorised": "yes"}}
	south := flyingAt(geo.At(-45.25, 168.80), 0, 11400)
	h, _ := (&queenstown{procedures: []contract.Procedure{rnav23("Z"), ils}, turns: []judgementStub{unable}}).identified(t, south)
	text, _ := observed(t, h.Advance(time.Minute), south)
	require.Contains(t, text, "vectors ILS")
	require.NoError(t, h.Played(context.Background()))
	acknowledged(t, h)
	_, err := h.Pilot(context.Background(), "unable RNP")
	require.NoError(t, err)
	state := approachState(t, h)
	assert.False(t, state.Unauthorised)
	assert.True(t, state.Vectoring != nil || state.Approach != nil)
}

// An approach that begins with a turn, and no arrival to it: the pilot is told
// once, and nobody is vectored into the turn.
func TestARunwayNothingLeadsOntoIsSaidOnce(t *testing.T) {
	turning := rnav23("Z")
	turning.Transitions = []string{"UGPED"}
	turning.Segments = turning.Segments[1:]
	turning.Segments[0].Legs[1].Path = "RF"
	south := flyingAt(geo.At(-45.25, 168.80), 0, 11400)
	h, _ := (&queenstown{procedures: []contract.Procedure{turning}}).identified(t, south)
	text, _ := observed(t, h.Advance(time.Minute), south)
	assert.Equal(t, "TEST123, unable, no other approach to runway two three, say intentions.", text)
	require.NoError(t, h.Played(context.Background()))
	text, _ = observed(t, h.Advance(time.Minute), south)
	assert.Empty(t, text)
}

// The letter of the ATIS is not the letter of an approach.
func TestTheInformationLetterAsksForNoApproach(t *testing.T) {
	for want, slots := range map[string]map[string]string{
		"Expect RNAV Zulu":   {"letter": "Y"},
		"Expect RNAV Yankee": {"letter": "Y", "approach": "rnav"},
	} {
		_, said := (&queenstown{route: anz115Route, checkIn: slots}).identified(t, between("DOVOT", "UBDAM", 0.3, 30000))
		assert.Contains(t, said, want)
	}
}
