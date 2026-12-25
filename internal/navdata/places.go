package navdata

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PlacesSource is what Places reads: the airports, the fixes and the
// variation. *Dataset is one.
type PlacesSource interface {
	Airport(ctx context.Context, icao string) (*Airport, bool, error)
	Fix(ctx context.Context, ident string, nearLatitude, nearLongitude float64) (Fix, bool, error)
	Variation(ctx context.Context, latitude, longitude float64) (float64, bool, error)
}

// placesTimeout bounds each lookup a flying aircraft makes.
const placesTimeout = 2 * time.Second

// holdShortMatchM is how close to a runway's holding position a taxi route's
// point must be to be taken for it, where the route has none closer.
const holdShortMatchM = 30.0

// onHoldLineM is how much further from a holding position the end of a route may
// be than an earlier point and still be the one it is held at.
const onHoldLineM = 1.0

// Places is the simulator's data as an aircraft the console flies needs it
// (motion.Places): runway ends, fixes, procedures resolved to positions and
// true courses, where along a taxi route each runway's hold short is, and the
// magnetic variation.
type Places struct {
	source PlacesSource
}

// NewPlaces is Places over a source.
func NewPlaces(source PlacesSource) *Places { return &Places{source: source} }

var _ motion.Places = (*Places)(nil)

// Runway is a runway end at an airport: Threshold the end's position, CourseDeg
// the true bearing from that end to the runway's other end (motion.BearingDeg),
// ElevationFt the airport's, LengthM from end to end. Idents are compared
// through contract.NormalizeRunway. False when the airport, the runway or its
// other end is unknown.
func (p *Places) Runway(airport, ident string) (motion.Runway, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), placesTimeout)
	defer cancel()

	apt, ok, err := p.source.Airport(ctx, airport)
	if !ok || err != nil {
		return motion.Runway{}, false
	}

	for _, rw := range apt.Surface.Runways {
		if len(rw.Ends) != 2 {
			continue
		}
		var end, other contract.RunwayEnd
		for i, e := range rw.Ends {
			if contract.NormalizeRunway(e.Ident) == contract.NormalizeRunway(ident) {
				end = e
				other = rw.Ends[1-i]
				break
			}
		}
		if end.Ident == "" {
			continue
		}

		threshold := motion.At(end.LatitudeDeg, end.LongitudeDeg)
		far := motion.At(other.LatitudeDeg, other.LongitudeDeg)
		return motion.Runway{
			Ident:       end.Ident,
			Threshold:   threshold,
			CourseDeg:   motion.BearingDeg(threshold, far),
			ElevationFt: apt.ElevationFt,
			LengthM:     motion.DistanceNM(threshold, far) * motion.MetresPerNM,
		}, true
	}
	return motion.Runway{}, false
}

// Fix is the source's fix nearest `near`.
func (p *Places) Fix(ident string, near motion.Point) (motion.Point, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), placesTimeout)
	defer cancel()

	fix, ok, err := p.source.Fix(ctx, ident, near.LatitudeDeg, near.LongitudeDeg)
	if !ok || err != nil {
		return motion.Point{}, false
	}
	return motion.At(fix.LatitudeDeg, fix.LongitudeDeg), true
}

// Procedure is the airport's procedure whose Ident equals name
// (case-insensitive), flown off runway: procedure.Path(runway, "") resolved leg
// by leg into motion.Leg. A leg with a Fix gets the fix's position and HasFix;
// a fix that cannot be found makes the whole procedure false. CourseDeg is the
// published magnetic course plus Variation at the airport, wrapped to [0, 360),
// and only where the leg publishes one (CourseDeg != 0). Missed-approach legs
// are left out. False when there is no such procedure or it has no legs.
func (p *Places) Procedure(airport, name, runway string) ([]motion.Leg, bool) {
	return p.procedureLegs(airport, name, func(proc *contract.Procedure) []contract.ProcedureLeg {
		return proc.Path(runway, "")
	})
}

// ApproachFrom is the approach's legs from a fix on it to the runway, resolved
// as Procedure resolves them: from the transition named for the fix where there
// is one, and otherwise from whichever passes it. False where none does.
func (p *Places) ApproachFrom(airport, name, runway, fix string) ([]motion.Leg, bool) {
	return p.procedureLegs(airport, name, func(proc *contract.Procedure) []contract.ProcedureLeg {
		for _, transition := range append([]string{fix, ""}, proc.Transitions...) {
			legs := proc.Path(runway, transition)
			at := slices.IndexFunc(legs, func(leg contract.ProcedureLeg) bool { return strings.EqualFold(leg.Fix, fix) })
			if at >= 0 {
				return legs[at:]
			}
		}
		return nil
	})
}

// MissedApproach is an approach's published missed approach at an airport,
// resolved as Procedure resolves the approach itself. False where the
// approach publishes none.
func (p *Places) MissedApproach(airport, name, _ string) ([]motion.Leg, bool) {
	return p.procedureLegs(airport, name, (*contract.Procedure).MissedApproach)
}

// procedureLegs is the legs pick chooses from a named procedure, as positions
// and true courses.
func (p *Places) procedureLegs(airport, name string, pick func(*contract.Procedure) []contract.ProcedureLeg) ([]motion.Leg, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), placesTimeout)
	defer cancel()

	apt, ok, err := p.source.Airport(ctx, airport)
	if !ok || err != nil {
		return nil, false
	}

	var proc *contract.Procedure
	for i := range apt.Procedures {
		if strings.EqualFold(apt.Procedures[i].Ident, name) {
			proc = &apt.Procedures[i]
			break
		}
	}
	if proc == nil {
		return nil, false
	}

	airportPos := motion.At(apt.LatitudeDeg, apt.LongitudeDeg)
	variation, _, _ := p.source.Variation(ctx, airportPos.LatitudeDeg, airportPos.LongitudeDeg)

	path := pick(proc)
	if len(path) == 0 {
		return nil, false
	}

	out := make([]motion.Leg, 0, len(path))
	for _, leg := range path {
		mLeg := motion.Leg{
			Path:         leg.Path,
			AltitudeFt:   float64(leg.AltitudeFt),
			AltitudeRule: leg.AltitudeRule,
		}
		if leg.CourseDeg != 0 {
			mLeg.CourseDeg = motion.Wrap360(float64(leg.CourseDeg) + variation)
		}
		if ident := strings.TrimSpace(leg.Fix); ident != "" {
			// The airport is in no fix or navaid file, and an arrival may end
			// on it, with a VM leg naming the field itself.
			fixPos, ok := airportPos, strings.EqualFold(ident, apt.ICAO)
			if !ok {
				fixPos, ok = thresholdNamed(apt.Surface.Runways, ident)
			}
			if !ok {
				fixPos, ok = p.Fix(ident, airportPos)
			}
			if !ok {
				return nil, false
			}
			mLeg.Fix = fixPos
			mLeg.HasFix = true
		}
		out = append(out, mLeg)
	}
	return out, true
}

// thresholdNamed is the runway end an approach writes as a fix, "RW23". Almost
// none is in a file of fixes, and one that is may be another airport's, so it
// is looked up on the airport's own runways.
func thresholdNamed(runways []contract.Runway, ident string) (motion.Point, bool) {
	name, named := strings.CutPrefix(strings.ToUpper(ident), "RW")
	if !named {
		return motion.Point{}, false
	}
	for _, runway := range runways {
		for _, end := range runway.Ends {
			if contract.NormalizeRunway(end.Ident) == contract.NormalizeRunway(name) {
				return motion.At(end.LatitudeDeg, end.LongitudeDeg), true
			}
		}
	}
	return motion.Point{}, false
}

// HoldShort is, for each runway named in order, the point of route at that
// runway's holding position: the route point nearest a surface node of kind
// contract.SurfaceRunwayHold naming either end of that runway, within
// holdShortMatchM metres of it. Of two points equally near, the first is where
// the aircraft stops. Runways with no such point are left out. An unknown
// airport gives nil.
//
// It is the nearest rather than the first within reach, because a route passes
// junctions metres from hold lines it never takes, and an aircraft stopped
// short of its own hold line is never handed to Tower.
//
// A route that ends at a hold line of the runway is held there, though it taxies
// over another on the way: Los Angeles's Bravo runs through one of 25R's a mile
// from the end. One that crosses the runway first is held before it crosses.
func (p *Places) HoldShort(airport string, route []motion.Point, runways []string) []motion.Point {
	ctx, cancel := context.WithTimeout(context.Background(), placesTimeout)
	defer cancel()
	apt, ok, err := p.source.Airport(ctx, airport)
	if !ok || err != nil {
		return nil
	}
	var out []motion.Point
	for _, name := range runways {
		// Every holding position of the pavement, whichever end it is named by:
		// a runway has a hold line at each taxiway that meets it.
		ends := pavementEnds(apt.Surface.Runways, name)
		var holds []motion.Point
		for _, node := range apt.Surface.Nodes {
			if node.Kind == contract.SurfaceRunwayHold && ends[contract.NormalizeRunway(node.Runway)] {
				holds = append(holds, motion.At(node.LatitudeDeg, node.LongitudeDeg))
			}
		}
		nearest, stop, found := holdShortMatchM, 0, false
		for i, point := range route {
			metres := nearestM(point, holds)
			if metres < nearest {
				nearest, stop, found = metres, i, true
			}
		}
		if !found {
			continue
		}
		last := len(route) - 1
		if nearestM(route[last], holds) <= nearest+onHoldLineM && !crosses(apt.Surface.Runways, name, route[stop:]) {
			stop = last
		}
		out = append(out, route[stop])
	}
	return out
}

// nearestM is how far p is from the nearest of holds, in metres.
func nearestM(p motion.Point, holds []motion.Point) float64 {
	nearest := math.Inf(1)
	for _, hold := range holds {
		nearest = min(nearest, motion.DistanceNM(p, hold)*motion.MetresPerNM)
	}
	return nearest
}

// crosses is whether a route goes from one side of a runway, named by either
// end, to the other.
func crosses(runways []contract.Runway, name string, route []motion.Point) bool {
	for _, runway := range runways {
		if len(runway.Ends) != 2 || !pavementEnds([]contract.Runway{runway}, name)[contract.NormalizeRunway(runway.Ends[0].Ident)] {
			continue
		}
		a := motion.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
		b := motion.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg)
		for _, point := range route[1:] {
			if math.Signbit(motion.CrossTrackNM(a, b, point)) != math.Signbit(motion.CrossTrackNM(a, b, route[0])) {
				return true
			}
		}
	}
	return false
}

// pavementEnds is the normalized names of both ends of the runway one end of
// which is named, or that name alone where no runway has it.
func pavementEnds(runways []contract.Runway, name string) map[string]bool {
	wanted := contract.NormalizeRunway(name)
	ends := map[string]bool{wanted: true}
	for _, runway := range runways {
		for _, end := range runway.Ends {
			if contract.NormalizeRunway(end.Ident) == wanted {
				for _, other := range runway.Ends {
					ends[contract.NormalizeRunway(other.Ident)] = true
				}
			}
		}
	}
	return ends
}

// Variation is the source's variation at a point, east positive; 0 where it
// has none.
func (p *Places) Variation(at motion.Point) float64 {
	ctx, cancel := context.WithTimeout(context.Background(), placesTimeout)
	defer cancel()

	v, ok, err := p.source.Variation(ctx, at.LatitudeDeg, at.LongitudeDeg)
	if !ok || err != nil {
		return 0
	}
	return v
}

// exitBeyondM is how far past a runway's holding position an exit route
// ends: clear of the runway by Tower's measure, on the taxiway.
const exitBeyondM = 100.0

// exitAheadM and exitWithinM bound which holding positions an aircraft rolling
// out turns off at: at least exitAheadM ahead of it along the runway, room for
// the turn at exit speed, and within exitWithinM of it. Both are measured from
// the aircraft, so a hold behind it cannot win as the nearest.
const (
	exitAheadM  = 30.0
	exitWithinM = 2500.0
)

// exitMaxTurnDeg is the sharpest turn off the runway an aircraft rolling out
// takes: a turn-off angled for landings the other way points back up the
// runway.
const exitMaxTurnDeg = 120.0

// Exit is the way off a runway for an aircraft rolling out on it at position,
// heading along the runway at headingDeg (true): [onto..., hold, beyond],
// where hold is one of the runway's holding positions (a
// contract.SurfaceRunwayHold node of the same pavement, by either end, as
// HoldShort matches them), onto is the way from the runway to it and beyond is
// exitBeyondM metres past hold along the taxiway leaving it (exitAlong), with
// the taxiway's nodes on the way; where the diagram draws no taxiway away from
// the runway there, it is exitBeyondM on the bearing from abeam to hold.
//
//   - onto is the taxiway the diagram draws between the runway and the hold
//     (exitOnto): the node where it leaves the runway, then the nodes on to
//     the hold. Where the diagram draws none, it is abeam, the point on the
//     runway's centreline nearest the hold.
//   - The exit is where onto leaves the runway, not the hold: a turn-off
//     angled toward the rollout puts its hold well down the runway from where
//     the taxiway starts. Exits are taken in order of distance from the
//     aircraft to that point, among those at least exitAheadM ahead of it on
//     headingDeg and within exitWithinM, whose taxiway leaves the runway
//     within exitMaxTurnDeg of headingDeg; where two holds share that point, as
//     the two sides of a taxiway crossing the runway do, the nearer hold.
//   - With no exit ahead, the hold nearest the aircraft within reach is taken
//     instead, and the route is [hold, beyond], so it turns off where it is
//     rather than going back up the runway.
//   - No airport, runway or candidate hold: nil.
func (p *Places) Exit(airport, runway string, position motion.Point, headingDeg float64) []motion.Point {
	ctx, cancel := context.WithTimeout(context.Background(), placesTimeout)
	defer cancel()

	apt, ok, err := p.source.Airport(ctx, airport)
	if !ok || err != nil {
		return nil
	}

	var rw contract.Runway
	for _, r := range apt.Surface.Runways {
		if len(r.Ends) != 2 {
			continue
		}
		for _, end := range r.Ends {
			if contract.NormalizeRunway(end.Ident) == contract.NormalizeRunway(runway) {
				rw = r
				break
			}
		}
		if rw.Ends != nil {
			break
		}
	}
	if rw.Ends == nil {
		return nil
	}

	endA := motion.At(rw.Ends[0].LatitudeDeg, rw.Ends[0].LongitudeDeg)
	endB := motion.At(rw.Ends[1].LatitudeDeg, rw.Ends[1].LongitudeDeg)

	ends := pavementEnds(apt.Surface.Runways, runway)
	nose := motion.Destination(position, headingDeg, 1)
	withinNM := exitWithinM / motion.MetresPerNM

	var (
		best      contract.SurfaceNode
		bestOnto  []motion.Point
		bestDist  = withinNM
		bestHold  float64
		found     bool
		near      contract.SurfaceNode
		nearDist  = withinNM
		foundNear bool
	)
	for _, node := range apt.Surface.Nodes {
		if node.Kind != contract.SurfaceRunwayHold || !ends[contract.NormalizeRunway(node.Runway)] {
			continue
		}
		hold := motion.At(node.LatitudeDeg, node.LongitudeDeg)
		if d := motion.DistanceNM(position, hold); d <= nearDist {
			near, nearDist, foundNear = node, d, true
		}
		onto := exitOnto(apt.Surface, node, endA, endB)
		if onto == nil {
			onto = []motion.Point{motion.Destination(endA, motion.BearingDeg(endA, endB), motion.AlongTrackNM(endA, endB, hold))}
		}
		if motion.AlongTrackNM(position, nose, onto[0])*motion.MetresPerNM < exitAheadM {
			continue
		}
		turnOff := hold
		if len(onto) > 1 {
			turnOff = onto[1]
		}
		if math.Abs(motion.AngleDiff(headingDeg, motion.BearingDeg(onto[0], turnOff))) > exitMaxTurnDeg {
			continue
		}
		d, h := motion.DistanceNM(position, onto[0]), motion.DistanceNM(position, hold)
		tie := found && math.Abs(d-bestDist)*motion.MetresPerNM < 1
		if (tie && h < bestHold) || (!tie && d <= bestDist) {
			best, bestOnto, bestDist, bestHold, found = node, onto, d, h, true
		}
	}
	if !found {
		if !foundNear {
			return nil
		}
		best = near
	}
	hold := motion.At(best.LatitudeDeg, best.LongitudeDeg)

	off := exitAlong(apt.Surface, best, endA, endB)
	if off == nil {
		abeam := motion.Destination(endA, motion.BearingDeg(endA, endB), motion.AlongTrackNM(endA, endB, hold))
		off = []motion.Point{motion.Destination(hold, motion.BearingDeg(abeam, hold), exitBeyondM/motion.MetresPerNM)}
	}
	if !found {
		return append([]motion.Point{hold}, off...)
	}
	return append(append(bestOnto, hold), off...)
}

// exitOntoMaxM bounds how far exitOnto walks from a hold back to the runway,
// and exitOntoRunwayM how near this runway's centreline a runway node must be
// to be where the taxiway leaves it, rather than another runway it crosses.
const (
	exitOntoMaxM    = 600.0
	exitOntoRunwayM = 50.0
)

// exitOnto is the taxiway the diagram draws from the runway to the holding
// position from, in the order an aircraft leaving the runway drives it: the
// node where it leaves the runway pavement (one an OnRunway edge touches,
// within exitOntoRunwayM of the centreline), then the nodes on to from, from
// itself left out. It walks back from the hold over edges an aircraft could
// drive toward it, never runway edges, at each node to the straightest one that
// brings it nearer the centreline, for at most exitOntoMaxM; nil where that
// reaches no runway node.
func exitOnto(surface contract.Surface, from contract.SurfaceNode, endA, endB motion.Point) []motion.Point {
	nodes := make(map[string]contract.SurfaceNode, len(surface.Nodes))
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	onRunway := map[string]bool{}
	for _, edge := range surface.Edges {
		if edge.OnRunway {
			onRunway[edge.From], onRunway[edge.To] = true, true
		}
	}
	point := func(n contract.SurfaceNode) motion.Point { return motion.At(n.LatitudeDeg, n.LongitudeDeg) }
	offRunway := func(p motion.Point) float64 { return math.Abs(motion.CrossTrackNM(endA, endB, p)) }

	var back []motion.Point
	at, heading, left := from, math.NaN(), exitOntoMaxM/motion.MetresPerNM
	visited := map[string]bool{from.ID: true}
	for !onRunway[at.ID] || offRunway(point(at))*motion.MetresPerNM > exitOntoRunwayM {
		var next contract.SurfaceNode
		bestTurn, found := math.Inf(1), false
		for _, edge := range surface.Edges {
			if edge.OnRunway {
				continue
			}
			var other string
			switch {
			case edge.To == at.ID:
				other = edge.From
			case edge.From == at.ID && !edge.OneWay:
				other = edge.To
			default:
				continue
			}
			candidate, known := nodes[other]
			if !known || visited[other] || offRunway(point(candidate)) >= offRunway(point(at)) {
				continue
			}
			turn := 0.0
			if !math.IsNaN(heading) {
				turn = math.Abs(motion.AngleDiff(heading, motion.BearingDeg(point(at), point(candidate))))
			}
			if turn < bestTurn {
				next, bestTurn, found = candidate, turn, true
			}
		}
		if !found {
			return nil
		}
		left -= motion.DistanceNM(point(at), point(next))
		if left < 0 {
			return nil
		}
		heading = motion.BearingDeg(point(at), point(next))
		visited[next.ID] = true
		back = append(back, point(next))
		at = next
	}
	if len(back) == 0 {
		return nil
	}
	onto := make([]motion.Point, len(back))
	for i, p := range back {
		onto[len(back)-1-i] = p
	}
	return onto
}

// exitAlong is the way on from a runway's holding position along the taxiway
// the diagram draws there, for exitBeyondM: the nodes passed and the point
// exitBeyondM along, or nil where no taxiway leaves the hold away from the
// runway. At each node it keeps to the straightest edge that still takes it
// further from the centreline, and never onto runway pavement. It follows the
// taxiway because an aircraft that stops off its centreline cannot join the
// route Ground gives it.
func exitAlong(surface contract.Surface, from contract.SurfaceNode, endA, endB motion.Point) []motion.Point {
	nodes := make(map[string]contract.SurfaceNode, len(surface.Nodes))
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	point := func(n contract.SurfaceNode) motion.Point { return motion.At(n.LatitudeDeg, n.LongitudeDeg) }
	offRunway := func(p motion.Point) float64 { return math.Abs(motion.CrossTrackNM(endA, endB, p)) }

	var out []motion.Point
	at, heading, left := from, math.NaN(), exitBeyondM/motion.MetresPerNM
	visited := map[string]bool{from.ID: true}
	for left > 0 {
		var next contract.SurfaceNode
		bestTurn, found := math.Inf(1), false
		for _, edge := range surface.Edges {
			if edge.OnRunway {
				continue
			}
			var other string
			switch {
			case edge.From == at.ID:
				other = edge.To
			case edge.To == at.ID && !edge.OneWay:
				other = edge.From
			default:
				continue
			}
			candidate, known := nodes[other]
			if !known || visited[other] || offRunway(point(candidate)) <= offRunway(point(at)) {
				continue
			}
			turn := 0.0
			if !math.IsNaN(heading) {
				turn = math.Abs(motion.AngleDiff(heading, motion.BearingDeg(point(at), point(candidate))))
			}
			if turn < bestTurn {
				next, bestTurn, found = candidate, turn, true
			}
		}
		if !found {
			break
		}
		length := motion.DistanceNM(point(at), point(next))
		heading = motion.BearingDeg(point(at), point(next))
		if length >= left {
			return append(out, motion.Destination(point(at), heading, left))
		}
		out = append(out, point(next))
		left -= length
		visited[next.ID] = true
		at = next
	}
	return out
}
