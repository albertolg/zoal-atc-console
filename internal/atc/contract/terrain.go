package contract

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The ground, and the lowest altitude a radar position may assign over it.
//
// While an IFR aircraft flies a heading it was given, the controller and not
// the pilot keeps it clear of the ground (ICAO Doc 4444 8.6.5.2; FAA JO 7110.65
// 5-6-1), and an aircraft cleared down the published route or procedure has
// that procedure's own altitudes. So a position asks this before it gives a
// heading, or an altitude to an aircraft flying one, and never about a
// published route (docs/architecture/terrain.md).
//
// How far from the ground and how high over it is each state's published rule,
// and lives with the data in internal/terrain. What a position does with the
// answer is its own: raise the altitude, wait, turn the other way, or give no
// vector at all.

// TerrainBasis is what a terrain answer was read from.
type TerrainBasis string

const (
	// TerrainUnknown is no answer: no mesh and no grid over the point. A
	// position that gets it does what it did before there was a port.
	TerrainUnknown TerrainBasis = ""
	// TerrainMesh is the simulator's own elevation, the ground the pilot
	// flies over.
	TerrainMesh TerrainBasis = "mesh"
	// TerrainGrid is the published minimum for the degree square, used where
	// the mesh has no tile. It is one number for sixty miles, so it is never
	// better evidence than an altitude published for the place itself, such as
	// a sector altitude.
	TerrainGrid TerrainBasis = "grid"
)

// TerrainQuery asks for the lowest altitude that keeps an aircraft clear of the
// ground all the way along a path.
type TerrainQuery struct {
	// Path is every point the aircraft will be at; one point is a question
	// about that point.
	Path []geo.Point
	// Country is the state the position asking belongs to, whose distances and
	// heights apply: StationView.Country.
	Country string
	// Radar is where the antenna is, for a terminal position working from one:
	// its airport. Some states allow a smaller distance near it. The zero Point
	// is a position that sees through several radars at once, as a centre does.
	Radar geo.Point
	// WithinNM is how far round each point to look instead of the state's own
	// distance, for a question about a whole area rather than a way to fly.
	// Zero is the state's.
	WithinNM float64
	// AllMountainous gives all of the ground the state's height for mountainous
	// ground, whether it is or not. A position that goes below an altitude
	// published for the place asks this: the published one allows for the masts
	// on the flat ground between the mountains, and the mesh has none.
	AllMountainous bool
}

// TerrainMinimum is the answer.
type TerrainMinimum struct {
	// AltitudeFt is above sea level, rounded up to a hundred. A flight level is
	// compared with it through AircraftState.AboveSeaFt.
	AltitudeFt int
	Basis      TerrainBasis
	// At is the point of the path that needs it, so a position can tell ground
	// under the aircraft from ground further on.
	At geo.Point
	// Mountainous is whether the ground that needs it was given a height for
	// mountainous ground. It never is in a state with one height for all ground.
	Mountainous bool
}

// Known reports whether there is an answer at all.
func (m *TerrainMinimum) Known() bool { return m.Basis != TerrainUnknown }

// Terrain is the ground port.
type Terrain interface {
	// Minimum is the lowest altitude for the whole path: the highest any point
	// of it needs.
	Minimum(ctx context.Context, query TerrainQuery) (TerrainMinimum, error)
	// Ground is the highest ground directly under a path, in feet above sea
	// level. found is false where the mesh has no tile for one of its points:
	// the grid is an altitude to fly and says nothing about the ground.
	Ground(ctx context.Context, path []geo.Point) (feet float64, found bool, err error)
}

const (
	// vectorReaction is how long an aircraft flies on before it starts to turn:
	// the instruction said and the pilot's response.
	vectorReaction = 12 * time.Second
	// vectorTurnDegPerSecond is a standard rate turn, and vectorBankDeg the
	// most bank an airliner takes on vectors, which is the slower of the two
	// above about 170 knots.
	vectorTurnDegPerSecond = 3.0
	vectorBankDeg          = 25.0
	// terrainSample is how often a path is looked at: a mile at 360 knots, and
	// the minima look three miles and more around each point.
	terrainSample = 10 * time.Second
)

// UnplannedVector is how far ahead a heading is checked where the position has
// nothing planned that ends it.
const UnplannedVector = 3 * time.Minute

// Vectored is the way an aircraft goes once it is told to fly a true heading:
// on as it is while the instruction is said and answered, round the short way
// at the rate it turns at, then along the heading. The wind is not in it: the
// minima look three miles and more to each side.
func (s *AircraftState) Vectored(trueHeadingDeg float64) Path {
	from := s.HeadingDeg
	if s.GroundTrackKnown {
		from = s.GroundTrackDeg
	}
	speed := s.GroundspeedKts
	turn := normalizeBearing(math.Mod(trueHeadingDeg-from, 360))
	rate := vectorTurnRate(speed)
	turning := time.Duration(math.Abs(turn) / rate * float64(time.Second))
	position := s.Position()
	begins := position.Ahead(from, speed, vectorReaction)
	return func(elapsed time.Duration) geo.Point {
		if elapsed <= vectorReaction {
			position := s.Position()
			return position.Ahead(from, speed, elapsed)
		}
		at, heading, left := begins, from, min(elapsed-vectorReaction, turning)
		for left > 0 {
			step := min(left, time.Second)
			change := math.Copysign(rate*step.Seconds(), turn)
			at = at.Ahead(heading+change/2, speed, step)
			heading += change
			left -= step
		}
		if straight := elapsed - vectorReaction - turning; straight > 0 {
			at = at.Ahead(trueHeadingDeg, speed, straight)
		}
		return at
	}
}

// vectorTurnRate is degrees a second: standard rate, or what the bank allows
// where the aircraft is too fast for it.
func vectorTurnRate(groundspeedKts float64) float64 {
	if groundspeedKts <= 0 {
		return vectorTurnDegPerSecond
	}
	metresPerSecond := groundspeedKts * geo.MetersPerNauticalMile / 3600
	banked := degrees(9.80665 * math.Tan(radians(vectorBankDeg)) / metresPerSecond)
	return min(vectorTurnDegPerSecond, banked)
}

// For is the points of a path flown for a while, close enough together to ask
// the terrain about, both ends included.
func (p Path) For(horizon time.Duration) []geo.Point {
	points := make([]geo.Point, 0, int(horizon/terrainSample)+2)
	for elapsed := time.Duration(0); elapsed < horizon; elapsed += terrainSample {
		points = append(points, p(elapsed))
	}
	return append(points, p(max(horizon, 0)))
}

// MinimumClimbFtPerNM is the gradient every instrument departure is held to
// where none steeper is published (AIM 5-2-9). It is what an aircraft is taken
// to climb at where the ground depends on it, and not the rate separation
// assumes, which is faster than some climb.
const MinimumClimbFtPerNM = 200.0

// ClimbedTo is the altitude an aircraft climbing toward a level has reached
// after a while at that gradient.
func (s *AircraftState) ClimbedTo(levelFt float64, elapsed time.Duration) float64 {
	return max(s.AltitudeFtMSL, min(levelFt, s.AltitudeFtMSL+s.GroundspeedKts*elapsed.Hours()*MinimumClimbFtPerNM))
}
