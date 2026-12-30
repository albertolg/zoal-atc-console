package terrain_test

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
)

// post is the place of a post of the tiles made here, so many from the corner.
func post(latitude, longitude, north, east int) geo.Point {
	return geo.At(float64(latitude)+float64(north)/(side-1), float64(longitude)+float64(east)/(side-1))
}

// One summit on flat ground counts from as far off as the state says and no
// further, and is never rounded down: 1,001 metres is 3,284.1 feet.
func TestASummitCountsWithinTheStatesDistance(t *testing.T) {
	tiles := newScenery(t)
	tiles.summit(0, 10, 500, 121, 121, 1001)
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	summit := post(0, 10, 121, 121)
	for _, at := range []struct {
		miles float64
		want  int
	}{{0, 4300}, {4.9, 4300}, {5.8, 2700}} {
		for _, bearing := range []float64{0, 90, 180, 270} {
			minimum := ask(t, ground, "NZL New Zealand", summit.Ahead(bearing, at.miles*60, time.Minute))
			assert.Equal(t, at.want, minimum.AltitudeFt, "%v miles on %v", at.miles, bearing)
			assert.Equal(t, contract.TerrainMesh, minimum.Basis)
		}
	}
}

// The distances and heights of each state, with a summit 4 miles off that makes
// the ground round it mountainous, and one that does not. Where 3 miles do not
// reach the summit, what is left is the sea, at 1,000 feet or 2,000.
func TestEachStatesRule(t *testing.T) {
	low, high := newScenery(t), newScenery(t)
	low.summit(0, 10, 0, 121, 121, 600)   // 1,969 feet, not mountainous
	high.summit(0, 10, 0, 121, 121, 1000) // 3,281 feet above all round it
	flat, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{low.root}})
	mountains, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{high.root}})
	post := post(0, 10, 121, 121)
	at := post.Ahead(90, 4*60, time.Minute)
	near, far, further := at.Ahead(90, 10*60, time.Minute), at.Ahead(90, 45*60, time.Minute), at.Ahead(90, 61*60, time.Minute)

	for _, state := range []struct {
		name, country     string
		radar             geo.Point
		flat, mountainous int
	}{
		{"US near the radar", "USA United States", near, 1000, 2000},
		{"US far from it", "USA United States", far, 3000, 5300},
		{"US with several", "USA United States", geo.Point{}, 3000, 5300},
		{"Puerto Rico near the radar", "PRI Puerto Rico", near, 1000, 2000},
		{"Canada 45 miles from the radar", "CAN Canada", far, 1000, 2000},
		{"Canada beyond 60", "CAN Canada", further, 3000, 5300},
		{"UK near the radar", "GBR United Kingdom", near, 3000, 4300},
		{"Jersey", "JEY Jersey", near, 3000, 4300},
		{"Australia", "AUS Australia", near, 3000, 4300},
		{"New Zealand", "NZL New Zealand", near, 3000, 5300},
		{"a state not looked up", "FRA France", near, 3000, 5300},
		{"no country", "", near, 3000, 5300},
	} {
		for ground, want := range map[*terrain.Ground]int{flat: state.flat, mountains: state.mountainous} {
			minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
				Path: []geo.Point{at}, Country: state.country, Radar: state.radar,
			})
			require.NoError(t, err)
			assert.Equal(t, want, minimum.AltitudeFt, state.name)
		}
	}
}

// A position going below an altitude published for the place asks for the height
// of mountainous ground over all of it: the masts on the plain are not in the
// mesh. A state with one height has it there too.
func TestAllOfTheGroundAsMountainous(t *testing.T) {
	low := newScenery(t)
	low.summit(0, 10, 0, 121, 121, 600) // 1,969 feet, not mountainous
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{low.root}})
	for country, want := range map[string]contract.TerrainMinimum{
		"CAN Canada":         {AltitudeFt: 4000, Mountainous: true},
		"GBR United Kingdom": {AltitudeFt: 3000},
	} {
		minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
			Path: []geo.Point{post(0, 10, 121, 121)}, Country: country, AllMountainous: true,
		})
		require.NoError(t, err)
		assert.Equal(t, want.AltitudeFt, minimum.AltitudeFt, country)
		assert.Equal(t, want.Mountainous, minimum.Mountainous, country)
	}
}

// Whether a place is in mountains is asked of the whole circle round it.
func TestTheGroundRoundAPlace(t *testing.T) {
	low, high := newScenery(t), newScenery(t)
	low.summit(0, 10, 0, 121, 201, 600)
	high.summit(0, 10, 0, 121, 201, 1000)
	at := post(0, 10, 121, 121) // 20 miles short of it
	for name, tc := range map[string]struct {
		scenery     scenery
		country     string
		withinNM    float64
		want        int
		mountainous bool
	}{
		"the state's own distance": {high, "CAN Canada", 0, 1000, false},
		"as far as the summit":     {high, "CAN Canada", 25, 5300, true},
		"a low one":                {low, "CAN Canada", 25, 3000, false},
		"one height for both":      {high, "GBR United Kingdom", 25, 4300, false},
	} {
		t.Run(name, func(t *testing.T) {
			ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tc.scenery.root}})
			minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
				Path: []geo.Point{at}, Country: tc.country, Radar: at, WithinNM: tc.withinNM,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.want, minimum.AltitudeFt)
			assert.Equal(t, tc.mountainous, minimum.Mountainous)
		})
	}
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{high.root}})
	_, err := ground.Minimum(t.Context(), contract.TerrainQuery{Path: []geo.Point{at}, WithinNM: 5000})
	assert.Error(t, err)
}

// A post on the line between two tiles is in both files, and one in only one
// of them is still found from the other side.
func TestASummitAcrossTheEdgeOfATile(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(10, 20, 0)
	tiles.summit(10, 21, 0, 100, 3, 900)
	tiles.flat(9, 20, 0)
	tiles.flat(9, 21, 0)
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	west := geo.At(10+100.0/240, 20.97)
	assert.Equal(t, 4000, ask(t, ground, "GBR", west).AltitudeFt)
	assert.Equal(t, 1000, ask(t, ground, "GBR", geo.At(10+100.0/240, 20.90)).AltitudeFt)
}

func TestASummitAcrossTheDateLine(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(-18, 179, 0)
	tiles.summit(-18, -180, 0, 100, 3, 900)
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	latitude := -18 + 100.0/240
	for _, longitude := range []float64{179.97, 180, -180, -179.95} {
		assert.Equal(t, 4000, ask(t, ground, "GBR", geo.At(latitude, longitude)).AltitudeFt, "%v", longitude)
	}
	feet, found, err := ground.Ground(t.Context(), []geo.Point{geo.At(latitude, 179.9), geo.At(latitude, -179.9)})
	require.NoError(t, err)
	assert.True(t, found)
	assert.InDelta(t, 900*3.28084, feet, 1, "under the way over the line, between two points that are not")
}

// The highest ground is a plain at 1,000 metres that is nowhere near anything
// lower, and beside it lower ground falls 950 metres to a valley. The lower
// needs more.
func TestLowerGroundThatIsMountainousCanNeedMore(t *testing.T) {
	tiles := newScenery(t)
	tiles.put(0, 10, dsf(metres(func(_, east float64) int16 {
		switch miles := east * 60; {
		case miles < 20:
			return 0
		case miles <= 30:
			return 950
		default:
			return 1000
		}
	})))
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	at := func(miles float64) geo.Point { return geo.At(0.5, 10+miles/60) }
	// 1,000 metres and 1,000 feet, where no cell within 5 miles has the valley
	// within 10 of it.
	assert.Equal(t, 4300, ask(t, ground, "NZL", at(37)).AltitudeFt)
	// 950 metres, 3,117 feet, and 2,000, beside a plain that needs 4,300.
	assert.Equal(t, 5200, ask(t, ground, "NZL", at(33)).AltitudeFt)
	assert.Equal(t, 4300, ask(t, ground, "GBR", at(33)).AltitudeFt, "a state with one figure")
	// And the same again now that it has been worked out once.
	assert.Equal(t, 5200, ask(t, ground, "NZL", at(33)).AltitudeFt)
	assert.Equal(t, 5200, ask(t, ground, "NZL", at(37), at(33)).AltitudeFt)
}

// The answer for a path is the point that needs the most, and says which.
func TestAPathNeedsWhatItsWorstPointNeeds(t *testing.T) {
	tiles := newScenery(t)
	tiles.summit(0, 10, 0, 121, 200, 800)
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	path := []geo.Point{geo.At(0.5, 10.3), geo.At(0.5, 10.5), geo.At(0.5, 10.8), geo.At(0.5, 10.85)}
	minimum := ask(t, ground, "GBR", path...)
	assert.Equal(t, contract.TerrainMinimum{AltitudeFt: 3700, Basis: contract.TerrainMesh, At: path[2]}, minimum)
}

// Where there is no tile the grid's number is the altitude, with nothing
// added, and the higher of the two where a circle has both.
func TestTheGridAnswersWhereThereIsNoTile(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(0, 10, 300)
	published := grid{{0, 11}: 5200, {0, 9}: 1000, {-1, 10}: 1000, {1, 10}: 1000}
	ground, _ := open(t, published, terrain.GroundConfig{Scenery: []string{tiles.root}})
	east := ask(t, ground, "GBR", geo.At(0.5, 10.98))
	assert.Equal(t, 5200, east.AltitudeFt)
	assert.Equal(t, contract.TerrainGrid, east.Basis)
	west := ask(t, ground, "GBR", geo.At(0.5, 10.02))
	assert.Equal(t, 2000, west.AltitudeFt, "300 metres and 1,000 feet")
	assert.Equal(t, contract.TerrainMesh, west.Basis)
	over := ask(t, ground, "GBR", geo.At(0.5, 11.5))
	assert.Equal(t, 5200, over.AltitudeFt)

	nothing, _ := open(t, published, terrain.GroundConfig{})
	assert.Equal(t, over, ask(t, nothing, "GBR", geo.At(0.5, 11.5)), "a console with no scenery")
}

// Ground nobody can answer for makes the whole answer unknown, even where
// there is a tile for the rest.
func TestAnAnswerThatSkippedGroundIsNotOne(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(0, 10, 300)
	middle, edge := geo.At(0.5, 10.5), geo.At(0.5, 10.98)
	for name, published := range map[string]terrain.Grid{"no grid": nil, "a grid with no number": grid{}} {
		ground, _ := open(t, published, terrain.GroundConfig{Scenery: []string{tiles.root}})
		inside := ask(t, ground, "GBR", middle)
		assert.True(t, inside.Known(), name)
		assert.Equal(t, contract.TerrainMinimum{}, ask(t, ground, "GBR", edge), name)
		toTheEdge := ask(t, ground, "GBR", middle, edge)
		assert.False(t, toTheEdge.Known(), name)
		notANumber := ask(t, ground, "GBR", middle, geo.At(math.NaN(), 10))
		assert.False(t, notANumber.Known(), name)
		infinite := ask(t, ground, "GBR", geo.At(math.Inf(1), 10))
		assert.False(t, infinite.Known(), name)
		zero := ask(t, ground, "GBR", geo.Point{})
		assert.False(t, zero.Known(), name)
		noPath := ask(t, ground, "GBR")
		assert.False(t, noPath.Known(), "no path")
	}
}

type brokenGrid struct{}

func (*brokenGrid) OffRouteMinimum(context.Context, int, int) (int, bool, error) {
	return 0, false, errors.New("no dataset")
}

func TestAGridThatCannotBeAskedIsAnError(t *testing.T) {
	ground, _ := open(t, &brokenGrid{}, terrain.GroundConfig{})
	_, err := ground.Minimum(t.Context(), contract.TerrainQuery{Path: []geo.Point{geo.At(1, 1)}})
	assert.ErrorContains(t, err, "no dataset")
}

// The sea beside a mountain is as low as the sea, with no tile to say so.
func TestAMissingTileIsTheSeaForRelief(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(0, 10, 1000)
	ground, _ := open(t, grid{{0, 11}: 1000}, terrain.GroundConfig{Scenery: []string{tiles.root}})
	assert.Equal(t, 5300, ask(t, ground, "NZL", geo.At(0.5, 10.9)).AltitudeFt)
	assert.Equal(t, 4300, ask(t, ground, "NZL", geo.At(0.5, 10.5)).AltitudeFt, "too far in for the sea to count")
}

func TestThePolesAreAnswered(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(-90, 0, 2800)
	published := grid{}
	for longitude := -180; longitude < 180; longitude++ {
		published[[2]int{-90, longitude}] = 12000
		published[[2]int{89, longitude}] = 1000
	}
	ground, _ := open(t, published, terrain.GroundConfig{Scenery: []string{tiles.root}})
	assert.Equal(t, 12000, ask(t, ground, "", geo.At(-90, 0)).AltitudeFt)
	assert.Equal(t, 1000, ask(t, ground, "", geo.At(90, 180)).AltitudeFt)
	_, _, err := ground.Ground(t.Context(), []geo.Point{geo.At(90, 180), geo.At(-90, -180)})
	assert.NoError(t, err)
}

// The ground under a path is the highest of it, between the points as well,
// and nothing where a part of it has no tile.
func TestTheGroundUnderAPath(t *testing.T) {
	tiles := newScenery(t)
	tiles.summit(0, 10, 100, 120, 120, 700)
	ground, _ := open(t, grid{{0, 11}: 9000}, terrain.GroundConfig{Scenery: []string{tiles.root}})
	under := func(path ...geo.Point) (float64, bool) {
		feet, found, err := ground.Ground(t.Context(), path)
		require.NoError(t, err)
		return feet, found
	}
	feet, found := under(geo.At(0.5, 10.2))
	assert.True(t, found)
	assert.InDelta(t, 100*3.28084, feet, .01)
	feet, found = under(geo.At(0.501, 10.45), geo.At(0.501, 10.55))
	assert.True(t, found)
	assert.InDelta(t, 700*3.28084, feet, .01, "a ridge between two points a minute apart")
	for _, path := range [][]geo.Point{
		nil, {geo.At(0.5, 10.5), geo.At(0.5, 11.5)}, {geo.At(math.NaN(), 10)},
		{geo.At(0.5, 10.5), geo.At(math.NaN(), 10)},
	} {
		_, found = under(path...)
		assert.False(t, found, "%v", path)
	}
}

// Every kind of number a raster is written in, its scale and offset, points
// and areas, and one coarser than the cells, whose ground between two posts is
// as high as the higher of them.
func TestEveryKindOfRaster(t *testing.T) {
	const posts = 4
	number := func(bytesEach int, value uint32) []byte {
		raw := binary.LittleEndian.AppendUint32(nil, value)
		return raw[:bytesEach]
	}
	for name, kind := range map[string]struct {
		layer layer
		one   []byte
		feet  float64
	}{
		"float":           {layer{flags: posts, bytesEach: 4}, number(4, math.Float32bits(120.5)), 121 * 3.28084},
		"int16":           {layer{flags: posts | 1, bytesEach: 2, scale: 1}, number(2, 0xFFF6), -10 * 3.28084},
		"uint16, scaled":  {layer{flags: posts | 2, bytesEach: 2, scale: 0.5, offset: -10}, number(2, 60000/100), 290 * 3.28084},
		"uint8":           {layer{flags: posts | 2, bytesEach: 1, scale: 10}, number(1, 200), 2000 * 3.28084},
		"int8":            {layer{flags: posts | 1, bytesEach: 1}, number(1, 0xFB), -5 * 3.28084},
		"int32, as areas": {layer{flags: 1, bytesEach: 4}, number(4, 1234), 1234 * 3.28084},
		"uint32":          {layer{flags: 2, bytesEach: 4}, number(4, 1234), 1234 * 3.28084},
	} {
		tiles := newScenery(t)
		kind.layer.width, kind.layer.height = 7, 5
		for range 35 {
			kind.layer.data = append(kind.layer.data, kind.one...)
		}
		tiles.put(0, 10, dsf(kind.layer))
		ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
		feet, found, err := ground.Ground(t.Context(), []geo.Point{geo.At(0.5, 10.5)})
		require.NoError(t, err)
		assert.True(t, found, "%s: %s", name, log.text.String())
		assert.InDelta(t, kind.feet, feet, .01, name)
	}

	tiles := newScenery(t)
	coarse := layer{flags: posts | 1, bytesEach: 2, width: 2, height: 2}
	for _, corner := range []uint16{0, 0, 0, 1000} {
		coarse.data = binary.LittleEndian.AppendUint16(coarse.data, corner)
	}
	tiles.put(0, 10, dsf(coarse))
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	feet, _, err := ground.Ground(t.Context(), []geo.Point{geo.At(0.5, 10.5)})
	require.NoError(t, err)
	assert.InDelta(t, 3280.84, feet, .01)
}

// The global scenery's tiles are each a DSF in a 7z. This one was made by
// 7zz 26 from a tile of these tests: 100 metres with one post of 1,234.
func TestATileInAnArchive(t *testing.T) {
	packed, err := os.ReadFile(filepath.Join("testdata", "packed.dsf"))
	require.NoError(t, err)
	tiles := newScenery(t)
	tiles.put(0, 10, packed)
	ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	feet, found, err := ground.Ground(t.Context(), []geo.Point{post(0, 10, 100, 120)})
	require.NoError(t, err)
	assert.True(t, found, log.text.String())
	assert.InDelta(t, 1234*3.28084, feet, .01)
}

// A file that cannot be read is said once, answered for by the grid, and tried
// again after a while.
func TestADamagedTileIsTheGridsUntilItCanBeRead(t *testing.T) {
	whole := dsf(metres(func(float64, float64) int16 { return 300 }))
	changed := append([]byte(nil), whole...)
	changed[len(changed)/2] ^= 0x40
	hole := dsf(metres(func(north, _ float64) int16 {
		if north == 0 {
			return -32768
		}
		return 300
	}))
	archive, err := os.ReadFile(filepath.Join("testdata", "packed.dsf"))
	require.NoError(t, err)
	for name, damaged := range map[string][]byte{
		"cut short": whole[:len(whole)/2], "a changed byte": changed, "empty": {}, "not one at all": []byte("hello, this is not a tile at all"),
		"a hole in it": hole, "an archive cut short": archive[:len(archive)/2], "no elevation": dsf(layer{bytesEach: 2, width: 9, height: 9}),
	} {
		t.Run(name, func(t *testing.T) {
			tiles := newScenery(t)
			tiles.put(0, 10, damaged)
			wait := &clock{at: time.Unix(1_800_000_000, 0)}
			ground, log := open(t, grid{{0, 10}: 4400}, terrain.GroundConfig{Scenery: []string{tiles.root}, Cache: t.TempDir(), Now: wait.now})
			over := geo.At(0.5, 10.5)
			for range 3 {
				minimum := ask(t, ground, "NZL", over)
				assert.Equal(t, contract.TerrainGrid, minimum.Basis)
				assert.Equal(t, 4400, minimum.AltitudeFt)
				_, found, err := ground.Ground(t.Context(), []geo.Point{over})
				require.NoError(t, err)
				assert.False(t, found)
			}
			wait.pass(11 * time.Minute)
			assert.Equal(t, contract.TerrainGrid, ask(t, ground, "NZL", over).Basis)
			assert.Equal(t, 1, log.count(wasRefused), "one warning, not one a try")
			tiles.put(0, 10, whole)
			assert.Equal(t, contract.TerrainGrid, ask(t, ground, "NZL", over).Basis, "not yet")
			wait.pass(11 * time.Minute)
			assert.Equal(t, contract.TerrainMinimum{AltitudeFt: 2000, Basis: contract.TerrainMesh, At: over}, ask(t, ground, "NZL", over))
		})
	}
}

// Ground beside a tile that could not be read may be beside a mountain, until
// it can be.
func TestGroundBesideADamagedTileIsMountainousUntilItIsRead(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(0, 10, 300)
	tiles.put(0, 11, []byte("a tile that is not one, long enough"))
	wait := &clock{at: time.Unix(1_800_000_000, 0)}
	ground, _ := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}, Now: wait.now})
	at := geo.At(0.5, 10.9) // 6 miles from the edge
	assert.Equal(t, 3000, ask(t, ground, "NZL", at).AltitudeFt)
	tiles.flat(0, 11, 300)
	wait.pass(11 * time.Minute)
	assert.Equal(t, 2000, ask(t, ground, "NZL", at).AltitudeFt)
}

// A reduced tile is kept on disk and read from there by the next console,
// until the scenery's file is another one or the kept one is damaged.
func TestAReducedTileIsKept(t *testing.T) {
	tiles, kept := newScenery(t), t.TempDir()
	tiles.flat(0, 10, 300)
	over := geo.At(0.5, 10.5)
	console := func() (int, *journal) {
		ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}, Cache: filepath.Join(kept, "terrain")})
		return ask(t, ground, "GBR", over).AltitudeFt, log
	}
	minimum, log := console()
	assert.Equal(t, 2000, minimum)
	assert.Equal(t, 1, log.count(wasReduced))
	minimum, log = console()
	assert.Equal(t, 2000, minimum)
	assert.Zero(t, log.count(wasReduced), "from the disk")

	// The same size and another time: another scenery's tile.
	tiles.flat(0, 10, 600)
	require.NoError(t, os.Chtimes(tiles.path(0, 10), time.Time{}, time.Now().Add(time.Hour)))
	minimum, log = console()
	assert.Equal(t, 3000, minimum)
	assert.Equal(t, 1, log.count(wasMade))
	_, log = console()
	assert.Zero(t, log.count(wasReduced))

	path := filepath.Join(kept, "terrain", "+00+010.terrain")
	whole, err := os.ReadFile(path)
	require.NoError(t, err)
	version := append([]byte(nil), whole...)
	version[7]++
	changed := append([]byte(nil), whole...)
	changed[5000] ^= 1
	for name, damaged := range map[string][]byte{
		"empty": {}, "cut short": whole[:1000], "a changed byte": changed, "another version": version,
	} {
		require.NoError(t, os.WriteFile(path, damaged, 0o644))
		minimum, log = console()
		assert.Equal(t, 3000, minimum, name)
		assert.Equal(t, 1, log.count(wasReduced), name)
		now, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, whole, now, "%s: made again", name)
	}
	left, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, left, 1, "nothing half written is left beside it")
}

func TestACacheThatCannotBeUsed(t *testing.T) {
	tiles, kept := newScenery(t), t.TempDir()
	tiles.flat(0, 10, 300)
	file := filepath.Join(kept, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	_, err := terrain.New(nil, terrain.GroundConfig{Cache: file}, nil)
	assert.ErrorContains(t, err, "is a file")
	ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}, Cache: filepath.Join(file, "below")})
	assert.Equal(t, 1, log.count("kept in memory only"))
	minimum := ask(t, ground, "", geo.At(0.5, 10.5))
	assert.True(t, minimum.Known())
}

// However many ask at once, a tile is read once, and every one of them hears
// the same.
func TestATileIsReadOnceForEverybodyAsking(t *testing.T) {
	tiles := newScenery(t)
	for _, longitude := range []int{10, 11} {
		tiles.put(0, longitude, dsf(metres(func(north, _ float64) int16 { return int16(1500 * north) })))
	}
	ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}, Cache: t.TempDir()})
	var asking sync.WaitGroup
	answers := make([]contract.TerrainMinimum, 40)
	for i := range answers {
		asking.Go(func() {
			answers[i], _ = ground.Minimum(t.Context(), contract.TerrainQuery{
				Path: []geo.Point{geo.At(0.5, 10.7), geo.At(0.5, 11.3)}, Country: "NZL"})
		})
	}
	asking.Wait()
	for _, answer := range answers {
		assert.Equal(t, answers[0], answer)
	}
	assert.True(t, answers[0].Known())
	assert.Equal(t, 2, log.count(wasReduced))
}

// hurried runs out of time as soon as its caller waits for a tile. A timer that short is
// sometimes slower than the read.
type hurried struct {
	context.Context
	waited bool
}

func (h *hurried) Done() <-chan struct{} {
	h.waited = true
	over := make(chan struct{})
	close(over)
	return over
}

func (h *hurried) Err() error {
	if h.waited {
		return context.DeadlineExceeded
	}
	return nil
}

// A caller that gives up is told so, and takes nothing from the next.
func TestACallerThatGivesUpSpoilsNothing(t *testing.T) {
	tiles := newScenery(t)
	tiles.flat(0, 10, 300)
	ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	over := []geo.Point{geo.At(0.5, 10.5)}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := ground.Minimum(gone, contract.TerrainQuery{Path: over})
	assert.ErrorIs(t, err, context.Canceled)
	assert.ErrorIs(t, ground.Load(gone, over[0], 10), context.Canceled)
	_, _, err = ground.Ground(&hurried{Context: t.Context()}, over)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	minimum := ask(t, ground, "", over...)
	assert.True(t, minimum.Known())
	assert.Equal(t, 1, log.count(wasReduced))
}

// What Load has read, nobody waits for.
func TestLoadReadsAheadOfNeed(t *testing.T) {
	tiles := newScenery(t)
	for latitude := range 3 {
		for longitude := 10; longitude < 13; longitude++ {
			tiles.flat(latitude, longitude, 300)
		}
	}
	ground, log := open(t, nil, terrain.GroundConfig{Scenery: []string{tiles.root}})
	require.NoError(t, ground.Load(t.Context(), geo.At(1.5, 11.5), 60))
	assert.Equal(t, 9, log.count(wasReduced))
	minimum := ask(t, ground, "", geo.At(1.02, 11.98))
	assert.True(t, minimum.Known())
	assert.Equal(t, 9, log.count(wasReduced))
	for _, radius := range []float64{-1, math.NaN(), 5000} {
		assert.Error(t, ground.Load(t.Context(), geo.At(1.5, 11.5), radius))
	}
	assert.Error(t, ground.Load(t.Context(), geo.Point{}, 60))
}

// Any place and any state is answered, over broken ground where a lower cell
// is often the one that needs more: at the equator and far north, over the date
// line and where the tiles stop, and at a pole, where one circle is in every
// square there is. The answer is never under the ground and the state's height.
func TestEveryPlaceIsAnswered(t *testing.T) {
	tiles, random := newScenery(t), rand.New(rand.NewPCG(3, 4))
	block := func(north, east float64) int { return int(north*6)*7 + int(east*6) }
	heights := make([]int16, 64)
	for i := range heights {
		heights[i] = int16(random.IntN(1100))
	}
	broken := dsf(metres(func(north, east float64) int16 { return heights[block(north, east)] }))
	tiles.put(0, 0, broken)
	everywhere := func(latitude, longitude int) {
		if latitude == 0 && longitude == 0 {
			return
		}
		path := tiles.path(latitude, longitude)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.Link(tiles.path(0, 0), path))
	}
	for _, latitude := range []int{-1, 0, 1, 69, 70, 71} {
		for _, longitude := range []int{178, 179, -180, -179, -1, 0, 1} {
			everywhere(latitude, longitude)
		}
	}
	for longitude := -180; longitude < 180; longitude++ {
		everywhere(89, longitude)
	}
	published := flatGrid(1000)
	ground, _ := open(t, published, terrain.GroundConfig{Scenery: []string{tiles.root}})
	countries := []string{"USA United States", "CAN Canada", "GBR United Kingdom", "NZL New Zealand", "AUS Australia", "FRA France", ""}
	asked := func(at geo.Point) {
		t.Helper()
		country := countries[random.IntN(len(countries))]
		minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{
			Path: []geo.Point{at}, Country: country, Radar: at.Ahead(random.Float64()*360, random.Float64()*80*60, time.Minute),
		})
		require.NoError(t, err)
		require.True(t, minimum.Known(), "%v for %q", at, country)
		if feet, found, err := ground.Ground(t.Context(), []geo.Point{at}); assert.NoError(t, err) && found {
			assert.GreaterOrEqual(t, float64(minimum.AltitudeFt), feet+1000, "%v for %q", at, country)
		}
	}
	for range 150 {
		latitude := []float64{0, 70}[random.IntN(2)] + random.Float64()*3.6 - 1.3
		longitude := []float64{0, 180}[random.IntN(2)] + random.Float64()*4.8 - 2.4
		asked(geo.At(latitude, math.Remainder(longitude, 360)))
	}
	for _, at := range []geo.Point{geo.At(90, 0), geo.At(89.99, 180), geo.At(89.9, -33.3), geo.At(89.2, 179.99)} {
		asked(at)
	}
}

// Hawaii is in X-Plane's demonstration areas and not in its global scenery.
func TestATileIsReadFromWhicheverFolderHasIt(t *testing.T) {
	world, demo := newScenery(t), newScenery(t)
	world.flat(0, 10, 100)
	demo.flat(0, 10, 900)
	demo.flat(0, 12, 300)
	ground, _ := open(t, grid{{0, 11}: 4000}, terrain.GroundConfig{Scenery: []string{world.root, demo.root}})

	feet, found, err := ground.Ground(t.Context(), []geo.Point{geo.At(0.5, 10.5)})
	require.NoError(t, err)
	require.True(t, found)
	assert.InDelta(t, 328, feet, 1, "the first folder's, where both have it")
	feet, found, err = ground.Ground(t.Context(), []geo.Point{geo.At(0.5, 12.5)})
	require.NoError(t, err)
	require.True(t, found)
	assert.InDelta(t, 984, feet, 1, "the second's, where only it does")
	_, found, err = ground.Ground(t.Context(), []geo.Point{geo.At(0.5, 11.5)})
	require.NoError(t, err)
	assert.False(t, found, "neither's")
}
