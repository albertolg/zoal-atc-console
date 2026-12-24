package cifp_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// DEDKI5 as CYYZ.dat publishes it off 33L and onto the MIGLO transition. A
// vector off it is heading 345 and rejoins at VIVET; read as a name alone, a
// live flight was turned toward MIGLO and four published fixes were skipped.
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
