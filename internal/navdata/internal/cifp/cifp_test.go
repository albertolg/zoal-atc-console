package cifp_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// Rows taken verbatim from a current installation's CYOW.dat, cut down to the
// ones that decide something.
const ottawaProcedures = `SID:010,1,CYOW4,RW04, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,0390,    ,+,00780,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:020,1,CYOW4,RW04, , , , , E  , ,   ,VM, , , , , ,      ,    ,    ,0390,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;
SID:010,1,CYOW4,RW07, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,0710,    ,+,00780,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:010,1,CYOW4,RW25, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,2510,    ,+,00780,     ,18000, ,   ,    ,   , , , , , , , , ;
STAR:010,4,CAPTL5,ELSUB,ELSUB,CY,E,A,E   , ,   ,IF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,18000, ,   ,    ,   , , , , , , , , ;
STAR:020,4,CAPTL5,ELSUB,KANIK,CY,E,A,E   , ,   ,TF, , , , , ,      ,    ,    ,    ,    ,-,FL230,     ,     , ,   ,    ,   , , , , , , , , ;
STAR:010,6,CAPTL5,RW07,LANRK,CY,E,A,E  H, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,-,10000,     ,18000, ,   ,    ,   , , , , , , , , ;
STAR:010,6,CAPTL5,RW25,LANRK,CY,E,A,E  H, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,-,16000,     ,18000, ,   ,    ,   , , , , , , , , ;
APPCH:010,A,I07,MODON,MODON,CY,P,C,E  A, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,+,03000,     ,18000,-,210,    ,   , , , , , ,0,N,S;
APPCH:030,I,I07, ,RW07,CY,P,G,G  M, ,   ,CF, ,IOW,CY,P,I,      ,2515,0015,0710,0040, ,00428,     ,     , ,   ,-300,   , , , , , ,0,N,S;
APPCH:010,R,R25-Z,ADVOS,ADVOS,CY,P,C,E  A, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,+,03000,     ,18000, ,   ,    ,   , , , , , ,0,N,S;
APPCH:030,R,R25-Z, ,RW25,CY,P,G,G  M, ,   ,CF, , , , , ,      ,    ,    ,2510,0050, ,00428,     ,     , ,   ,-300,   , , , , , ,0,N,S;
RWY:RW07 ,     ,      ,00369, ,IOW ,2,   ;N45184775,W075401677,0000;
PRDAT:CYOW,I07, , , , ;
`

func procedure(t *testing.T, procedures []contract.Procedure, ident string) contract.Procedure {
	t.Helper()
	for _, candidate := range procedures {
		if candidate.Ident == ident {
			return candidate
		}
	}
	t.Fatalf("no procedure %q in %v", ident, procedures)
	return contract.Procedure{}
}

func TestProceduresAreGroupedByWhatAControllerWouldName(t *testing.T) {
	procedures := cifp.Parse(ottawaProcedures)
	require.Len(t, procedures, 4, "one entry per procedure, not per leg: %v", procedures)

	departure := procedure(t, procedures, "CYOW4")
	assert.Equal(t, contract.ProcedureSID, departure.Kind)
	assert.Equal(t, []string{"04", "07", "25"}, departure.Runways)
	assert.Empty(t, departure.Transitions)

	arrival := procedure(t, procedures, "CAPTL5")
	assert.Equal(t, contract.ProcedureSTAR, arrival.Kind)
	assert.Equal(t, []string{"07", "25"}, arrival.Runways,
		"the runway transitions are runways")
	assert.Equal(t, []string{"ELSUB"}, arrival.Transitions,
		"and the enroute transition is not")
}

// ARINC's B designator means both parallel runway ends. Toronto publishes its
// 15 departures as RW15B while the runway selector quite correctly chooses
// either 15L or 15R; collapsing B to the bare number made the procedure serve
// neither end and stripped the SID from a live clearance.
func TestBothParallelRunwaysAreExpandedIntoTheEndsTheyServe(t *testing.T) {
	procedures := cifp.Parse(
		`SID:010,4,DEDKI5,RW15B, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,1470,    ,+,01000,     ,18000, ,   ,    ,   , , , , , , , , ;
SID:020,4,DEDKI5,RW15B, , , , ,    , ,   ,VM, , , , , ,      ,    ,    ,1470,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;`)
	require.Len(t, procedures, 1)
	assert.Equal(t, []string{"15L", "15R"}, procedures[0].Runways)
	assert.True(t, procedures[0].Serves("15L"))
	assert.True(t, procedures[0].Serves("15R"))
	assert.False(t, procedures[0].Serves("15"),
		"a request for an unspecified end is not one of the published ends")
}

// The type of an approach is spelled in its identifier, which is what makes an
// approach clearance sayable: an I07 is the ILS to runway 07.
func TestAnApproachKnowsWhatKindItIsAndWhereItGoes(t *testing.T) {
	procedures := cifp.Parse(ottawaProcedures)

	ils := procedure(t, procedures, "I07")
	assert.Equal(t, contract.ProcedureApproach, ils.Kind)
	assert.Equal(t, contract.ApproachILS, ils.Approach)
	assert.Equal(t, "ILS", ils.Approach.Spoken())
	assert.Equal(t, []string{"07"}, ils.Runways)
	assert.Equal(t, []string{"MODON"}, ils.Transitions)
	assert.True(t, ils.Serves("07"))
	assert.False(t, ils.Serves("25"))

	rnav := procedure(t, procedures, "R25-Z")
	assert.Equal(t, contract.ApproachRNAV, rnav.Approach)
	assert.Equal(t, []string{"25"}, rnav.Runways)
}

// The departure publishes an altitude to climb to. It is the lowest one it
// states, because that is the one an aircraft reaches first.
func TestADepartureCarriesTheAltitudeItPublishes(t *testing.T) {
	departure := procedure(t, cifp.Parse(ottawaProcedures), "CYOW4")
	assert.Equal(t, 780, departure.ClimbToFt)
}

// A "below" constraint is a ceiling, not something to climb to, and the arrival
// that carries one is not carrying a climb.
func TestACeilingIsNotAnAltitudeToClimbTo(t *testing.T) {
	arrival := procedure(t, cifp.Parse(ottawaProcedures), "CAPTL5")
	assert.Zero(t, arrival.ClimbToFt)
}

// Both ways an installation writes a procedure variant, in one test because
// both appear in the same installation: Ottawa hyphenates and New York does not.
func TestARunwayIsReadOutOfEitherWayAVariantIsWritten(t *testing.T) {
	procedures := cifp.Parse(
		`APPCH:010,R,R22LX,DPK,DPK,K6,D, ,E  A, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,+,03000,     ,18000, ,   ,    ,   , , , , , ,0,N,S;
APPCH:010,R,R07-Y,KEMLU,KEMLU,CY,P,C,E  A, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,+,03000,     ,18000, ,   ,    ,   , , , , , ,0,N,S;
`)
	require.Len(t, procedures, 2)
	assert.Equal(t, []string{"22L"}, procedure(t, procedures, "R22LX").Runways)
	assert.Equal(t, []string{"07"}, procedure(t, procedures, "R07-Y").Runways)
}

// A circling approach lines up with no runway and says so by naming a letter.
// Reading a runway out of one would offer a pilot an approach that does not
// exist.
func TestACirclingApproachNamesNoRunway(t *testing.T) {
	procedures := cifp.Parse(
		`APPCH:010,D,VDMA,ZUKID,ZUKID,K6,D, ,E  A, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,+,03000,     ,18000, ,   ,    ,   , , , , , ,0,N,S;
`)
	require.Len(t, procedures, 1)
	assert.Empty(t, procedures[0].Runways)
	assert.False(t, procedures[0].AllRunways)
	assert.False(t, procedures[0].Serves("07"))
	assert.Equal(t, contract.ApproachVORDME, procedures[0].Approach,
		"typed D in its own column, whatever its name begins with")
}

// Most arrivals in Europe are published for every runway at once, which the
// file says by writing ALL where a runway would go.
func TestAProcedureForEveryRunwaySaysSo(t *testing.T) {
	procedures := cifp.Parse(
		`STAR:010,3,TOBI1X,ALL,TOBID,EG,E,A,E   , ,   ,IF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,18000, ,   ,    ,   , , , , , , , , ;
`)
	require.Len(t, procedures, 1)
	assert.True(t, procedures[0].AllRunways)
	assert.Empty(t, procedures[0].Runways, "there is no list to give")
	assert.True(t, procedures[0].Serves("27L"), "and it serves whatever the field has")
	assert.Empty(t, procedures[0].Transitions, "ALL is not the name of a fix")
}

// An approach type this console does not recognise is still a named approach.
// What it must not be is a guess at a kind, because a controller saying the
// wrong kind of approach is worse than saying none.
func TestAnUnknownApproachTypeIsNamedRatherThanGuessed(t *testing.T) {
	procedures := cifp.Parse(
		`APPCH:010,C,C07,FIXER,FIXER,K6,D, ,E  A, ,   ,IF, , , , , ,      ,    ,    ,    ,    ,+,03000,     ,18000, ,   ,    ,   , , , , , ,0,N,S;
`)
	require.Len(t, procedures, 1)
	assert.Equal(t, "C07", procedures[0].Ident)
	assert.Equal(t, contract.ApproachOther, procedures[0].Approach)
	assert.Empty(t, procedures[0].Approach.Spoken())
	assert.Equal(t, []string{"07"}, procedures[0].Runways)
}

// The rows this console does not read are not rows it chokes on.
func TestRowsThatAreNotProceduresAreIgnored(t *testing.T) {
	procedures := cifp.Parse(
		"RWY:RW07 ,     ,      ,00369, ,IOW ,2,   ;N45184775,W075401677,0000;\n" +
			"PRDAT:CYOW,I07, , , , ;\n" +
			"\n" +
			"nonsense\n" +
			"SID:010,1,ONLY1,RW07, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,0710,    ,+,00780,     ,18000, ,   ,    ,   , , , , , , , , ;\n")
	require.Len(t, procedures, 1)
	assert.Equal(t, "ONLY1", procedures[0].Ident)
}
