package navdata_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// installation writes the smallest thing Survey will accept as an X-Plane
// folder: the shipped global airports file, and a cycle laid over it.
func installation(t *testing.T, apt string) string {
	t.Helper()
	root := t.TempDir()
	global := filepath.Join(root, "Global Scenery", "Global Airports", "Earth nav data")
	require.NoError(t, os.MkdirAll(global, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(global, "apt.dat"), []byte(apt), 0o600))

	custom := filepath.Join(root, "Custom Data")
	require.NoError(t, os.MkdirAll(custom, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(custom, "cycle.json"),
		[]byte(`{"cycle":"2608","revision":"1","name":"X-Plane 12"}`), 0o600))
	return root
}

func build(t *testing.T, root string, store navdata.Store, owner string) navdata.Result {
	t.Helper()
	builder, err := navdata.NewBuilder(store, owner, quietLogger())
	require.NoError(t, err)
	result, err := builder.Ensure(context.Background(), root)
	require.NoError(t, err)
	return result
}

func TestBuildProducesAReadableDataset(t *testing.T) {
	store := newMemoryStore()
	result := build(t, installation(t, smallField), store, "console-a")
	assert.True(t, result.Built)
	assert.True(t, result.Activated)
	assert.Equal(t, "2608", result.Manifest.Cycle.AIRAC)
	assert.Equal(t, 1, result.Manifest.Counts["airports"])
	require.NoError(t, result.Manifest.Validate())

	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)
	surface, found, err := dataset.Surface(context.Background(), "ctst")
	require.NoError(t, err)
	require.True(t, found, "airport identifiers are matched without case")
	assert.Len(t, surface.Runways, 1)
	assert.NoError(t, surface.Validate())
}

// The identity is the point: the same installation must not be parsed twice,
// and a changed installation must not be mistaken for the old one.
func TestDatasetIdentityFollowsTheSources(t *testing.T) {
	store := newMemoryStore()
	root := installation(t, smallField)
	first := build(t, root, store, "console-a")

	second := build(t, root, store, "console-a")
	assert.False(t, second.Built, "an unchanged installation must not be rebuilt")
	assert.Equal(t, first.Manifest.DatasetID, second.Manifest.DatasetID)

	changed := installation(t, strings.Replace(smallField, "121900 GND", "121800 GND", 1))
	third := build(t, changed, store, "console-a")
	assert.True(t, third.Built)
	assert.NotEqual(t, first.Manifest.DatasetID, third.Manifest.DatasetID,
		"a different frequency is a different dataset")
}

func TestLegacySectorFilesDoNotAffectTheDataset(t *testing.T) {
	store := newMemoryStore()
	root := installation(t, smallField)
	first := build(t, root, store, "console-a")

	legacy := filepath.Join(root, "Custom Data", "atc-sectors")
	require.NoError(t, os.Mkdir(legacy, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(legacy, "canada.json"), []byte("invalid JSON"), 0o600))

	second := build(t, root, store, "console-a")
	assert.False(t, second.Built)
	assert.Equal(t, first.Manifest.DatasetID, second.Manifest.DatasetID)
}

// Two consoles pointed at one installation agree on the dataset before either
// parses anything, so the second finds the work done.
func TestASecondConsoleWaitsRatherThanRebuilding(t *testing.T) {
	store := newMemoryStore()
	root := installation(t, smallField)
	first := build(t, root, store, "console-a")

	second := build(t, root, store, "console-b")
	assert.False(t, second.Built)
	assert.Equal(t, first.Manifest.DatasetID, second.Manifest.DatasetID)
}

func TestActivationKeepsThePreviousDatasetForRollback(t *testing.T) {
	store := newMemoryStore()
	first := build(t, installation(t, smallField), store, "console-a")
	second := build(t, installation(t, strings.Replace(smallField, "121900 GND", "121800 GND", 1)), store, "console-a")

	active, found, err := store.Active(context.Background())
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, second.Manifest.DatasetID, active)

	// The dataset it replaced is still readable, which is what makes a
	// rollback possible rather than theoretical.
	rolled, err := navdata.OpenDataset(context.Background(), store, first.Manifest.DatasetID)
	require.NoError(t, err)
	surface, found, err := rolled.Surface(context.Background(), "CTST")
	require.NoError(t, err)
	assert.True(t, found)
	assert.NotEmpty(t, surface.Nodes)
}

// A chunk that is not the one the manifest describes must never become an
// airport diagram a controller taxis aircraft across.
func TestACorruptChunkIsRefusedRatherThanDecoded(t *testing.T) {
	store := newMemoryStore()
	result := build(t, installation(t, smallField), store, "console-a")
	ref, found := result.Manifest.Chunk(navdata.KindAirports, "CTST")
	require.True(t, found)
	require.NoError(t, store.PutChunk(context.Background(), result.Manifest.DatasetID, ref, []byte("not a chunk")))

	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)
	_, _, err = dataset.Surface(context.Background(), "CTST")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not the one the manifest describes")
}

func TestManifestRefusesToDescribeADifferentBuild(t *testing.T) {
	store := newMemoryStore()
	result := build(t, installation(t, smallField), store, "console-a")

	tampered := result.Manifest
	tampered.Cycle.AIRAC = "2609"
	assert.Error(t, tampered.Validate(), "a manifest must not vouch for sources it does not have")
}

func TestPublishedStationsCarryTheRolesAnOperatorCanStaff(t *testing.T) {
	store := newMemoryStore()
	build(t, installation(t, smallField), store, "console-a")
	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)

	stations, err := dataset.PublishedStations(context.Background(), "CTST")
	require.NoError(t, err)
	byID := map[string]contract.Role{}
	for _, station := range stations {
		byID[station.ID()] = station.Role
	}
	assert.Equal(t, contract.RoleGround, byID["CTST_GND"])
	assert.Equal(t, contract.RoleTower, byID["CTST_TWR"])
	assert.NotContains(t, byID, "CTST_DEL", "a radio service is not a delivery controller")
}

func TestAirportWithNoDiagramIsAbsentRatherThanEmpty(t *testing.T) {
	store := newMemoryStore()
	build(t, installation(t, smallField), store, "console-a")
	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)

	_, found, err := dataset.Surface(context.Background(), "KSFO")
	require.NoError(t, err)
	assert.False(t, found)
}

// A field's minimum sector altitudes reach it placed: the file names the
// centre, and the airport's own record is drawn around the airport.
func TestSafeAltitudesAreDrawnAroundTheirCentre(t *testing.T) {
	root := installation(t, smallField)
	require.NoError(t, os.WriteFile(filepath.Join(root, "Custom Data", "earth_msa.dat"), []byte(`I
1150 Version

 1  CTST CY CTST M 180 029 25 000 000  0
 1  XXXX CY XXXX M 180 090 25 000 000  0
99
`), 0o600))
	store := newMemoryStore()
	build(t, root, store, "console-a")
	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)
	airport, found, err := dataset.Airport(context.Background(), "CTST")
	require.NoError(t, err)
	require.True(t, found)

	safe, err := dataset.SafeAltitudes(context.Background(), airport)
	require.NoError(t, err)
	require.Len(t, safe, 1, "only this field's own")
	assert.InDelta(t, airport.LatitudeDeg, safe[0].CentreLatitudeDeg, 1e-9)
	assert.InDelta(t, airport.LongitudeDeg, safe[0].CentreLongitudeDeg, 1e-9)
	assert.True(t, safe[0].Magnetic)
	require.Len(t, safe[0].Sectors, 1)
	assert.Equal(t, 2900, safe[0].Sectors[0].AltitudeFt)
	assert.InDelta(t, 25, safe[0].Sectors[0].RadiusNM, 0.01)
}

func TestNearbyAirportsAreThoseWithinReach(t *testing.T) {
	store := newMemoryStore()
	build(t, installation(t, smallField), store, "console-a")
	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)
	index, err := dataset.Airports(context.Background())
	require.NoError(t, err)
	require.Len(t, index, 1)
	nearby := navdata.ControllerNearby(dataset)
	at := geo.At(index[0].LatitudeDeg, index[0].LongitudeDeg)

	found, err := nearby.Near(context.Background(), at, 10)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, index[0].ICAO, found[0].ICAO)

	found, err = nearby.Near(context.Background(), geo.At(at.LatitudeDeg+1, at.LongitudeDeg), 10)
	require.NoError(t, err)
	assert.Empty(t, found)
}
