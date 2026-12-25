package contract

import (
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Predicting a loss of separation between two aircraft.
//
// The geometry is the same for every radar position: project both aircraft
// ahead, each changing level toward the one it was assigned, and look for a
// moment inside both minima. The lateral minimum is each position's, three
// miles in a terminal area and five en route (FAA JO 7110.65 5-5-4), and so is
// everything done about a predicted loss.

const (
	// verticalMinimumFt is 4-5-1's minimum up to and including FL410, and
	// verticalMinimumHighFt the one above it.
	verticalMinimumFt     = 1000
	verticalMinimumHighFt = 2000
	rvsmCeilingFt         = 41000
	// assumedRateFpm is how fast an aircraft is taken to climb or descend
	// toward its assigned level. It decides when a level is reached, not
	// whether.
	assumedRateFpm = 2000.0
	// separationSample is how finely a projection is stepped.
	separationSample = 10 * time.Second
)

// VerticalMinimumFt is the vertical separation two levels need between them
// (FAA JO 7110.65 4-5-1): a thousand feet, and two thousand above FL410.
func VerticalMinimumFt(a, b float64) float64 {
	if a > rvsmCeilingFt || b > rvsmCeilingFt {
		return verticalMinimumHighFt
	}
	return verticalMinimumFt
}

// LevelAfter is an altitude after flying toward a target for a while.
func LevelAfter(fromFt, targetFt float64, elapsed time.Duration) float64 {
	step := assumedRateFpm * elapsed.Minutes()
	if targetFt > fromFt {
		return math.Min(targetFt, fromFt+step)
	}
	return math.Max(targetFt, fromFt-step)
}

// SameWay reports two tracks within forty-five degrees of each other: aircraft
// in trail rather than crossing.
func SameWay(a, b float64) bool {
	difference := math.Mod(math.Abs(a-b), 360)
	if difference > 180 {
		difference = 360 - difference
	}
	return difference < 45
}

// Separation is the lateral minimum a position applies between two aircraft.
type Separation struct {
	LateralNM float64
}

// Loss is the first predicted moment two aircraft are inside both minima.
type Loss struct {
	// After is how long from now, and zero for two already in trail inside the
	// lateral minimum.
	After time.Duration
	// Miles is how far apart they are then, and FeetAt the other's level.
	Miles  float64
	FeetAt float64
}

// LossWith predicts whether an aircraft flying toward targetFt loses
// separation with another inside the horizon (FAA JO 7110.65 5-5-4, 4-5-1).
//
// Both fly straight at their present speed and track, and each changes level
// toward the one it has been assigned. A moment inside both minima is a loss
// only where the two are not already moving apart vertically, so an aircraft
// leaving a level it shares with another is not refused the level that
// separates it.
func (s *Separation) LossWith(ownship AircraftState, targetFt float64, other Track, otherTargetFt float64,
	horizon time.Duration) (Loss, bool) {

	// Two aircraft in trail and already inside the lateral minimum stay
	// together on one route, even where small heading differences make their
	// straight-line projections drift apart. Their final levels therefore have
	// to be separated vertically (5-5-4, 4-5-1).
	if SameWay(ownship.HeadingDeg, other.GroundTrackDeg) {
		ownshipPosition := ownship.Position()
		miles := ownshipPosition.DistanceNM(other.Position())
		if miles < s.LateralNM &&
			math.Abs(targetFt-otherTargetFt) < VerticalMinimumFt(targetFt, otherTargetFt) {
			return Loss{Miles: miles, FeetAt: otherTargetFt}, true
		}
	}
	own := Projected{FromFt: ownship.AltitudeFtMSL, TargetFt: targetFt, Path: ownship.Straight()}
	theirs := Projected{FromFt: other.AltitudeFtMSL, TargetFt: otherTargetFt, Path: other.Straight()}
	return s.LossBetween(own, theirs, horizon)
}

// Path is where an aircraft will be after flying for a while.
type Path func(elapsed time.Duration) geo.Point

// Projected is one aircraft of a pair as it is expected to be flown: the way it
// goes, and the level it changes toward.
type Projected struct {
	FromFt, TargetFt float64
	Path             Path
}

// Straight is an aircraft holding its track and speed.
func (s *AircraftState) Straight() Path {
	return s.Ahead
}

// Straight is a track holding its own.
func (t *Track) Straight() Path {
	return func(elapsed time.Duration) geo.Point {
		position := t.Position()
		return position.Ahead(t.GroundTrackDeg, t.GroundspeedKts, elapsed)
	}
}

// LossBetween is LossWith for aircraft whose way ahead is known better than a
// straight line, such as one on a base that is about to turn onto its final.
func (s *Separation) LossBetween(own, other Projected, horizon time.Duration) (Loss, bool) {
	for elapsed := time.Duration(0); elapsed <= horizon; elapsed += separationSample {
		gap, ownFt, otherFt := own.gapTo(other, elapsed)
		next, _, _ := own.gapTo(other, elapsed+separationSample)
		if gap >= VerticalMinimumFt(ownFt, otherFt) || next > gap {
			continue
		}
		ownPath := own.Path(elapsed)
		if miles := ownPath.DistanceNM(other.Path(elapsed)); miles < s.LateralNM {
			return Loss{After: elapsed, Miles: miles, FeetAt: otherFt}, true
		}
	}
	return Loss{}, false
}

// gapTo is the height between two aircraft after a while, and each one's level.
func (p *Projected) gapTo(other Projected, elapsed time.Duration) (gap, ownFt, otherFt float64) {
	ownFt, otherFt = LevelAfter(p.FromFt, p.TargetFt, elapsed), LevelAfter(other.FromFt, other.TargetFt, elapsed)
	return math.Abs(ownFt - otherFt), ownFt, otherFt
}

// Unsafe proximity.
//
// A safety alert is for an aircraft "in a position/altitude that, in your
// judgment, places it in unsafe proximity to" another (FAA JO 7110.65 2-1-6).
// That is closer than a predicted loss of separation, which a controller
// resolves with an ordinary turn, level or speed.
//
// The order gives no figures, because it is a judgement. These are this
// console's: half the lateral minimum, half the vertical one, and the time a
// crew needs to hear the alert, answer it and move the aircraft.

// Proximity is how near two aircraft are in danger of each other, where a
// position works.
type Proximity struct {
	LateralNM float64
	Horizon   time.Duration
}

var (
	// TerminalProximity is half of three miles.
	TerminalProximity = Proximity{LateralNM: 1.5, Horizon: 40 * time.Second}
	// EnRouteProximity is half of five miles, and looks further ahead: two
	// aircraft at cruise close at about fifteen miles a minute, and one of them
	// takes most of a minute to climb or descend out of the way.
	EnRouteProximity = Proximity{LateralNM: 2.5, Horizon: 75 * time.Second}
)

const (
	unsafeSample = 2 * time.Second
	// unsafeOfMinimum is the share of the vertical minimum inside which two
	// converging aircraft are in danger: 500 feet, and 1,000 above FL410.
	unsafeOfMinimum = 0.5
	// unsafeClosingKts is how fast two aircraft have to be closing to count as
	// converging; two on the finals of parallel runways are close without it.
	// unsafeAlongsideNM and alongsideOfMinimum are too close even without
	// closing, as when one overtakes another on the same final.
	// unsafePartingKts is how fast two open once they are past each other.
	unsafeClosingKts   = 20.0
	unsafeAlongsideNM  = 0.5
	alongsideOfMinimum = 0.8
	unsafePartingKts   = 60.0
)

// Unsafe predicts two aircraft coming into unsafe proximity if each carries on
// as it is going.
func (p *Proximity) Unsafe(own, other Projected) (Loss, bool) {
	for elapsed := time.Duration(0); elapsed <= p.Horizon; elapsed += unsafeSample {
		gap, ownFt, otherFt := own.gapTo(other, elapsed)
		minimum := VerticalMinimumFt(ownFt, otherFt)
		ownPath := own.Path(elapsed)
		miles := ownPath.DistanceNM(other.Path(elapsed))
		ownLater := own.Path(elapsed + unsafeSample)
		after := ownLater.DistanceNM(other.Path(elapsed + unsafeSample))
		closingKts := (miles - after) / unsafeSample.Hours()
		converging := gap < unsafeOfMinimum*minimum && miles < p.LateralNM && closingKts >= unsafeClosingKts
		alongside := gap < alongsideOfMinimum*minimum && miles < unsafeAlongsideNM && closingKts > -unsafePartingKts
		if converging || alongside {
			return Loss{After: elapsed, Miles: miles, FeetAt: otherFt}, true
		}
	}
	return Loss{}, false
}

// WorkedThroughOther reports that a pair is to be worked through the other
// aircraft, so that only one of the two is moved. If both were moved, each
// could be turned into the other's new path. Of two going the same way the one
// behind is moved; otherwise the flight IDs decide it, so that both askings
// agree.
func WorkedThroughOther(flightID string, own AircraftState, other Track) bool {
	if SameWay(own.HeadingDeg, other.GroundTrackDeg) {
		ownPosition := own.Position()
		east, north := ownPosition.OffsetMeters(other.Position())
		ownTrack, theirTrack := own.HeadingDeg*math.Pi/180, other.GroundTrackDeg*math.Pi/180
		ahead := east*(math.Sin(ownTrack)+math.Sin(theirTrack)) + north*(math.Cos(ownTrack)+math.Cos(theirTrack))
		if ahead != 0 {
			return ahead < 0
		}
	}
	return other.FlightID < flightID
}
