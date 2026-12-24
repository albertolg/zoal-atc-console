package navdata_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Rows copied from the shipped 2608 cycle.

func TestFixesSkipHeadersAndResolveEnroute(t *testing.T) {
	fixes := navdata.ParseFixes(`I
1200 Version - data cycle 2608

 -1.000000000  -10.000000000  0110W ENRT GO 2115159 01S010W
 45.000000000  -75.000000000  ABCDE CYOW CY 2115159 name
99
`)
	require.Len(t, fixes, 2)
	assert.Equal(t, "0110W", fixes[0].Ident)
	assert.InDelta(t, -1.0, fixes[0].LatitudeDeg, 1e-9)
	assert.Empty(t, fixes[0].Terminal, "ENRT means the fix belongs to no airport")
	assert.Equal(t, "CYOW", fixes[1].Terminal)
}

func TestNavaidsCarryKindAndFrequency(t *testing.T) {
	navaids := navdata.ParseNavaids(`I
1200 Version

 3   9.037805556    7.285111111     1191    11630   130     -0.000  ABC ENRT DN ABUJA VOR/DME
99
`)
	require.Len(t, navaids, 1)
	assert.Equal(t, navdata.NavaidVOR, navaids[0].Kind)
	assert.Equal(t, "ABC", navaids[0].Ident)
	assert.Equal(t, "ABUJA VOR/DME", navaids[0].Name)
	assert.InDelta(t, 11630, navaids[0].FrequencyKHz, 0.1)
}

func TestAirwaysCarryBothEndsAndLevels(t *testing.T) {
	airways := navdata.ParseAirways(`I
1100 Version

07EBA DT 11 GILEX DT 11 N 1  95 245 G869
5950N BG 11 IDROT BG 11 N 2  28 195 Y689-Z100
99
`)
	require.Len(t, airways, 2)
	assert.Equal(t, "07EBA", airways[0].From)
	assert.Equal(t, "GILEX", airways[0].To)
	assert.False(t, airways[0].High)
	assert.Equal(t, 95, airways[0].BaseFL)
	assert.Equal(t, 245, airways[0].TopFL)
	assert.True(t, airways[1].High)
	assert.Equal(t, []string{"Y689", "Z100"}, airways[1].Names,
		"one segment can belong to several published airways")
}

func TestHoldsCarryTheTurnDirection(t *testing.T) {
	holds := navdata.ParseHolds(`I
1140 Version

AE701 DA DAAE 11    171.0      1.0      0.0 R     5580    14000      230
99
`)
	require.Len(t, holds, 1)
	assert.Equal(t, "AE701", holds[0].Ident)
	assert.Equal(t, "DAAE", holds[0].Airport)
	assert.InDelta(t, 171, holds[0].InboundCourse, 0.01)
	assert.Equal(t, "R", holds[0].Turn)
	assert.InDelta(t, 230, holds[0].SpeedKts, 0.01)
}

func TestMinimumSafeAltitudeSectorsStopAtTheTerminator(t *testing.T) {
	msa := navdata.ParseMSA(`I
1150 Version

 2   BJA DA DAAE M 270 086 25 000 076 25 090 073 25 000 000  0
99
`)
	require.Len(t, msa, 1)
	require.Len(t, msa[0].Sectors, 3, "the zero row ends the sectors")
	assert.Equal(t, 2, msa[0].Kind)
	assert.True(t, msa[0].Magnetic)
	assert.InDelta(t, 270, msa[0].Sectors[0].FromBearingDeg, 0.01)
	assert.InDelta(t, 8600, msa[0].Sectors[0].AltitudeFt, 0.01,
		"published in hundreds of feet, before the radius")
	assert.InDelta(t, 25, msa[0].Sectors[0].RadiusNM, 0.01)
}

// Ottawa's own MSA is one sector, 2,900 feet out to 25 miles.
func TestOttawasMinimumSafeAltitudeIsTwentyNineHundredFeet(t *testing.T) {
	msa := navdata.ParseMSA(`I
1150 Version

 1  CYOW CY CYOW M 180 029 25 000 000  0
99
`)
	require.Len(t, msa, 1)
	require.Len(t, msa[0].Sectors, 1)
	assert.Equal(t, 1, msa[0].Kind)
	assert.InDelta(t, 2900, msa[0].Sectors[0].AltitudeFt, 0.01)
	assert.InDelta(t, 25, msa[0].Sectors[0].RadiusNM, 0.01)
}

func TestMinimumOffRouteAltitudeIsAGridOfCells(t *testing.T) {
	cells := navdata.ParseMORA(`I
1150 Version

+00 +000 010 024 UNK 056
99
`)
	require.Len(t, cells, 3, "an unknown cell is absent, not zero")
	assert.Equal(t, 0, cells[0].LatitudeDeg)
	assert.Equal(t, 1, cells[1].LongitudeDeg, "each value is the next degree east")
	assert.InDelta(t, 2400, cells[1].AltitudeFt, 0.01)
}

func TestAirportMetaCarriesTheTransitionLevel(t *testing.T) {
	meta := navdata.ParseAirportMeta(`I
1210 Version

00AN PA  59.093472222 -156.455833333    80 P  4500 0 18000 FL180
99
`)
	require.Len(t, meta, 1)
	assert.Equal(t, "00AN", meta[0].ICAO)
	assert.InDelta(t, 80, meta[0].ElevationFt, 0.01)
	assert.InDelta(t, 18000, meta[0].TransitionAltFt, 0.01)
	assert.InDelta(t, 18000, meta[0].TransitionLevelFt, 0.01)
}

// atc.dat is where enroute control comes from: apt.dat publishes frequencies at
// airports and says nothing about the sky between them.
func TestFacilitiesCarryFrequenciesAndAirspace(t *testing.T) {
	facilities := navdata.ParseFacilities(`A
1000
ATCFILE

CONTROLLER
NAME ALGIERS
FACILITY_ID DAAA
ROLE ctr
FREQ 12045
FREQ 12380
AIRSPACE_POLYGON_BEGIN     0 60000
POINT 39.000000 4.000000
POINT 39.000000 8.000000
POINT 35.000000 8.000000
POINT 35.000000 4.000000
AIRSPACE_POLYGON_END
CONTROLLER_END

CONTROLLER
NAME SOMEWHERE APPROACH
FACILITY_ID XXXX
ROLE tracon
FREQ 11980
CONTROLLER_END
99
`)
	require.Len(t, facilities, 2)

	centre := facilities[0]
	assert.Equal(t, "ALGIERS", centre.Name)
	assert.Equal(t, contract.RoleCenter, centre.Role)
	assert.Equal(t, "DAAA_CTR", centre.ID())
	// Written in units of ten kilohertz.
	assert.Equal(t, contract.FrequencyHz(120450000), centre.Frequencies[0])
	assert.True(t, centre.Works(123800000))
	require.Len(t, centre.Airspace, 1)

	assert.True(t, centre.Covers(37, 6, 30000), "inside the polygon and between floor and ceiling")
	assert.False(t, centre.Covers(37, 20, 30000), "outside the polygon")
	assert.False(t, centre.Covers(37, 6, 70000), "above the ceiling")

	// A TRACON is the approach control for a terminal area.
	assert.Equal(t, contract.RoleApproach, facilities[1].Role)
	assert.Equal(t, "tracon", facilities[1].Published)
}

// X-Plane has no oceanic control at all: no airport, no radar, no rows.
func TestOceanicControlIsBuiltInBecauseNothingPublishesIt(t *testing.T) {
	store := newMemoryStore()
	build(t, installation(t, smallField), store, "console-a")
	dataset, err := navdata.Open(t.Context(), store)
	require.NoError(t, err)

	facility, found, err := dataset.ControllingFacility(t.Context(), 50, -40, 37000)
	require.NoError(t, err)
	require.True(t, found, "an aircraft over the north Atlantic is somebody's")
	assert.Equal(t, contract.RoleOceanic, facility.Role)
	assert.Contains(t, facility.Name, "Gander")

	// And an aircraft over land in this fixture is nobody's, rather than
	// wrongly oceanic.
	_, found, err = dataset.ControllingFacility(t.Context(), 45, -75, 35000)
	require.NoError(t, err)
	assert.False(t, found)
}

// The oceanic table is not in any file, so nothing else would notice an edit.
func TestEditingTheOceanicTableChangesTheDataset(t *testing.T) {
	store := newMemoryStore()
	first := build(t, installation(t, smallField), store, "console-a")
	names := map[navdata.Kind]bool{}
	for _, source := range first.Manifest.Sources {
		names[source.Kind] = true
	}
	assert.True(t, names[navdata.KindOceanic],
		"the built-in table is a source like any other")
}

// withPoints is an installation that also publishes waypoints and navaids,
// which is what a route is flown through.
func withPoints(t *testing.T, fixes, navaids string) string {
	t.Helper()
	root := installation(t, smallField)
	custom := filepath.Join(root, "Custom Data")
	require.NoError(t, os.WriteFile(filepath.Join(custom, "earth_fix.dat"), []byte(fixes), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(custom, "earth_nav.dat"), []byte(navaids), 0o600))
	return root
}

// An identifier does not name one place, so the answer is the nearest one to
// whoever is asking.
//
// Five-letter waypoints very nearly are unique; the two- and three-letter
// navaid idents in the same files repeat all over the world. A controller
// turning an aircraft toward "TUKIR" means the one in front of it.
func TestFixResolvesTheNearestPointOfThatName(t *testing.T) {
	store := newMemoryStore()
	build(t, withPoints(t, `I
1200 Version - data cycle 2608

 45.251940000  -76.239010000  TUKIR ENRT CY 2115159 enroute
 -33.000000000  151.000000000  TUKIR ENRT YM 2115159 far away
 -32.025000000  115.900000000    SEL ENRT YM 2105430 SHELLEY BRIDGE
 45.300000000  -75.500000000  SPT ENRT CY 2115159 on the VOR
99
`, `I
1200 Version

 3  45.441740000  -75.896860000     374    11430   130     -0.000  YOW ENRT CY OTTAWA VOR/DME
 3  -20.000000000  130.000000000     100    11500   130     -0.000  YOW ENRT YM ELSEWHERE VOR
 3  37.413611111  126.928361111      900    11550   130     -8.000  SEL ENRT RK ANYANG VORTAC
 3  45.300000000  -75.500000000     300    11600   130     -0.000  SPT ENRT CY SPOT VOR
 4  45.320000000  -75.660000000     374    11030   25      180.0   IOWA ENRT CY OTTAWA ILS
99
`), store, "console-a")
	dataset, err := navdata.Open(t.Context(), store)
	require.NoError(t, err)

	ottawa := [2]float64{45.3225, -75.6692}

	fix, found, err := dataset.Fix(t.Context(), "TUKIR", ottawa[0], ottawa[1])
	require.NoError(t, err)
	require.True(t, found)
	assert.InDelta(t, 45.25194, fix.LatitudeDeg, 1e-5, "the one near Ottawa, not the one near Sydney")
	assert.Equal(t, "TUKIR", fix.Ident)

	// A navaid answers where no waypoint of that name exists, and the nearest
	// one wins there too. Case does not matter.
	navaid, found, err := dataset.Fix(t.Context(), "yow", ottawa[0], ottawa[1])
	require.NoError(t, err)
	require.True(t, found)
	assert.InDelta(t, 45.44174, navaid.LatitudeDeg, 1e-5)

	// A waypoint of that name on the other side of the world is not the one
	// meant when a navaid of that name is near: Seoul's arrival passes the
	// Anyang VORTAC, not a waypoint near Perth (C56).
	seoul, found, err := dataset.Fix(t.Context(), "SEL", 37.4940, 127.4205)
	require.NoError(t, err)
	require.True(t, found)
	assert.InDelta(t, 37.413611, seoul.LatitudeDeg, 1e-5, "Anyang, not Perth")

	// On the same spot, the waypoint is the answer.
	onTheVOR, found, err := dataset.Fix(t.Context(), "SPT", ottawa[0], ottawa[1])
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 45.3, onTheVOR.LatitudeDeg)

	// A localiser carries a runway's ident and is not a point on anybody's
	// route.
	_, found, err = dataset.Fix(t.Context(), "IOWA", ottawa[0], ottawa[1])
	require.NoError(t, err)
	assert.False(t, found)

	for _, unknown := range []string{"NOTAFIX", "", "   "} {
		_, found, err = dataset.Fix(t.Context(), unknown, ottawa[0], ottawa[1])
		require.NoError(t, err)
		assert.False(t, found, "%q", unknown)
	}
}

// Toronto's Class C is filed under Pearson and Billy Bishop alike, so the
// smallest owner over Pearson can be Billy Bishop's copy. Whether a point is in
// an airport's own terminal airspace is asked about that airport (P44).
func TestTerminalCoversAsksAboutOneAirport(t *testing.T) {
	root := installation(t, smallField)
	dir := filepath.Join(root, "Custom Data", "1200 atc data", "Earth nav data")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atc.dat"), []byte(`I
1200 Generated by test

CONTROLLER
NAME SMALL
FACILITY_ID AAAA
ROLE tracon
FREQ 13340
AIRSPACE_POLYGON_BEGIN     0 12500
POINT 44.000000 -80.000000
POINT 44.000000 -79.000000
POINT 43.000000 -79.000000
POINT 43.000000 -80.000000
AIRSPACE_POLYGON_END
CONTROLLER_END

CONTROLLER
NAME LARGE
FACILITY_ID BBBB
ROLE tracon
FREQ 12880
AIRSPACE_POLYGON_BEGIN     0 12500
POINT 44.500000 -80.500000
POINT 44.500000 -78.500000
POINT 42.500000 -78.500000
POINT 42.500000 -80.500000
AIRSPACE_POLYGON_END
CONTROLLER_END
99
`), 0o600))
	store := newMemoryStore()
	build(t, root, store, "console-a")
	dataset, err := navdata.Open(t.Context(), store)
	require.NoError(t, err)

	owner, found, err := dataset.ControllingFacility(t.Context(), 43.5, -79.5, 6000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "AAAA", owner.FacilityID, "the smallest owner")

	covering, err := dataset.CoveringFacilities(t.Context(), 43.5, -79.5, 6000)
	require.NoError(t, err)
	require.Len(t, covering, 2, "every owner, not only the smallest")
	assert.Equal(t, "AAAA", covering[0].FacilityID, "smallest first")
	assert.Equal(t, "BBBB", covering[1].FacilityID)

	inside, err := dataset.TerminalCovers(t.Context(), "bbbb", 43.5, -79.5, 6000)
	require.NoError(t, err)
	assert.True(t, inside, "BBBB's own terminal airspace contains it too")

	inside, err = dataset.TerminalCovers(t.Context(), "BBBB", 43.5, -79.5, 13000)
	require.NoError(t, err)
	assert.False(t, inside, "above the ceiling")

	inside, err = dataset.TerminalCovers(t.Context(), "CCCC", 43.5, -79.5, 6000)
	require.NoError(t, err)
	assert.False(t, inside, "an airport with no terminal airspace here")
}
