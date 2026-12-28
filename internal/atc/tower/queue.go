package tower

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// queuedBehind is another aircraft on the ground just ahead of this one at the
// runway it is waiting for: off the pavement but nearer it, a few lengths away.
// Every departure is decided separately, so without this check two at one hold
// line could both be told to line up. Only the first goes onto the runway (FAA
// JO 7110.65 3-9-4 is for the departure next to go).
func queuedBehind(on pavement, input contract.Input) (contract.Track, bool) {
	own, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable || own > lineMeters {
		return contract.Track{}, false
	}
	if track, ahead := aheadOnTheParallel(on, input); ahead {
		return track, true
	}
	return nearerTheRunway(on, own, input)
}

// nearerTheRunway is the same for one told by distance: own is how far this
// aircraft is from the runway.
func nearerTheRunway(on pavement, own float64, input contract.Input) (contract.Track, bool) {
	ownPosition := input.World.Ownship.Position()
	for _, track := range input.World.Tracks {
		if !track.OnGround || rolling(track) {
			continue
		}
		meters, measurable := metersFromRunway(on.runway, contract.AircraftState{
			LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg,
		})
		if !measurable || meters > own-lineAheadMeters || meters <= halfWidthMeters(on.runway) {
			// Behind or beside this one, or already on the pavement, which
			// occupant looks for.
			continue
		}
		east, north := ownPosition.OffsetMeters(track.Position())
		apart := math.Hypot(east, north)
		if apart > queueMeters {
			continue
		}
		if nearer := own - meters; apart > nearer*queueSlant {
			// Off to one side: at the next entry along the runway, which has a
			// line of its own.
			continue
		}
		return track, true
	}
	return contract.Track{}, false
}

// queuedToCross is another aircraft just ahead of one that is to cross. It is the
// line a departure waits in, but only as far as queueMeters: one farther along the
// taxiway beside the runway is past the place this one crosses at.
//
// On that taxiway everybody is as far from the runway as everybody else, and one to
// cross can be going either way along it. So one on the way to the hold line, as the
// field's diagram has it, is ahead too, unless it may itself be waiting for this one:
// two behind each other would both wait for good. One stopped at the hold line itself
// is ahead even then (firstAtTheLine).
//
// To one whose hold line is farther from the runway than it is (lineFartherOut), whoever
// is nearer the runway is behind it. Only one on its way or stopped off its nose is ahead,
// and that one has to go first: this one cannot get past it.
func queuedToCross(surface contract.Surface, on pavement, input contract.Input) (contract.Track, bool) {
	ownship := input.World.Ownship
	here := ownship.Position()
	way := wayToAnyLine(surface, on, ownship)
	farther := lineFartherOut(surface, on, way, here)
	tracks := input.World.Tracks
	for _, track := range tracks {
		at := track.Position()
		if here.SurfaceMeters(at) > queueMeters {
			continue
		}
		input.World.Tracks = []contract.Track{track}
		if farther {
			_, ahead := onTheWay(way, on, input)
			if _, over := offItsNose(on, input); ahead || over {
				return track, true
			}
			continue
		}
		if _, queued := queuedBehind(on, input); queued {
			// Told only by the way this one faces along the taxiway, the other can be
			// behind it: by distance, or coming the other way to a line this one faces
			// away from.
			if !toldByDistance(on, input) &&
				(toldByDistance(on, standingAt(at, here)) || way == nil && mayFollow(surface, on, at, here)) {
				continue
			}
			return track, true
		}
		if _, ahead := onTheWay(way, on, input); ahead && (firstAtTheLine(surface, on, track, here) || !mayFollow(surface, on, at, here)) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// lineFartherOut reports an aircraft past the end of the runway, at a hold line there or
// with its line farther from the runway than it is: the one it is on its way to, or the
// nearest where it faces none. The taxiway goes round the end, so the line of aircraft
// forms away from the runway.
func lineFartherOut(surface contract.Surface, on pavement, way []taxiSegment, here geo.Point) bool {
	if !pastTheEnd(on.runway, stateAt(here)) {
		return false
	}
	near, found := holdLineNear(surface, on.runway, here)
	line := near.Position()
	if found && line.SurfaceMeters(here) <= noseAtLineMeters {
		return true
	}
	if len(way) > 0 {
		line, found = way[0].to, true
	}
	own, measurable := metersFromRunway(on.runway, stateAt(here))
	meters, known := metersFromRunway(on.runway, stateAt(line))
	return found && measurable && known && meters > own
}

// toldByDistance reports one ahead because it is nearer the runway, whichever way
// either of them faces.
func toldByDistance(on pavement, input contract.Input) bool {
	own, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable || own > lineMeters {
		return false
	}
	_, ahead := nearerTheRunway(on, own, input)
	return ahead
}

// standingAt is one aircraft and one other, stopped, that it may be behind.
func standingAt(here, ahead geo.Point) contract.Input {
	return contract.Input{World: contract.WorldView{Ownship: stateAt(here), Tracks: []contract.Track{{
		LatitudeDeg: ahead.LatitudeDeg, LongitudeDeg: ahead.LongitudeDeg, OnGround: true, Motion: contract.MotionStopped,
	}}}}
}

// firstAtTheLine reports an aircraft stopped at a hold line, which one here cannot get
// past, whichever way it faces along its taxiway. One that would itself be told to wait
// for the aircraft here, by distance or beside the runway, is not counted.
func firstAtTheLine(surface contract.Surface, on pavement, track contract.Track, here geo.Point) bool {
	at := track.Position()
	line, found := holdLineNear(surface, on.runway, at)
	linePosition := line.Position()
	if !found || track.Motion != contract.MotionStopped || linePosition.SurfaceMeters(at) > noseAtLineMeters {
		return false
	}
	input := standingAt(at, here)
	if toldByDistance(on, input) {
		return false
	}
	nodes, _ := taxiways(surface)
	north, south := stateAt(at), stateAt(at)
	south.HeadingDeg = 180
	for _, id := range append(taxiwayAhead(surface, nodes, north), taxiwayAhead(surface, nodes, south)...) {
		node := nodes[id]
		input.World.Ownship.HeadingDeg = at.BearingTo(node.Position())
		if _, along := aheadOnTheParallel(on, input); along {
			return false
		}
	}
	return true
}

// mayFollow reports that an aircraft here may be in the line behind the one ahead.
// Which way a stopped aircraft faces is not on the picture, so every way is tried. One
// facing where the diagram shows no hold line near by is not going to cross there.
func mayFollow(surface contract.Surface, on pavement, here, ahead geo.Point) bool {
	input := standingAt(here, ahead)
	if toldByDistance(on, input) {
		return true
	}
	for _, heading := range facings(surface, on, here) {
		input.World.Ownship.HeadingDeg = heading
		way := wayToAnyLine(surface, on, input.World.Ownship)
		if way == nil {
			continue
		}
		_, onIt := onTheWay(way, on, input)
		_, along := aheadOnTheParallel(on, input)
		if onIt || along {
			return true
		}
	}
	return false
}

// facings is a heading for everything an aircraft here can be on its way to: one just
// to each side of every heading at which wayToAnyLine or taxiingToTheEnd changes.
func facings(surface contract.Surface, on pavement, here geo.Point) []float64 {
	var headings []float64
	either := func(heading, off float64) {
		for _, changes := range []float64{heading - off, heading + off} {
			headings = append(headings, math.Mod(changes-facingDeg+360, 360), math.Mod(changes+facingDeg+360, 360))
		}
	}
	if _, heading, known := departureEnd(on); known {
		either(heading+180, besideDeg)
	}
	nodes, next := taxiways(surface)
	north, south := stateAt(here), stateAt(here)
	south.HeadingDeg = 180
	for _, id := range append(taxiwayAhead(surface, nodes, north), taxiwayAhead(surface, nodes, south)...) {
		node := nodes[id]
		end := node.Position()
		either(here.BearingTo(end), 90)
		for _, to := range next[id] {
			beyond := nodes[to]
			either(end.BearingTo(beyond.Position()), sharpestTurnDeg)
		}
	}
	return headings
}

// besideRunway is a place measured from the end this departure starts at: how far
// down the runway it is, and how far to the side.
func besideRunway(on pavement, at geo.Point) (along, side float64, ok bool) {
	from, heading, ok := departureEnd(on)
	if !ok || !at.Usable() {
		return 0, 0, false
	}
	fromPosition := from.Position()
	east, north := fromPosition.OffsetMeters(at)
	radians := heading * math.Pi / 180
	return east*math.Sin(radians) + north*math.Cos(radians), east*math.Cos(radians) - north*math.Sin(radians), true
}

// taxiingToTheEnd is a departure still on the taxiway beside its runway, heading
// for the end it starts from, and how far down the runway it is. One that has
// turned to face the runway is at an entry instead.
func taxiingToTheEnd(on pavement, ownship contract.AircraftState) (along, side float64, ok bool) {
	_, heading, known := departureEnd(on)
	along, side, measured := besideRunway(on, ownship.Position())
	if !known || !measured || along <= 0 || math.Abs(side) <= halfWidthMeters(on.runway) {
		return 0, 0, false
	}
	return along, side, angleBetween(ownship.HeadingDeg, math.Mod(heading+180, 360)) <= besideDeg
}

// stillOnItsWay is a departure too far from the end of its runway to be the next
// to go, whoever is ahead of it now: others can still join the taxiway in front.
func stillOnItsWay(on pavement, ownship contract.AircraftState) bool {
	along, _, taxiing := taxiingToTheEnd(on, ownship)
	return taxiing && along > heldShortMeters
}

// aheadOnTheParallel is another aircraft ahead of this one on the taxiway beside
// the runway. Everybody there is as far from the runway as everybody else, so
// distance from it does not tell who is first.
func aheadOnTheParallel(on pavement, input contract.Input) (contract.Track, bool) {
	along, side, taxiing := taxiingToTheEnd(on, input.World.Ownship)
	if !taxiing {
		return contract.Track{}, false
	}
	_, heading, _ := departureEnd(on)
	for _, track := range input.World.Tracks {
		if !track.OnGround || rolling(track) {
			continue
		}
		if track.Motion == contract.MotionMoving && angleBetween(track.GroundTrackDeg, heading) < 90 {
			// Going the other way.
			continue
		}
		at, abreast, ok := besideRunway(on, track.Position())
		if !ok || at > along-queueAheadMeters || at < -queueMeters ||
			math.Abs(abreast-side) > onTaxiwayMeters && !turnedIn(on, along-at, abreast, side) {
			continue
		}
		return track, true
	}
	return contract.Track{}, false
}

// turnedIn is an aircraft that has left the taxiway beside the runway for an
// entry just ahead: on the same side, between the taxiway and the pavement. It
// is at the line, and one still on the taxiway behind it is not, however far
// apart along the runway the corner puts them.
func turnedIn(on pavement, ahead, abreast, side float64) bool {
	return ahead <= queueMeters && abreast*side > 0 &&
		math.Abs(abreast) > halfWidthMeters(on.runway) && math.Abs(abreast) < math.Abs(side)
}

const (
	// besideDeg is how nearly an aircraft has to face along the runway to be
	// taxiing beside it.
	besideDeg = 30.0
	// facingDeg is how far to each side of a turn that changes where an aircraft
	// is going it is tried.
	facingDeg = 0.01
	// queueMeters is how far from this aircraft the one ahead of it at the
	// same hold line can be: a few airliner lengths along the taxiway, and
	// not the next entry along the runway.
	queueMeters = 150.0
	// noseAtLineMeters is how far from a hold line the centre of an aircraft stopped
	// with its nose at it is: half an airliner's length.
	noseAtLineMeters = 20.0
	// lineMeters is how far from the runway a departure can be and still be in
	// the line for it: behind the last one that counts as at the hold line.
	lineMeters = heldShortMeters + queueMeters
	// lineAheadMeters is how much nearer the runway the aircraft ahead has to be.
	// One round the corner from the hold line can be nose to tail with the first
	// and hardly farther from the runway. Two side by side at two entries are told
	// apart by queueSlant.
	lineAheadMeters = 5.0
	// queueAheadMeters is how much nearer the end the aircraft ahead has to be on
	// the taxiway beside the runway.
	queueAheadMeters = 15.0
	// queueSlant is how much farther away than nearer the runway the aircraft
	// ahead can be. A taxiway meeting the runway at 30 degrees makes it two. The
	// entries to 24L at Los Angeles are 80 metres apart, inside queueMeters.
	queueSlant = 2.2
)
