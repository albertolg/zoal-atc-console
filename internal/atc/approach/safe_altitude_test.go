package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Ottawa's two RNAV approaches to 25, laid on 08R's geometry: the Y joins on
// radius-to-fix legs at a final approach fix three miles out at 1,400 feet,
// and the Z on a straight final from TEFLY at 3,000 to VIVAX at 2,000.
var (
	rnavY = contract.Procedure{
		Kind: contract.ProcedureApproach, Ident: "R08R-Y", Approach: contract.ApproachRNAV,
		Runways: []string{"08R"},
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "BOREG", Legs: []contract.ProcedureLeg{
				{Fix: "BOREG", Path: "IF", AltitudeFt: 5000},
				{Fix: "SAXUD", Path: "RF", AltitudeFt: 2900, AltitudeRule: "+"},
				{Fix: "ILEBU", Path: "RF", AltitudeFt: 1400, AltitudeRule: "+"},
			}},
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "ILEBU", Path: "IF", AltitudeFt: 1400, AltitudeRule: "+"},
				{Fix: "RW08R", Path: "TF", CourseDeg: 83, AltitudeFt: 412},
			}},
		},
	}
	rnavZ = contract.Procedure{
		Kind: contract.ProcedureApproach, Ident: "R08R-Z", Approach: contract.ApproachRNAV,
		Runways: []string{"08R"},
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "TEFLY", Path: "IF", AltitudeFt: 3000, AltitudeRule: "+"},
				{Fix: "VIVAX", Path: "TF", CourseDeg: 83, AltitudeFt: 2000, AltitudeRule: "+"},
				{Fix: "RW08R", Path: "TF", CourseDeg: 83, AltitudeFt: 412},
			}},
		},
	}
)

// sectorAltitude is one sector all the way round the field, as Ottawa's is.
func sectorAltitude(feet int) []contract.SafeAltitude {
	return []contract.SafeAltitude{{
		CentreLatitudeDeg: cyow.LatitudeDeg, CentreLongitudeDeg: cyow.LongitudeDeg, Magnetic: true,
		Sectors: []contract.SafeSector{{FromBearingDeg: 180, RadiusNM: 25, AltitudeFt: feet}},
	}}
}

func vectoringOver(t *testing.T, model contract.LanguageModel, world contract.WorldView,
	safe []contract.SafeAltitude, procedures ...contract.Procedure) *scenario.Harness {
	t.Helper()
	return vectoringWith(t, model, world, safe, nil, procedures...)
}

func vectoringWith(t *testing.T, model contract.LanguageModel, world contract.WorldView,
	safe []contract.SafeAltitude, sizes contract.AircraftSizes, procedures ...contract.Procedure) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = procedures
	field.SafeAltitudes = safe
	deps := at08R(model, field, threshold08R)
	deps.Sizes = sizes
	return placedAndCheckedIn(t, deps, world)
}

func requestingVectors() *speaking {
	return &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}},
	}}
}

// Into Ottawa, twenty-five miles out at 8,900 feet, AC21 was told "descend and
// maintain one thousand four hundred": the RNP approach's final approach fix
// altitude, listed first, over terrain the sector altitude puts at 2,900 (A16).
// The vectorable approach is the one run, and the descent is to where it is
// joined.
func TestTheStraightInApproachIsChosenOverTheRNPOne(t *testing.T) {
	h := vectoringOver(t, requestingVectors(), relativeTo(-10, 4, 250, 8900),
		sectorAltitude(2900), rnavY, rnavZ)

	result, err := h.Pilot(context.Background(), "request vectors runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// The descent came with the identification (A43); the vector does not
	// say it again.
	assert.NotContains(t, result.Transmission.Text, "descend")
	assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)
	assert.NotContains(t, result.Transmission.Text, "one thousand four hundred")
	require.NotNil(t, approachState(t, h).Vectoring)
	assert.Equal(t, "R08R-Z", approachState(t, h).Vectoring.Ident)
}

// With only the RNP approach to run, nothing is still assigned below the floor:
// the descent stops at the sector altitude, and so does the altitude held until
// established.
func TestNoVectorIsAssignedBelowTheSectorAltitude(t *testing.T) {
	h := vectoringOver(t, requestingVectors(), relativeTo(-10, 4, 250, 8900),
		sectorAltitude(2900), rnavY)

	result, err := h.Pilot(context.Background(), "request vectors runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// The descent came with the identification (A43); the vector does not
	// say it again.
	assert.NotContains(t, result.Transmission.Text, "descend")
	assert.Equal(t, 2900, approachState(t, h).Assigned.AltitudeFt)

	_, err = h.Advance(flown).World(relativeTo(15, 4, 279, 2900)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	turned, err := h.Advance(flown).World(relativeTo(15, 2, trueCourse08R+90, 2900)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Contains(t, turned.Transmission.Text, "maintain two thousand niner hundred until established")
}

// A request for lower goes no lower than the floor where the aircraft is.
func TestARequestForLowerStopsAtTheSectorAltitude(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "descent_request", Confidence: 0.92},
	}}
	h := vectoringOver(t, model, relativeTo(20, 5, 280, 9000), sectorAltitude(4100), ils08R)

	result, err := h.Pilot(context.Background(), "request lower")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, descend and maintain four thousand one hundred.", result.Transmission.Text)
}

// Where the terrain floor is below the approach's own altitude, nothing
// changes: the ILS is still joined at three thousand.
func TestALowFloorLeavesTheInterceptAltitudeAlone(t *testing.T) {
	h := vectoringOver(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000), sectorAltitude(2000), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// The descent came with the identification (A43); the vector does not
	// say it again.
	assert.NotContains(t, result.Transmission.Text, "descend")
	assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)
}
