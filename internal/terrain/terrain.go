// Package terrain is the ground: the lowest altitude a radar position may
// assign over it, and how high it is under an aircraft.
//
// It is read from the simulator's own global scenery, which is the ground the
// pilot flies over, a degree square at a time as aircraft come near. Each tile
// is reduced to the highest and lowest point of every half-minute cell and
// kept, in memory and on disk. Where the scenery has no tile, the published
// grid minimum for the square answers instead. How far from the ground and how
// high over it is each state's own rule (rules.go). Masts and buildings are not
// in the mesh, and nothing here allows for them
// (docs/architecture/terrain.md).
package terrain

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Grid is the published off-route minimum for each degree square. It is asked
// again by every question that comes near a square with no tile, so it answers
// from memory.
type Grid interface {
	// OffRouteMinimum is for the square whose south-west corner is this whole
	// degree.
	OffRouteMinimum(ctx context.Context, latitudeDeg, longitudeDeg int) (feet int, found bool, err error)
}

// GroundConfig is where the ground is read from.
type GroundConfig struct {
	// Scenery is the folders holding "Earth nav data/-50+160/-45+168.dsf", the
	// first with a tile answering for it; none is no mesh, and the grid for
	// everywhere.
	Scenery []string
	// Cache is the folder reduced tiles are kept in; empty keeps them in
	// memory only.
	Cache string
	// Now is the clock a failed tile is tried again by, and nil the real one.
	Now func() time.Time
}

// Ground answers from the mesh, and from the grid where there is none.
type Ground struct {
	grid  Grid
	tiles *shelf
}

var _ contract.Terrain = (*Ground)(nil)

// New reads nothing yet: a tile is read when somebody asks about the ground in
// it. The grid may be nil, and then a square with no tile has no minimum. A
// cache folder that cannot be made is a warning, because the ground can still
// be read without it; one that is a file is a mistake in the configuration.
func New(grid Grid, cfg GroundConfig, log *slog.Logger) (*Ground, error) {
	if log == nil {
		log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	kept := cache(cfg.Cache)
	if info, err := os.Stat(cfg.Cache); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("terrain: the cache %s is a file and not a folder", cfg.Cache)
	}
	if cfg.Cache != "" {
		if err := os.MkdirAll(cfg.Cache, 0o755); err != nil {
			log.Warn("terrain tiles are kept in memory only", "cache", cfg.Cache, "error", err)
			kept = ""
		}
	}
	return &Ground{grid: grid, tiles: &shelf{
		scenery: cfg.Scenery, cache: kept, now: cfg.Now, log: log,
		reading: make(chan struct{}, shelfReaders), held: map[square]*sheet{},
	}}, nil
}

// Minimum is the lowest altitude for the whole path, by the rule of the state
// asking: its height over the highest ground within its distance of any point,
// rounded up to a hundred feet.
//
// Every square within the distance of a point has to have said something, its
// tile or the grid. If one has neither, the whole answer is unknown, however
// much is known of the rest: what is missing could be the highest of it, and a
// minimum that skipped ground looks exactly like one that did not. A point that
// is nowhere is the same. Basis is what the part that needed the most was read
// from, so a mesh answer may have been compared with a lower grid one.
func (g *Ground) Minimum(ctx context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	rule := ruleOf(query.Country)
	if query.WithinNM > loadFurthestNM {
		return contract.TerrainMinimum{}, fmt.Errorf("terrain: the ground within %v miles cannot be looked at", query.WithinNM)
	}
	if query.WithinNM > 0 {
		rule.distanceNM, rule.rangeNM = query.WithinNM, 0
	}
	if query.AllMountainous {
		rule.allMountainous = true
	}
	circles := make([]circle, len(query.Path))
	for i, at := range query.Path {
		if !at.Usable() {
			return contract.TerrainMinimum{}, nil
		}
		circles[i] = around(at, rule.distance(at, query.Radar))
	}
	ground, err := g.survey(ctx, query.Path, rule.distanceNM+reliefNM+cellReachNM)
	if err != nil {
		return contract.TerrainMinimum{}, err
	}
	most, answer := math.Inf(-1), contract.TerrainMinimum{}
	for i, circle := range circles {
		needs, err := ground.minimum(ctx, circle, rule, most)
		if err != nil || needs.basis == contract.TerrainUnknown {
			return contract.TerrainMinimum{}, err
		}
		if needs.feet > most {
			most = needs.feet
			answer = contract.TerrainMinimum{
				AltitudeFt: int(math.Ceil(needs.feet/100)) * 100, Basis: needs.basis, At: query.Path[i],
				Mountainous: needs.mountainous,
			}
		}
	}
	return answer, nil
}

// legStepNM is how often the ground under the way between two points of a path
// is looked at: under half a cell.
const legStepNM = 0.2

// Ground is the highest ground directly under the path, including under the
// way between its points, which at cruising speed are more than a mile apart
// and a ridge is narrower than that.
func (g *Ground) Ground(ctx context.Context, path []geo.Point) (feet float64, found bool, err error) {
	var under []geo.Point
	for i, at := range path {
		if !at.Usable() {
			return 0, false, nil
		}
		under = append(under, at)
		if i+1 < len(path) && path[i+1].Usable() {
			under = appendBetween(under, at, path[i+1])
		}
	}
	if len(under) == 0 {
		return 0, false, nil
	}
	ground, err := g.survey(ctx, under, 0)
	if err != nil {
		return 0, false, err
	}
	feet = math.Inf(-1)
	for _, at := range under {
		square, cell := cellAt(at)
		tile := ground.sheets[square].tile
		if tile == nil {
			return 0, false, nil
		}
		feet = max(feet, float64(tile.highest[cell])*feetPerMetre)
	}
	return feet, true, nil
}

// appendBetween adds the points on the way from one to another, neither end
// included.
func appendBetween(to []geo.Point, from, until geo.Point) []geo.Point {
	steps := int(math.Ceil(from.DistanceNM(until) / legStepNM))
	east := math.Remainder(until.LongitudeDeg-from.LongitudeDeg, 360)
	for step := 1; step < steps; step++ {
		part := float64(step) / float64(steps)
		to = append(to, geo.At(
			from.LatitudeDeg+(until.LatitudeDeg-from.LatitudeDeg)*part,
			math.Remainder(from.LongitudeDeg+east*part, 360)))
	}
	return to
}

// between is the lowest and highest ground in the cell a point is in, and
// false where the mesh has no tile for it.
func (g *Ground) between(ctx context.Context, at geo.Point) (lowestFt, highestFt float64, found bool, err error) {
	if !at.Usable() {
		return 0, 0, false, nil
	}
	in, cell := cellAt(at)
	sheets, err := g.tiles.take(ctx, []square{in})
	if err != nil || sheets[in].tile == nil {
		return 0, 0, false, err
	}
	tile := sheets[in].tile
	return float64(tile.lowest[cell]) * feetPerMetre, float64(tile.highest[cell]) * feetPerMetre, true, nil
}

// loadFurthestNM is the most Load reads round one point, which is more tiles
// than are held at once.
const loadFurthestNM = 600

// Load reads the tiles within a distance of a point ahead of need, and returns
// when they are. One that cannot be read is logged and not an error here: the
// grid answers for it.
func (g *Ground) Load(ctx context.Context, at geo.Point, radiusNM float64) error {
	if !at.Usable() || !(radiusNM >= 0 && radiusNM <= loadFurthestNM) {
		return fmt.Errorf("terrain: %v miles round %v cannot be loaded", radiusNM, at)
	}
	_, err := g.survey(ctx, []geo.Point{at}, radiusNM)
	return err
}
