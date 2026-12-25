package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// The departure procedure, the third item of a clearance (4-2-1 c).
//
// A procedure ending in a radar vector segment takes an assigned altitude
// (4-3-2 e.5). One without a vector segment publishes its own climb and takes
// "climb via SID" (4-3-2 e.4).

// departing is a field with published departures and a runway in use.
func departing(t *testing.T, runway string, procedures []contract.Procedure) (contract.Airports, contract.Configuration) {
	return departingUnder(t, "CAN Canada", runway, procedures)
}

func departingUnder(t *testing.T, country, runway string, procedures []contract.Procedure) (contract.Airports, contract.Configuration) {
	t.Helper()
	airport := contract.Airport{
		ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl", Country: country,
		LatitudeDeg: 43.68, LongitudeDeg: -79.63, ElevationFt: 569,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
		Procedures: procedures,
	}
	fields := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if strings.EqualFold(strings.TrimSpace(icao), "CYYZ") {
			return airport, true, nil
		}
		if strings.EqualFold(strings.TrimSpace(icao), "CYUL") {
			return contract.Airport{ICAO: "CYUL", Name: "Montreal Trudeau Intl"}, true, nil
		}
		return contract.Airport{}, false, nil
	})
	inUse := contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
		if runway == "" || !strings.EqualFold(icao, "CYYZ") {
			return contract.RunwayInUse{}, false, nil
		}
		return contract.RunwayInUse{Runway: runway, Flow: "SW Flow"}, true, nil
	})
	return fields, inUse
}

func vectored(ident string, runways, transitions []string) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: ident, Runways: runways,
		Transitions: transitions, RadarVectored: true, ClimbToFt: 1000,
	}
}

// clearedOut issues one clearance at Toronto with the given procedures and
// runway in use, and hands back what was said.
func clearedOut(t *testing.T, runway string, procedures []contract.Procedure, plan contract.FlightPlan) (string, delivery.Clearance) {
	return clearedOutUnder(t, "CAN Canada", runway, procedures, plan)
}

func clearedOutUnder(t *testing.T, country, runway string, procedures []contract.Procedure, plan contract.FlightPlan) (string, delivery.Clearance) {
	t.Helper()
	fields, inUse := departingUnder(t, country, runway, procedures)
	plans := nothingFiled()
	if plan.Destination != "" {
		plans = filed(plan)
	}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: stations(), Plans: plans, Field: inUse,
	})
	return issuedClearance(t, h, "delivery, test one two three, IFR to CYUL, flight level two niner zero")
}

// One published departure serving the runway in use is the one they leave on.
func TestTheClearanceNamesTheDepartureProcedure(t *testing.T) {
	text, clearance := clearedOut(t, "05",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, []string{"ANCOL"})},
		contract.FlightPlan{})

	assert.Equal(t, "ANCOL5", clearance.Departure)
	assert.Contains(t, text, "cleared to Montreal Trudeau Intl airport, ANCOL five departure",
		"the procedure is the third element, between the limit and the route")
}

// A Canadian vector SID carries an assigned altitude. Naming a SID normally
// assigns the altitude published on it, but a procedure ending in a radar
// vector segment (a VM leg) publishes none, so without one the aircraft would
// be cleared to no altitude at all.
func TestACanadianVectorSIDCarriesTheAltitudeTheProcedureDoesNot(t *testing.T) {
	text, clearance := clearedOut(t, "05",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.False(t, clearance.PublishedClimb,
		"a procedure that ends in vectors has no published climb to carry")
	assert.Equal(t, 29000, clearance.AltitudeFt)
	assert.Contains(t, text, "climb and maintain flight level two niner zero",
		"4-3-2 e.5 issues a vector SID with an altitude")
	assert.NotContains(t, text, "climb via SID")
	assert.Contains(t, text, "ANCOL five departure")
}

// An FAA vector SID takes an explicit maintain altitude. The wording depends on
// the country, not on the CIFP record alone.
func TestAnFAAVectoredDepartureCarriesTheAssignedAltitude(t *testing.T) {
	text, clearance := clearedOutUnder(t, "USA United States", "05",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.False(t, clearance.PublishedClimb)
	assert.Contains(t, text, "climb and maintain flight level two niner zero")
}

// 3-9-3 a.1 requires the departure frequency and permits omitting it only where
// an assigned SID publishes it. Including it is never wrong, so it is given
// whenever the field has a single departure position, SID or no SID.
func TestAFieldWithOneDeparturePositionIsNamedEvenWithASID(t *testing.T) {
	fields, inUse := departing(t, "05", []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, nil),
	})
	oneSector := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: "CYYZ_DEP", Facility: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		}, nil
	})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: oneSector, Plans: nothingFiled(), Field: inUse,
	})

	text, clearance := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	assert.Equal(t, "ANCOL5", clearance.Departure)
	assert.Equal(t, departureChannel, clearance.DepartureFrequencyHz)
	assert.Contains(t, text, "departure frequency one two eight point one seven five")
}

// Toronto works two departure sectors and nothing in the data chooses between
// them, so the assigned SID is what carries the frequency (3-9-3 a.1).
func TestAssigningADepartureExcusesTheFrequencyThisFieldCannotChoose(t *testing.T) {
	text, clearance := clearedOut(t, "05",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.Zero(t, clearance.DepartureFrequencyHz)
	assert.NotContains(t, text, "departure frequency")
	assert.Contains(t, text, "squawk", "everything else in the clearance still goes out")
}

// A procedure with published crossing restrictions and no vector segment is
// issued with "climb via SID" (4-3-2 e.4). Saying "maintain" would cancel the
// restrictions it publishes (e.5 note 2).
func TestAClimbViaProcedureIsAssignedWithItsOwnSentence(t *testing.T) {
	climbVia := contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PILOT4", Runways: []string{"05"},
	}
	text, clearance := clearedOutUnder(t, "USA United States", "05",
		[]contract.Procedure{climbVia}, contract.FlightPlan{})

	assert.Equal(t, "PILOT4", clearance.Departure)
	assert.True(t, clearance.ClimbVia)
	assert.Contains(t, text, "PILOT four departure, climb via SID")
	assert.NotContains(t, text, "climb and maintain",
		"assigning an altitude over a climb-via procedure cancels its restrictions")
	assert.Empty(t, clearance.DepartureNone)
}

// Under climb-via the requested level is not assigned. The pilot is told when
// to expect it, which is also when they may climb to it if the radio fails.
func TestClimbViaTellsThePilotWhenToExpectTheirLevel(t *testing.T) {
	climbVia := contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PILOT4", Runways: []string{"05"},
	}
	text, clearance := clearedOutUnder(t, "USA United States", "05",
		[]contract.Procedure{climbVia}, contract.FlightPlan{})

	assert.Contains(t, text,
		"expect flight level two niner zero one zero minutes after departure")
	assert.Equal(t, 29000, clearance.AltitudeFt,
		"the level is still recorded; it is what they expect rather than what they have")
}

// Climb-via assigns no altitude, so a readback that names none is complete.
func TestAClimbViaReadbackNeedsNoAltitude(t *testing.T) {
	climbVia := contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PILOT4", Runways: []string{"05"},
	}
	fields, inUse := departingUnder(t, "USA United States", "05", []contract.Procedure{climbVia})
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"},
	}}}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: fields, Stations: stations(),
		Plans: nothingFiled(), Field: inUse,
	})
	_, clearance := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	require.True(t, clearance.ClimbVia)

	model.turns = append(model.turns, judgementStub{
		Intent: "readback", Confidence: 0.95,
		Slots: map[string]string{"squawk": clearance.Squawk},
	})
	result, err := h.Pilot(context.Background(), "climb via SID, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "readback correct")
}

// When several procedures serve the runway, the filed route decides, not their
// order in the data.
func TestSeveralDeparturesAreResolvedByTheFiledRoute(t *testing.T) {
	procedures := []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, []string{"ANCOL"}),
		vectored("DEDKI5", []string{"05"}, []string{"DEDKI"}),
	}

	text, clearance := clearedOut(t, "05", procedures,
		contract.FlightPlan{Destination: "CYUL", Route: "DEDKI5 DEDKI Q903 IQLAD"})
	assert.Equal(t, "DEDKI5", clearance.Departure)
	assert.Equal(t, "DEDKI", clearance.DepartureTransition)
	assert.Contains(t, text, "DEDKI five departure, DEDKI transition")
}

// Two departures can publish the same transition, as Toronto's DEDKI and BOMET
// do with MIGLO, so the SID named at the front of the filed route decides.
func TestTheFiledSIDWinsWhenSeveralDeparturesShareATransition(t *testing.T) {
	procedures := []contract.Procedure{
		vectored("BOMET8", []string{"15R"}, []string{"MIGLO"}),
		vectored("DEDKI5", []string{"15R"}, []string{"MIGLO"}),
	}

	text, clearance := clearedOut(t, "15R", procedures,
		contract.FlightPlan{Destination: "CYUL", Route: "DEDKI5 MIGLO HABBS7"})
	assert.Equal(t, "DEDKI5", clearance.Departure)
	assert.Equal(t, "MIGLO", clearance.DepartureTransition)
	assert.Contains(t, text, "DEDKI five departure, MIGLO transition")
}

// Crosses the parser and the selector: the CIFP publishes both procedures as
// RW15B with a MIGLO transition, the runway in use is 15R, and the filed route
// starts with DEDKI5.
func TestTheLiveTorontoRouteGetsItsFiledSID(t *testing.T) {
	procedures := navdata.ParseProcedures(`SID:010,4,BOMET8,RW15B, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,1470,    ,+,01000,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:010,6,BOMET8,MIGLO,BOMET,CY,E,A,E   , ,   ,IF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:010,4,DEDKI5,RW15B, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,1470,    ,+,01000,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:020,4,DEDKI5,RW15B, , , , ,    , ,   ,VM, , , , , ,      ,    ,    ,1470,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:010,6,DEDKI5,MIGLO,DEDKI,CY,E,A,E   , ,   ,IF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,18000, ,   ,    ,   , , , , , , , , ;`)

	text, clearance := clearedOut(t, "15R", procedures,
		contract.FlightPlan{Destination: "CYUL", Route: "DEDKI5 MIGLO HABBS7"})
	assert.Equal(t, "DEDKI5", clearance.Departure)
	assert.Equal(t, "MIGLO", clearance.DepartureTransition)
	assert.False(t, clearance.PublishedClimb,
		"DEDKI5's second leg is a VM: the procedure hands over rather than publishing a climb")
	assert.Contains(t, text, "DEDKI five departure, MIGLO transition")
	assert.Contains(t, text, "climb and maintain flight level two niner zero")
}

// A clearance issued before the dataset had a usable procedure can still be
// standing in Redis. Asking again picks up the new procedure instead of
// repeating the old text, and keeps the aircraft's beacon code.
func TestARepeatedRequestPicksUpASIDThatIsNowAvailable(t *testing.T) {
	procedures := []contract.Procedure{
		vectored("BOMET8", []string{"15"}, []string{"MIGLO"}),
		vectored("DEDKI5", []string{"15"}, []string{"MIGLO"}),
	}
	fields := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch strings.ToUpper(strings.TrimSpace(icao)) {
		case "CYYZ":
			return contract.Airport{
				ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl", Country: "CAN Canada",
				LatitudeDeg: 43.68, LongitudeDeg: -79.63, ElevationFt: 569,
				TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
				Procedures: procedures,
			}, true, nil
		case "CYUL":
			return contract.Airport{ICAO: "CYUL", Name: "Montreal Trudeau Intl"}, true, nil
		default:
			return contract.Airport{}, false, nil
		}
	})
	inUse := contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "15R"}, true, nil
	})
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"},
	}}}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: fields, Stations: stations(), Field: inUse,
		Plans: filed(contract.FlightPlan{
			Origin: "CYYZ", Destination: "CYUL", CruiseAltitudeFt: 29000,
			Route: "DEDKI5 MIGLO HABBS7",
		}),
	})
	_, old := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	require.Empty(t, old.Departure)

	procedures = []contract.Procedure{
		vectored("BOMET8", []string{"15R"}, []string{"MIGLO"}),
		vectored("DEDKI5", []string{"15R"}, []string{"MIGLO"}),
	}
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"},
	})
	text, amended := issuedClearance(t, h, "request clearance again")

	assert.True(t, amended.Amended)
	assert.Equal(t, "DEDKI5", amended.Departure)
	assert.Equal(t, "MIGLO", amended.DepartureTransition)
	assert.Equal(t, old.Squawk, amended.Squawk)
	assert.Contains(t, text, "amended clearance")
}

// With nothing to choose between several, none is assigned. 4-3-2 c.4(a) allows
// the filed route where no SID is established for it.
func TestSeveralDeparturesWithNothingToChooseBetweenThemAssignsNone(t *testing.T) {
	procedures := []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, []string{"ANCOL"}),
		vectored("DEDKI5", []string{"05"}, []string{"DEDKI"}),
	}

	text, clearance := clearedOut(t, "05", procedures, contract.FlightPlan{})
	assert.Empty(t, clearance.Departure)
	assert.Equal(t, "no_departure_procedure_matches_the_route", clearance.DepartureNone)
	assert.NotContains(t, text, "as filed",
		"nothing was filed, so there is no route to defer to")
	assert.Equal(t, "nothing_filed", clearance.RouteNone)
}

// A procedure serves a runway, so a field with no runway in use assigns none.
func TestWithNoRunwayInUseNoDepartureIsAssigned(t *testing.T) {
	_, clearance := clearedOut(t, "",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.Empty(t, clearance.Departure)
	assert.Equal(t, "no_runway_in_use", clearance.DepartureNone)
}

// A procedure published for another runway is not this aircraft's.
func TestADepartureForAnotherRunwayIsNotAssigned(t *testing.T) {
	_, clearance := clearedOut(t, "23",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.Empty(t, clearance.Departure)
	assert.Equal(t, "no_departure_procedure_for_23", clearance.DepartureNone)
}

// Without the runway-in-use port there is no runway to serve, and the clearance
// goes out without a procedure rather than not at all.
func TestWithoutTheConfigurationPortTheClearanceIsStillIssued(t *testing.T) {
	fields, _ := departing(t, "05",
		[]contract.Procedure{vectored("ANCOL5", []string{"05"}, nil)})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: stations(), Plans: nothingFiled(),
	})

	text, clearance := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	assert.Empty(t, clearance.Departure)
	assert.Equal(t, "no_runway_configuration_source", clearance.DepartureNone)
	assert.Contains(t, text, "cleared to Montreal Trudeau Intl airport")
}

// The procedure's name is said the way a controller says it, not as it is
// spelled.
func TestTheProcedureNameIsSpokenRatherThanSpelled(t *testing.T) {
	text, _ := clearedOut(t, "05",
		[]contract.Procedure{vectored("BOMET8", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.Contains(t, text, "BOMET eight departure")
	require.NotContains(t, text, "BOMET8")
}

// Ottawa's published departure is a vector SID: a VA leg to 780 feet, then a
// VM. The 780 is where the first leg ends, not a top altitude, so the clearance
// still has to assign a level.
func TestTheOttawaVectorDepartureStillClearsTheAircraftToALevel(t *testing.T) {
	procedures := navdata.ParseProcedures(
		`SID:010,1,CYOW4,RW05, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,0710,    ,+,00780,     ,18000, ,   ,    ,   , , , ;
SID:020,1,CYOW4,RW05, , , , , E  , ,   ,VM, , , , , ,      ,    ,    ,0710,    , ,     ,     ,     , ,   ,    ,   , , , ;`)
	require.Len(t, procedures, 1)
	require.True(t, procedures[0].RadarVectored)
	require.Equal(t, 780, procedures[0].ClimbToFt)

	text, clearance := clearedOut(t, "05", procedures, contract.FlightPlan{})

	assert.Equal(t, "CYOW4", clearance.Departure)
	assert.False(t, clearance.PublishedClimb)
	assert.Contains(t, text, "CYOW four departure")
	assert.Contains(t, text, "climb and maintain flight level two niner zero",
		"a pilot never departs cleared to no altitude at all")
	assert.NotContains(t, text, "seven hundred eighty",
		"the first leg's turn altitude is not an assignment")
}

// A country with no national profile is worked to ICAO, where the SID is flown
// to a level this position assigns and the filed level is expected after it.
func TestAnICAOClimbViaClearanceAssignsALevel(t *testing.T) {
	climbVia := contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PILOT4", Runways: []string{"05"},
	}
	text, clearance := clearedOutUnder(t, "JPN Japan", "05",
		[]contract.Procedure{climbVia}, contract.FlightPlan{})

	assert.True(t, clearance.ClimbViaTo)
	assert.False(t, clearance.ClimbVia, "ICAO climb-via assigns a level; FAA's does not")
	assert.False(t, clearance.PublishedClimb, "the SID does not carry the climb here")
	assert.Contains(t, text, "PILOT four departure")
	assert.Contains(t, text, "climb via SID to ")
	assert.Positive(t, clearance.InitialFt)
}

// A vector SID under ICAO is cleared to an assigned level, and a higher
// requested level is expected after departure. The words are Doc 4444's "climb
// to", not the FAA's "climb and maintain".
func TestAnICAOVectoredDepartureClimbsAndExpects(t *testing.T) {
	text, clearance := clearedOutUnder(t, "JPN Japan", "05",
		[]contract.Procedure{vectored("PILOT4", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.False(t, clearance.PublishedClimb)
	assert.Contains(t, text, "climb to ")
	assert.NotContains(t, text, "climb and maintain")
	if clearance.InitialFt > 0 && clearance.AltitudeFt > clearance.InitialFt {
		assert.Contains(t, text, "minutes after departure")
	}
}

// The UK says a flight level with no "to" before it, because "to" sounds like
// "two" (CAP 413). The standard is recorded on the clearance so that repeating
// it later uses the same words.
func TestAUKClearanceClimbsWithNoToBeforeAFlightLevel(t *testing.T) {
	text, clearance := clearedOutUnder(t, "GBR United Kingdom", "05",
		[]contract.Procedure{vectored("PILOT4", []string{"05"}, nil)}, contract.FlightPlan{})

	assert.Equal(t, contract.StandardUK, clearance.Standard)
	assert.Contains(t, text, "climb flight level two niner zero")
	assert.NotContains(t, text, "climb and maintain")
}

// In Canada the SID carries the climb, and no level is spoken.
func TestCanadaStillLetsTheSIDCarryTheClimb(t *testing.T) {
	climbVia := contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PILOT4", Runways: []string{"05"},
	}
	text, clearance := clearedOutUnder(t, "CAN Canada", "05",
		[]contract.Procedure{climbVia}, contract.FlightPlan{})
	assert.True(t, clearance.PublishedClimb)
	assert.NotContains(t, text, "climb via SID to")
}

// Under ICAO a SID with published crossing altitudes is cleared to the highest
// of them, FL170 here, and the filed level is the one to expect.
func TestAnICAOClimbViaIsClearedToItsPublishedTop(t *testing.T) {
	bekla := contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "PILOT4", Runways: []string{"05"},
		Segments: []contract.ProcedureSegment{{
			Kind: contract.SegmentRunway, Transition: "RW05", Runways: []string{"05"},
			Legs: []contract.ProcedureLeg{
				{Path: "VA", AltitudeFt: 500, AltitudeRule: "+"},
				{Path: "DF", Fix: "TT501"},
				{Path: "TF", Fix: "LOCUP", AltitudeFt: 5000, AltitudeRule: "+"},
				{Path: "TF", Fix: "KAMAT", AltitudeFt: 9000, AltitudeRule: "+"},
				{Path: "TF", Fix: "BEKLA", AltitudeFt: 17000, AltitudeRule: "+"},
			},
		}},
	}
	text, clearance := clearedOutUnder(t, "JPN Japan", "05",
		[]contract.Procedure{bekla}, contract.FlightPlan{})

	assert.Equal(t, 17000, clearance.InitialFt)
	assert.Contains(t, text, "climb via SID to one seven thousand",
		"said the field's way: this fixture's transition altitude is eighteen thousand")
	assert.Contains(t, text, "expect flight level two niner zero, one zero minutes after departure")
}

// A field departing both 05 and 06L clears an aircraft that planned 06L on a
// departure off 06L. The filed runway is passed in contract.RunwayQuery.Filed.
func TestAPlannedRunwayInUseIsTheOneClearedOff(t *testing.T) {
	fields, _ := departing(t, "05", nil)
	both := fieldAsking(func(q contract.RunwayQuery) contract.RunwayInUse {
		if contract.NormalizeRunway(q.Runway) == "06L" {
			return contract.RunwayInUse{Runway: "06L", Flow: "NE Flow"}
		}
		return contract.RunwayInUse{Runway: "05", Flow: "NE Flow"}
	})
	airport, _, _ := fields.Airport(context.Background(), "CYYZ")
	airport.Procedures = []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, []string{"ANCOL"}),
		vectored("GOPUP4", []string{"06L"}, []string{"ANCOL"}),
	}
	withSIDs := contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		if strings.EqualFold(icao, "CYYZ") {
			return airport, true, nil
		}
		return fields.Airport(ctx, icao)
	})
	for _, tc := range []struct{ planned, sid string }{{"06L", "GOPUP4"}, {"", "ANCOL5"}, {"24R", "ANCOL5"}} {
		h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
			Model: judging("clearance_request", 0.95,
				map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
			Airports: withSIDs, Stations: stations(), Field: both,
			Plans: filed(contract.FlightPlan{Origin: "CYYZ", Destination: "CYUL", Route: "ANCOL DCT",
				CruiseAltitudeFt: 29000, DepartureRunway: tc.planned}),
		})
		_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYUL, flight level two niner zero")
		assert.Equal(t, tc.sid, clearance.Departure, "planned off %q", tc.planned)
	}
}

// fieldAsking is a field that answers from the query it is asked.
type fieldAsking func(contract.RunwayQuery) contract.RunwayInUse

func (f fieldAsking) InUse(_ context.Context, _ string, q contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	return f(q), true, nil
}
