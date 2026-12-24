//go:build xplane

package terrain_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
)

// live is the ground of the installation ZOAL_ATC_XPLANE names, ~/X-Plane 12
// when it names none. What is read is kept for the test's own length.
func live(t testing.TB) *terrain.Ground {
	t.Helper()
	root := os.Getenv("ZOAL_ATC_XPLANE")
	if root == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		root = filepath.Join(home, "X-Plane 12")
	}
	scenery := terrain.SceneryUnder(root)
	if !terrain.HasScenery(scenery[0]) {
		t.Fatalf("this suite reads a real X-Plane installation, and there is no scenery in %s.\n\n"+
			"Point at one with ZOAL_ATC_XPLANE.", scenery[0])
	}
	ground, err := terrain.New(nil, terrain.GroundConfig{Scenery: scenery, Cache: t.TempDir()}, nil)
	require.NoError(t, err)
	return ground
}

// ANZ115 into Queenstown on 15 December, at the moments of the instructions in
// docs/architecture/terrain.md, and the minimum there by New Zealand's rule:
// 5 miles and 2,000 feet, the ground being mountainous all the way.
//
// The design worked from every post of the mesh inside the circle, which is
// what posts is. A cell counts whole when the circle only touches it, so the
// answer can be higher, never lower: at 20:14:42 the highest post inside 5
// miles is 6,473 feet and there is one of 6,900 at 5.75, in a cell that begins
// inside.
func TestTheGroundOnTheWayIntoQueenstown(t *testing.T) {
	ground := live(t)
	for _, moment := range []struct {
		at       string
		position geo.Point
		posts    int
		minimum  int
	}{
		{"20:10:11", geo.At(-44.212, 168.886), 10300, 10300},
		{"20:12:14", geo.At(-44.411, 168.776), 12000, 12000},
		{"20:14:42", geo.At(-44.622, 169.026), 8500, 8600},
		{"20:17:10", geo.At(-44.859, 169.197), 8500, 8500},
		{"20:20:08", geo.At(-45.124, 169.388), 7500, 7500},
	} {
		minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
			Path: []geo.Point{moment.position}, Country: "NZL New Zealand",
		})
		require.NoError(t, err)
		assert.Equal(t, contract.TerrainMesh, minimum.Basis, moment.at)
		assert.Equal(t, moment.minimum, minimum.AltitudeFt, moment.at)
		assert.GreaterOrEqual(t, minimum.AltitudeFt, moment.posts, "%s: never under the mesh itself", moment.at)
	}
}

// Two flat fields, 15 miles round, by the United States' rule from a radar on
// the field. The design's figures, from every post, are 1,400 to 1,900 at
// Ottawa and 2,000 to 2,200 at Minneapolis. Two here are a hundred feet higher,
// for ground just past 3 miles in a cell that begins inside: north of Ottawa,
// 997 feet at 3.5, and over Minneapolis 1,001 at 3.02.
func TestTheGroundRoundFlatFields(t *testing.T) {
	ground := live(t)
	for _, field := range []struct {
		name string
		at   geo.Point
		// Over the field, 10 miles east and west, 15 north and south.
		minima [5]int
	}{
		{"Ottawa", geo.At(45.3225, -75.6692), [5]int{1400, 1400, 1500, 2000, 1400}},
		{"Minneapolis", geo.At(44.882, -93.222), [5]int{2100, 2100, 2200, 2100, 2200}},
	} {
		for i, from := range []struct{ bearing, miles float64 }{{0, 0}, {90, 10}, {270, 10}, {0, 15}, {180, 15}} {
			minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
				Path:    []geo.Point{field.at.Ahead(from.bearing, from.miles*60, time.Minute)},
				Country: "USA United States", Radar: field.at,
			})
			require.NoError(t, err)
			assert.Equal(t, contract.TerrainMesh, minimum.Basis)
			assert.Equal(t, field.minima[i], minimum.AltitudeFt, "%s %v", field.name, from)
		}
	}
}

// Honolulu and Juneau ship in the demonstration areas alone. The grid, which
// answered for them without that folder, asks for 12,700 feet round Juneau.
func TestTheDemonstrationAreasAreRead(t *testing.T) {
	ground := live(t)
	for name, field := range map[string]geo.Point{
		"Honolulu": geo.At(21.3178, -157.9202), "Juneau": geo.At(58.3550, -134.5763),
	} {
		minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
			Path: []geo.Point{field}, Country: "USA United States", Radar: field,
		})
		require.NoError(t, err)
		assert.Equal(t, contract.TerrainMesh, minimum.Basis, name)
		t.Logf("%s: %d ft", name, minimum.AltitudeFt)
	}
}

// What a controller waits for: twenty points of a path, three minutes of it,
// with every tile in memory.
func BenchmarkMinimum(b *testing.B) {
	ground := live(b)
	for _, over := range []struct {
		name, country string
		from          geo.Point
	}{
		{"mountains", "NZL New Zealand", geo.At(-44.411, 168.776)},
		{"foothills", "USA United States", geo.At(39.70, -105.10)},
		{"flat", "USA United States", geo.At(45.3225, -75.6692)},
	} {
		query := contract.TerrainQuery{Country: over.country}
		for i := range 20 {
			query.Path = append(query.Path, over.from.Ahead(160, 360, time.Duration(i)*10*time.Second))
		}
		require.NoError(b, ground.Load(b.Context(), over.from, 60))
		b.Run(over.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := ground.Minimum(b.Context(), query); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
