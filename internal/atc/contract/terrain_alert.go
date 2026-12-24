package contract

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An aircraft about to come too close to the ground.
//
// A safety alert for terrain is a first priority for whoever sees it (FAA JO
// 7110.65 2-1-2, 2-1-6), and what there is to see is the same from every seat:
// the aircraft flown on as it is going, and the ground under that path. So it
// is worked out here, as unsafe proximity between two aircraft is
// (separation.go), and what comes back is a verdict and its numbers. Whether
// the aircraft is the position's to warn, the words, and whether it has been
// told already are the role's.
//
// To use it, a role:
//
//   - fills in a TerrainWatch on a position report of an aircraft on its
//     frequency, and looks before deciding anything else. An alert is said
//     alone and the rest waits for the next report;
//   - sets Landing for one cleared for an approach or to land, with the
//     Runway, and LevelFt to the level it last assigned, so a descent about
//     to stop there is not an alert. Path is for an aircraft known to be about
//     to turn, such as one on a base;
//   - on TerrainUnsafe says its alert, once, and keeps that it did. On
//     TerrainClear it forgets that, and the next one is said. TerrainClose and
//     TerrainUnwatched change nothing.
//
// Which words depends on who is navigating (ICAO Doc 4444 15.7.4.2). An
// aircraft on a heading a radar position gave it is told to climb at once to a
// safe level, which is Terrain.Minimum, with a new heading if it needs one. Any
// other is told of the warning and to check its altitude, which is all Tower
// ever says. A role says only numbers it has.
//
// No order gives the figures: Doc 4444 15.7.4 leaves them to the state and the
// FAA calls it a judgement. These are this console's, and they lean toward
// saying nothing, because an alert on every landing is one nobody hears:
//
//   - 40 seconds ahead, and 15 for an aircraft landing: New Zealand's (AIP ENR
//     1.6). On an approach the descent is meant to go on, and 40 seconds of it
//     is most of what is left.
//   - 300 feet over the ground, and 100 landing: the clearance the cockpit's
//     own warning has to leave an aircraft descending in a terminal area and on
//     an approach (FAA TSO-C151b). The ground here is the highest in its
//     half-mile cell. On ANZ115's way into Queenstown that read a median of 170
//     feet above what was under the aircraft and 1,100 at the 95th percentile,
//     so the real clearance is already larger than the figure.
//   - Nothing within a mile of the runway, where every landing and every
//     takeoff is close to the ground.
//   - Nothing for one landing and no lower than 200 feet a mile to the
//     threshold, within three miles of it or on its final. Three degrees is 318,
//     four reds on the PAPI about 265, and 179 is the slope an instrument
//     approach's obstacles are kept under (34 to 1, FAA Order 8260.3), so an
//     aircraft above it is where the approach or the circuit puts it, whatever
//     the hill beside it does to the cell. ANZ115 came down Queenstown's
//     approach on 15 December 240 feet below the top of the cell it was over,
//     on the glidepath and 580 feet above the ground.
//   - Nothing for one climbing at 300 feet a minute or more: it is doing what
//     the alert would ask. A climb toward ground it will not clear is therefore
//     not seen here; the heading it was given is what has to be right.
//   - Nor for one just off the runway, which is about to climb and whose rate
//     does not show it for a second or two: not landing, within that mile, under
//     300 feet over the field and not sinking at 300 feet a minute. Flown on at
//     the rate it lifts off with, every jet is at twenty feet a mile and a half
//     past the runway, and ANZ115 was warned out of Christchurch on 16 December.

const (
	terrainHorizon        = 40 * time.Second
	terrainLandingHorizon = 15 * time.Second
	terrainMarginFt       = 300.0
	terrainLandingFt      = 100.0
	terrainClimbingFpm    = 300.0
	terrainAlertSample    = 2 * time.Second

	terrainRunwayNM = 1.0
	// terrainPatternNM is how far out a circuit or a circling approach goes,
	// and beyond it an aircraft is only where it should be on a final: within
	// a mile of the centreline, thirty degrees of its course, and fifteen miles
	// of the threshold.
	terrainPatternNM      = 3.0
	terrainFinalNM        = 15.0
	terrainFinalLateralNM = 1.0
	terrainFinalTrackDeg  = 30.0
	terrainPathFtPerNM    = 200.0

	// An alert is over when the aircraft clears by twice the margin for half
	// as long again, and is a little further above the path's floor, so that
	// one flying along the edge of it is told once.
	terrainClearMargin  = 2.0
	terrainClearHorizon = 1.5
	terrainClearPath    = 1.25
)

// TerrainWatch is one aircraft looked at against the ground.
type TerrainWatch struct {
	Aircraft AircraftState
	// Path is the way it is expected to go. Nil is straight on along its track.
	Path Path
	// LevelFt is the altitude it was cleared to, where it will stop descending.
	// Zero is none.
	LevelFt float64
	// Runway is the one it is landing at, or is near. Nil is none.
	Runway *TerrainRunway
	// Landing is cleared for an approach to Runway, or to land on it.
	Landing bool
}

// TerrainRunway is where an aircraft is meant to come down to the ground.
type TerrainRunway struct {
	// Threshold is the end it lands at, and End the other one.
	Threshold, End geo.Point
	ElevationFt    float64
}

// Lined reports an aircraft lined up with the runway, on its final or over it
// until the far end, and how far beside its centreline it is.
//
// Two parallels can both be that: they are often closer together than a final is
// wide, and the threshold of one a mile past the other's. The one the aircraft is
// using is the one it is less beside, and a role with several to choose from
// takes that.
func (r *TerrainRunway) Lined(aircraft AircraftState) (besideNM float64, lined bool) {
	east, north := r.Threshold.OffsetMeters(r.End)
	length := math.Hypot(east, north)
	if length == 0 {
		return 0, false
	}
	x, y := r.Threshold.OffsetMeters(aircraft.Position())
	along := (x*east + y*north) / length
	besideNM = math.Abs(x*north-y*east) / length / geo.MetersPerNauticalMile
	off := normalizeBearing((&TerrainWatch{Aircraft: aircraft}).trackDeg() - degrees(math.Atan2(east, north)))
	return besideNM, along < length && besideNM <= terrainFinalLateralNM && math.Abs(off) <= terrainFinalTrackDeg
}

// TerrainVerdict is what a look found.
type TerrainVerdict string

const (
	// TerrainUnwatched is no answer: no port, an error, or no mesh under it.
	TerrainUnwatched TerrainVerdict = ""
	// TerrainClear is no ground anywhere near, which ends an earlier alert.
	TerrainClear TerrainVerdict = "clear"
	// TerrainClose is neither: no reason for an alert, and no end to one.
	TerrainClose TerrainVerdict = "close"
	// TerrainUnsafe is an alert.
	TerrainUnsafe TerrainVerdict = "unsafe"
)

// TerrainFound is the verdict, and for an unsafe one the first moment of it.
type TerrainFound struct {
	Verdict TerrainVerdict
	// After is how long from now, AboveFt how far over the ground the aircraft
	// would be then (negative is below it), GroundFt the ground's height above
	// sea level and At where.
	After    time.Duration
	AboveFt  float64
	GroundFt float64
	At       geo.Point
}

// Look flies the aircraft on as it is going and measures it against the ground.
func (w *TerrainWatch) Look(ctx context.Context, terrain Terrain) TerrainFound {
	aircraftPosition := w.Aircraft.Position()
	if terrain == nil || !aircraftPosition.Usable() {
		return TerrainFound{}
	}
	if w.Aircraft.OnGround {
		return TerrainFound{Verdict: TerrainClear}
	}
	horizon, marginFt := terrainHorizon, terrainMarginFt
	if w.Landing {
		horizon, marginFt = terrainLandingHorizon, terrainLandingFt
	}
	clearFt := marginFt * terrainClearMargin
	var ahead []terrainMoment
	lowest := math.Inf(1)
	for elapsed := time.Duration(0); elapsed.Seconds() <= horizon.Seconds()*terrainClearHorizon; elapsed += terrainAlertSample {
		moment := terrainMoment{after: elapsed, at: w.path()(elapsed), altitudeFt: w.altitudeAfter(elapsed)}
		ahead = append(ahead, moment)
		lowest = min(lowest, moment.altitudeFt)
	}
	// Nearly always there is nothing near, and one question says so.
	points := make([]geo.Point, 0, len(ahead))
	for _, moment := range ahead {
		points = append(points, moment.at)
	}
	highest, found, err := terrain.Ground(ctx, points)
	if err != nil {
		return TerrainFound{}
	}
	if found && lowest-highest >= clearFt {
		return TerrainFound{Verdict: TerrainClear}
	}

	climbing := w.Aircraft.VerticalSpeedFpm >= terrainClimbingFpm || w.liftingOff(ahead[0])
	verdict, meshed := TerrainClear, false
	for _, moment := range ahead {
		groundFt, known, err := terrain.Ground(ctx, []geo.Point{moment.at})
		if err != nil {
			return TerrainFound{}
		}
		if !known {
			// No alert from it, and no word that it is clear either.
			verdict = TerrainClose
			continue
		}
		meshed = true
		above := moment.altitudeFt - groundFt
		if moment.after <= horizon && above < marginFt && !climbing && !w.expected(moment, terrainPathFtPerNM) {
			return TerrainFound{Verdict: TerrainUnsafe, After: moment.after, AboveFt: above, GroundFt: groundFt, At: moment.at}
		}
		if above < clearFt && !w.expected(moment, terrainPathFtPerNM*terrainClearPath) {
			verdict = TerrainClose
		}
	}
	if !meshed {
		return TerrainFound{}
	}
	return TerrainFound{Verdict: verdict}
}

// liftingOff reports an aircraft low over the runway it is leaving, and not
// coming back down to it.
func (w *TerrainWatch) liftingOff(now terrainMoment) bool {
	return !w.Landing && w.expected(now, terrainPathFtPerNM) &&
		now.altitudeFt < w.Runway.ElevationFt+terrainMarginFt &&
		w.Aircraft.VerticalSpeedFpm > -terrainClimbingFpm
}

// terrainMoment is where an aircraft will be, and how high.
type terrainMoment struct {
	after      time.Duration
	at         geo.Point
	altitudeFt float64
}

// trackDeg is the way it is moving: its track, or its heading where the radar
// has none yet.
func (w *TerrainWatch) trackDeg() float64 {
	if w.Aircraft.GroundTrackKnown {
		return w.Aircraft.GroundTrackDeg
	}
	return w.Aircraft.HeadingDeg
}

func (w *TerrainWatch) path() Path {
	if w.Path != nil {
		return w.Path
	}
	return func(elapsed time.Duration) geo.Point {
		aircraftPosition := w.Aircraft.Position()
		return aircraftPosition.Ahead(w.trackDeg(), w.Aircraft.GroundspeedKts, elapsed)
	}
}

// altitudeAfter is the altitude after flying on at the same rate, stopping at
// the cleared level on the way down to it. One already through it is not
// stopping.
func (w *TerrainWatch) altitudeAfter(elapsed time.Duration) float64 {
	from := w.Aircraft.AltitudeFtMSL
	after := from + w.Aircraft.VerticalSpeedFpm*elapsed.Minutes()
	if w.LevelFt > 0 && from >= w.LevelFt {
		return max(after, w.LevelFt)
	}
	return after
}

// expected reports a place where being near the ground is how a runway is
// used: over it and just off its ends, and for one landing the approach to it,
// down to a floor that rises with the distance.
func (w *TerrainWatch) expected(moment terrainMoment, floorFtPerNM float64) bool {
	if w.Runway == nil {
		return false
	}
	east, north := w.Runway.Threshold.OffsetMeters(w.Runway.End)
	x, y := w.Runway.Threshold.OffsetMeters(moment.at)
	length := math.Hypot(east, north)
	// How far past the threshold along the runway, and how far to its side.
	along, across := 0.0, math.Hypot(x, y)
	if length > 0 {
		along, across = (x*east+y*north)/length, math.Abs(x*north-y*east)/length
	}
	beyond := along - min(max(along, 0), length)
	if math.Hypot(beyond, across) <= terrainRunwayNM*geo.MetersPerNauticalMile {
		return true
	}
	outNM := math.Hypot(x, y) / geo.MetersPerNauticalMile
	if !w.Landing || moment.altitudeFt-w.Runway.ElevationFt < outNM*floorFtPerNM {
		return false
	}
	if outNM <= terrainPatternNM {
		return true
	}
	course := degrees(math.Atan2(east, north))
	return length > 0 && along < 0 && outNM <= terrainFinalNM &&
		across <= terrainFinalLateralNM*geo.MetersPerNauticalMile &&
		math.Abs(normalizeBearing(w.trackDeg()-course)) <= terrainFinalTrackDeg
}
