package cifp_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// DEDKI5 as CYYZ.dat publishes it off 33L and onto the MIGLO transition. A
// vector off it is heading 345 and rejoins at VIVET.
const dedki5 = `SID:010,4,DEDKI5,RW33L, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,3270,    ,+,01100,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:020,4,DEDKI5,RW33L, , , , ,    , ,   ,VM, , , , , ,      ,    ,    ,3450,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:030,4,DEDKI5,RW33L,VIVET,CY,P,C,E   , ,   ,DF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:040,4,DEDKI5,RW33L,DUVAK,CY,P,C,E   , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:050,4,DEDKI5,RW33L,PUTON,CY,P,C,E   , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:060,4,DEDKI5,RW33L,DEDKI,CY,E,A,EE  , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:010,4,DEDKI5,RW05,, , , ,    , ,   ,VA, , , , , ,      ,    ,    ,0570,    ,+,01000,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:020,4,DEDKI5,RW05,, , , ,    , ,   ,VM, , , , , ,      ,    ,    ,0470,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:030,4,DEDKI5,RW05,ALKUT,CY,P,C,E   , ,   ,DF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:040,4,DEDKI5,RW05,DEDKI,CY,E,A,EE  , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:010,6,DEDKI5,MIGLO,DEDKI,CY,E,A,E   , ,   ,IF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:020,6,DEDKI5,MIGLO,SANIN,CY,E,A,E   , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:030,6,DEDKI5,MIGLO,MIGLO,CY,E,A,EE  , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
`

func dedki(t *testing.T) contract.Procedure {
	t.Helper()
	procedures := cifp.Parse(dedki5)
	require.Len(t, procedures, 1)
	return procedures[0]
}

func TestAProcedureCarriesItsLegsInFlyingOrder(t *testing.T) {
	var fixes []string
	procedure := dedki(t)
	for _, leg := range procedure.Path("33L", "MIGLO") {
		fixes = append(fixes, leg.Path+":"+leg.Fix)
	}
	assert.Equal(t, []string{"VA:", "VM:", "DF:VIVET", "TF:DUVAK", "TF:PUTON", "TF:DEDKI",
		"TF:SANIN", "TF:MIGLO"}, fixes, "the joining fix DEDKI is flown once")
}

func TestTheVectorSegmentIsReadOffTheAircraftsOwnRunway(t *testing.T) {
	procedure := dedki(t)

	heading, rejoin, found := procedure.VectorSegment("33L", "MIGLO")
	require.True(t, found)
	assert.Equal(t, 345, heading, "the heading the VM leg publishes, not a course to MIGLO")
	assert.Equal(t, "VIVET", rejoin, "the first fix after the vectors")

	heading, rejoin, found = procedure.VectorSegment("05", "MIGLO")
	require.True(t, found)
	assert.Equal(t, 47, heading)
	assert.Equal(t, "ALKUT", rejoin)
}

func TestALegCarriesItsPublishedAltitude(t *testing.T) {
	procedure := dedki(t)
	first := procedure.Path("33L", "MIGLO")[0]
	assert.Equal(t, 1100, first.AltitudeFt)
	assert.Equal(t, "+", first.AltitudeRule)
	assert.Equal(t, 327, first.CourseDeg)
}

func TestARunwayTheProcedureDoesNotServeHasNoVectorSegment(t *testing.T) {
	procedure := dedki(t)
	_, _, found := procedure.VectorSegment("24R", "MIGLO")
	assert.False(t, found)
}

// The CYYZ ILS 05 as CIFP writes it: the description code marks the final
// approach course fix, the FAF and the missed approach point, and the first
// missed-approach leg, after which every leg is the missed approach.
func TestCIFPMarksTheApproachFixesAndTheMissedApproach(t *testing.T) {
	procedures := cifp.Parse(`APPCH:010,I,I05, ,DULPA,CY,P,C,E  I, ,   ,IF, ,ITX,CY,P,I,      ,2365,0115,    ,    ,J,03000,03000,18000, ,   ,    ,   , , , , , ,0,N,S;
APPCH:020,I,I05, ,KERPU,CY,P,C,E  F, ,   ,CF, ,ITX,CY,P,I,      ,2365,0062,0570,0053,H,03000,02020,     , ,   ,-300,   ,YYZ,CY,D, , ,0,N,S;
APPCH:030,I,I05, ,RW05,CY,P,G,G  M, ,   ,CF, ,ITX,CY,P,I,      ,2365,0019,0570,0043, ,00618,     ,     , ,   ,-300,   , , , , , ,0,N,S;
APPCH:040,I,I05, , , , , ,  M , ,   ,VA, , , , , ,      ,    ,    ,0570,    ,+,01100,     ,     , ,   ,    ,   , , , , , ,0,N,S;
APPCH:050,I,I05, ,AVTEK,CY,P,C,EE H, ,   ,HM, ,YYZ,CY,D, ,      ,0130,0210,0130,0200,+,03000,     ,     ,-,230,    ,   , , , , , ,0,N,S;
`)
	require.Len(t, procedures, 1)
	ils := procedures[0]
	legs := ils.Path("05", "")
	require.Len(t, legs, 3)
	assert.Equal(t, contract.FixFinalApproach, legs[1].Role)
	assert.Equal(t, contract.FixMissedApproachPoint, legs[2].Role)
	assert.Zero(t, legs[0].DescentDeg)
	assert.Equal(t, 3.0, legs[1].DescentDeg)
	assert.Equal(t, 3.0, legs[2].DescentDeg)
	missed := ils.MissedApproach()
	require.Len(t, missed, 2)
	assert.Equal(t, 230, missed[1].SpeedKts)
	assert.Equal(t, "-", missed[1].SpeedRule)
	assert.Equal(t, contract.FixHolding, missed[1].Role)
}

// altered is a published row with one part of it changed, for a value the rows
// kept here do not happen to carry. The change has to be found, so that a test
// cannot pass on the row as it was.
func altered(t *testing.T, row, from, to string) string {
	t.Helper()
	require.Contains(t, row, from)
	return strings.Replace(row, from, to, 1)
}

// Rows of CYOW4 and CAPTL5 as CYOW.dat writes them.
const (
	ottawaClimb  = "SID:010,1,CYOW4,RW07, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,0710,    ,+,00780,     ,18000, ,   ,    ,   , , , , , , , , ;"
	ottawaVector = "SID:020,1,CYOW4,RW04, , , , , E  , ,   ,VM, , , , , ,      ,    ,    ,0390,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;"
	kanikCeiling = "STAR:020,4,CAPTL5,ELSUB,KANIK,CY,E,A,E   , ,   ,TF, , , , , ,      ,    ,    ,    ,    ,-,FL230,     ,     , ,   ,    ,   , , , , , , , , ;"
)

func onlyLeg(t *testing.T, row string) contract.ProcedureLeg {
	t.Helper()
	procedures := cifp.Parse(row)
	require.Len(t, procedures, 1)
	require.Len(t, procedures[0].Segments, 1)
	require.Len(t, procedures[0].Segments[0].Legs, 1)
	return procedures[0].Segments[0].Legs[0]
}

// ARINC numbers a departure's route types outward and an arrival's inward, so
// the same letter is a different part of each. Read the wrong way round, an
// arrival is flown from the runway to the airway.
func TestRouteTypesPutEachProcedureInItsFlyingOrder(t *testing.T) {
	kinds := func(rows ...string) []contract.SegmentKind {
		procedures := cifp.Parse(strings.Join(rows, "\n"))
		require.Len(t, procedures, 1)
		var out []contract.SegmentKind
		for _, segment := range procedures[0].Segments {
			out = append(out, segment.Kind)
		}
		return out
	}
	// The conventional, RNAV and FMS families.
	for _, family := range []string{"123", "456", "FMS"} {
		t.Run(family, func(t *testing.T) {
			sid := func(routeType byte, transition string) string {
				return altered(t, ottawaClimb, ",1,CYOW4,RW07,", ","+string(routeType)+",CYOW4,"+transition+",")
			}
			star := func(routeType byte, transition string) string {
				return altered(t, kanikCeiling, ",4,CAPTL5,ELSUB,", ","+string(routeType)+",CAPTL5,"+transition+",")
			}
			assert.Equal(t,
				[]contract.SegmentKind{contract.SegmentRunway, contract.SegmentCommon, contract.SegmentEnroute},
				kinds(sid(family[0], "RW07"), sid(family[1], " "), sid(family[2], "ELSUB")))
			assert.Equal(t,
				[]contract.SegmentKind{contract.SegmentEnroute, contract.SegmentCommon, contract.SegmentRunway},
				kinds(star(family[0], "ELSUB"), star(family[1], " "), star(family[2], "RW07")))
		})
	}
}

// An engine-out departure is not a way anybody is cleared, so its legs must not
// be flown as though they were the runway's.
func TestAnEngineOutDepartureIsNotARouteOffTheRunway(t *testing.T) {
	engineOut := altered(t, altered(t, ottawaClimb, ",1,CYOW4", ",0,CYOW4"), "0710", "1500")
	procedures := cifp.Parse(engineOut + "\n" + ottawaClimb)
	require.Len(t, procedures, 1)
	require.Len(t, procedures[0].Segments, 1)
	require.Len(t, procedures[0].Segments[0].Legs, 1)
	assert.Equal(t, 71, procedures[0].Segments[0].Legs[0].CourseDeg, "the ordinary departure's")
}

func TestARouteTypeNobodyDefinesNamesTheProcedureAndDrawsNoRoute(t *testing.T) {
	for _, row := range []string{
		altered(t, kanikCeiling, ",4,CAPTL5", ",Z,CAPTL5"),
		altered(t, ottawaClimb, ",1,CYOW4,RW07,", ",Z,CYOW4,ELSUB,"),
	} {
		procedures := cifp.Parse(row)
		require.Len(t, procedures, 1)
		assert.Equal(t, []string{"ELSUB"}, procedures[0].Transitions)
		assert.Empty(t, procedures[0].Segments)
	}
}

// A heading said on the radio is magnetic. One the file gives as true, or that
// is no heading at all, is left unsaid.
func TestOnlyAMagneticCourseIsAHeadingToSay(t *testing.T) {
	for published, want := range map[string]int{
		"0390": 39, "0394": 39, "0395": 40, "3600": 360,
		"039T": 0, "3610": 0, "-390": 0, "0X90": 0, "    ": 0,
	} {
		leg := onlyLeg(t, altered(t, ottawaVector, "0390", published))
		assert.Equal(t, want, leg.CourseDeg, "published as %q", published)
	}
	assert.Equal(t, 39, onlyLeg(t, altered(t, ottawaVector, "0390", "039T")).TrueCourseDeg, "kept to be flown")
	assert.True(t, cifp.PublishesTrue(altered(t, ottawaVector, "0390", "039T")))
	assert.False(t, cifp.PublishesTrue(ottawaVector))
}

func TestARestrictionIsAnAltitudeAndWhichSideOfIt(t *testing.T) {
	for name, test := range map[string]struct {
		published string
		feet      int
		rule      string
	}{
		"a flight level is hundreds of feet": {"-,FL230", 23000, "-"},
		"above":                              {"+,07000", 7000, "+"},
		"between":                            {"B,07000", 7000, "B"},
		"no sign means at":                   {" ,07000", 7000, "@"},
		"none":                               {" ,     ", 0, ""},
		"words are not an altitude":          {"+,UNKNN", 0, ""},
		"nor is half a flight level":         {"+,FL   ", 0, ""},
		"nor is the ground":                  {"+,00000", 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			leg := onlyLeg(t, altered(t, kanikCeiling, "-,FL230", test.published))
			assert.Equal(t, "KANIK", leg.Fix)
			assert.Equal(t, test.feet, leg.AltitudeFt)
			assert.Equal(t, test.rule, leg.AltitudeRule, "a rule with no altitude restricts nothing")
		})
	}
}

func TestASpeedWithNoSignIsTheSpeedToFly(t *testing.T) {
	const blank = "FL230,     ,     , ,   ,"
	leg := onlyLeg(t, altered(t, kanikCeiling, blank, "FL230,     ,     , ,250,"))
	assert.Equal(t, 250, leg.SpeedKts)
	assert.Equal(t, "@", leg.SpeedRule)

	leg = onlyLeg(t, kanikCeiling)
	assert.Zero(t, leg.SpeedKts)
	assert.Empty(t, leg.SpeedRule)
}

// The first altitude a departure reaches is the lowest floor it publishes, in
// whatever order the rows come. A ceiling below that is not a climb.
func TestADepartureClimbsToItsLowestFloor(t *testing.T) {
	higher := altered(t, ottawaClimb, "+,00780", "+,05000")
	ceiling := altered(t, ottawaClimb, "+,00780", "-,00500")

	for _, rows := range [][]string{{higher, ceiling, ottawaClimb}, {ottawaClimb, ceiling, higher}} {
		procedures := cifp.Parse(strings.Join(rows, "\n"))
		require.Len(t, procedures, 1)
		assert.Equal(t, 780, procedures[0].ClimbToFt)
	}

	procedures := cifp.Parse(ceiling)
	require.Len(t, procedures, 1)
	assert.Zero(t, procedures[0].ClimbToFt)
}

// Only a leg that ends when ATC says so is a vector. One that ends at an
// altitude is flown without anybody's help.
func TestADepartureIsVectoredOnlyWhereALegWaitsForATC(t *testing.T) {
	for path, want := range map[string]bool{"VM": true, "FM": true, "VA": false, "VI": false, "VD": false} {
		procedures := cifp.Parse(altered(t, ottawaVector, "VM", path))
		require.Len(t, procedures, 1)
		assert.Equal(t, want, procedures[0].RadarVectored, path)
	}
}

func TestARowCutShortOrWithNoNameIsNoProcedure(t *testing.T) {
	procedures := cifp.Parse(strings.Join([]string{
		"SID:010,1,CYOW5,RW07, , , ,",
		altered(t, ottawaClimb, "CYOW4", "     "),
		ottawaClimb,
	}, "\n"))
	require.Len(t, procedures, 1)
	assert.Equal(t, "CYOW4", procedures[0].Ident)
}

// Los Angeles's GMN7 off 06 and 24, Wattisham's and Menorca's teardrops, and Louisville's SPILR1 leg to a fix, which
// writes a navaid, a bearing and a distance and ends at none of them.
func TestALegCarriesTheDistanceOrRadialItEndsAt(t *testing.T) {
	procedures := cifp.Parse(`SID:010,1,GMN7,RW06B, , , , ,    , ,   ,VD, ,LAX,K2,D, ,      ,    ,    ,0710,0030, ,     ,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:012,1,GMN7,RW24B, , , , ,    , ,   ,VR, ,SMO,K2,D, ,      ,1540,    ,2510,    ,-,03000,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:020,4,SPILR1,RW17R,WININ,K5,P,C,E   , ,   ,CF, ,ROD,K5,D, ,      ,2161,1552,1860,0048,+,02500,     ,     ,-,230,    ,   , , , , , , , , ;
APPCH:030,A,I23,CLN,D002X,EG,P,C,E   , ,   ,FD, ,CLN,EG,D, ,      ,0025,0241,0020,0260, ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
APPCH:020,A,I19-X,MN,MN,LE,D,B,EY  , ,   ,FC, ,MHN,LE,D, ,      ,1829,0016,3510,0105,+,03000,     ,     , ,   ,    ,   , , , , , , , , ;
SID:010,1,NONE1,RW06B, , , , ,    , ,   ,VD, , , , , ,      ,    ,    ,0710,0030, ,     ,     ,18000, ,   ,    ,   , , , , , , , , ;
`)
	end := func(ident string, segment int) contract.LegEnd {
		for _, procedure := range procedures {
			if procedure.Ident == ident {
				return procedure.Segments[segment].Legs[0].End
			}
		}
		t.Fatalf("no %s", ident)
		return contract.LegEnd{}
	}
	assert.Equal(t, contract.LegEnd{Navaid: "LAX", Region: "K2", DistanceNM: 3}, end("GMN7", 0))
	assert.Equal(t, contract.LegEnd{Navaid: "SMO", Region: "K2", RadialDeg: 154}, end("GMN7", 1))
	assert.Equal(t, contract.LegEnd{Navaid: "CLN", Region: "EG", DistanceNM: 26}, end("I23", 0))
	assert.Equal(t, contract.LegEnd{DistanceNM: 10.5}, end("I19-X", 0), "from its own fix, not the navaid")
	assert.Zero(t, end("SPILR1", 0))
	assert.Zero(t, end("NONE1", 0), "no navaid to measure from")
}
