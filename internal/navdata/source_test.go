package navdata_test

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestLocateWalksUpToTheInstallation(t *testing.T) {
	root := installation(t, smallField)
	inside := filepath.Join(root, "Global Scenery", "Global Airports", "Earth nav data", "apt.dat")

	for _, path := range []string{root, inside, filepath.Dir(inside)} {
		found, err := navdata.Locate(path)
		require.NoError(t, err, path)
		assert.Equal(t, root, found)
	}

	_, err := navdata.Locate(t.TempDir())
	assert.Error(t, err, "a folder with no X-Plane data in it is not an installation")
}

// Order is precedence: a scenery package an operator installed describes the
// field a pilot can actually see.
func TestCustomSceneryIsSurveyedBeforeTheGlobalFile(t *testing.T) {
	root := installation(t, smallField)
	for _, pkg := range []string{"Zulu Airport", "Alpha Airport"} {
		dir := filepath.Join(root, "Custom Scenery", pkg, "Earth nav data")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "apt.dat"), []byte(smallField), 0o600))
	}

	layout, err := navdata.Survey(root)
	require.NoError(t, err)
	sources := layout.Of(navdata.KindAirports)
	require.Len(t, sources, 3)

	// Sorted, so two consoles surveying one installation agree.
	assert.Equal(t, "Alpha Airport", sources[0].Label)
	assert.Equal(t, "Zulu Airport", sources[1].Label)
	assert.Equal(t, navdata.OriginGlobal, sources[2].Origin)
	assert.Equal(t, "Global Airports", sources[2].Label)
}

// An installed navigation cycle replaces the shipped file of the same name.
func TestAnInstalledCycleWinsOverShippedData(t *testing.T) {
	root := installation(t, smallField)
	shipped := filepath.Join(root, "Resources", "default data")
	require.NoError(t, os.MkdirAll(shipped, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(shipped, "earth_nav.dat"), []byte("shipped"), 0o600))

	layout, err := navdata.Survey(root)
	require.NoError(t, err)
	source, found := layout.First(navdata.KindNavaids)
	require.True(t, found)
	assert.Equal(t, navdata.OriginGlobal, source.Origin)

	require.NoError(t, os.WriteFile(filepath.Join(root, "Custom Data", "earth_nav.dat"), []byte("cycle"), 0o600))
	layout, err = navdata.Survey(root)
	require.NoError(t, err)
	source, found = layout.First(navdata.KindNavaids)
	require.True(t, found)
	assert.Equal(t, navdata.OriginCustom, source.Origin)
}

// X-Plane ships its controllers and airspace outside Custom Data. Without a
// cycle installed they are the only centres and terminal areas there are.
func TestTheShippedControllersAndAirspaceStandInForACycles(t *testing.T) {
	root := installation(t, smallField)
	write := func(parts ...string) {
		t.Helper()
		path := filepath.Join(append([]string{root}, parts...)...)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	}
	origins := func() []navdata.Origin {
		t.Helper()
		layout, err := navdata.Survey(root)
		require.NoError(t, err)
		var out []navdata.Origin
		for _, kind := range []navdata.Kind{navdata.KindATC, navdata.KindAirspace} {
			sources := layout.Of(kind)
			require.Len(t, sources, 1, "%s", kind)
			out = append(out, sources[0].Origin)
		}
		return out
	}
	write("Resources", "default scenery", "1200 atc data", "Earth nav data", "atc.dat")
	write("Resources", "default data", "airspaces", "airspace.txt")
	assert.Equal(t, []navdata.Origin{navdata.OriginGlobal, navdata.OriginGlobal}, origins())

	write("Custom Data", "1200 atc data", "Earth nav data", "atc.dat")
	write("Custom Data", "airspaces", "airspace.txt")
	assert.Equal(t, []navdata.Origin{navdata.OriginCustom, navdata.OriginCustom}, origins())
}

// Installations differ. A dataset built from what is actually present is more
// useful than a refusal to build.
func TestMissingOptionalSourcesAreNotAnError(t *testing.T) {
	layout, err := navdata.Survey(installation(t, smallField))
	require.NoError(t, err)
	assert.NotEmpty(t, layout.Of(navdata.KindAirports))
	assert.Empty(t, layout.Of(navdata.KindProcedures))
	assert.Empty(t, layout.Of(navdata.KindObstacles))
}

func TestCycleReadsBothFiles(t *testing.T) {
	root := installation(t, smallField)
	require.NoError(t, os.WriteFile(filepath.Join(root, "Custom Data", "cycle_info.txt"),
		[]byte("AIRAC cycle    : 2608\nVersion        : 1\nValid (from/to): 06/AUG/2026 - 03/SEP/2026\n"), 0o600))

	cycle := navdata.ReadCycle(root)
	assert.True(t, cycle.Known())
	assert.Equal(t, "2608", cycle.AIRAC)
	assert.Equal(t, "06/AUG/2026", cycle.ValidFrom)
	assert.Contains(t, cycle.Describe(), "valid 06/AUG/2026 to 03/SEP/2026")

	nothing := navdata.ReadCycle(t.TempDir())
	assert.False(t, nothing.Known())
}
