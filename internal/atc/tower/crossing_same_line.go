package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Two taxiways that come to one hold line.
//
// An aircraft stopped at the line on one of them has its nose in the way of one that comes
// along the other. It is not on that one's way (onTheWay), which ends where its nose is, and
// its middle is half its length away. Cleared across, the other stops short of it, and
// neither can go.

const (
	// noseShortMeters is how far short of the line a nose still blocks it: less than half
	// the wingspan of an airliner.
	noseShortMeters = 10.0
	// toTheLineDeg is how nearly straight at the line one still taxiing to it goes.
	toTheLineDeg = 30.0
)

// firstAtTheSameLine is an aircraft stopped at the hold line this one is to cross at, or
// taxiing to it, and nearer to it. It goes first. Only the nearer counts, and only one that
// would not itself be told to wait for this one, so that two never wait for each other.
func (m *Module) firstAtTheSameLine(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, crossing Crossing) (contract.Track, bool) {
	line, found := lineToCrossAt(surface, on, input.World.Ownship)
	if !found || crossing.Passing != nil {
		return contract.Track{}, false
	}
	here := input.World.Ownship.Position()
	own := line.SurfaceMeters(here)
	for _, track := range input.World.Tracks {
		at := track.Position()
		meters := line.SurfaceMeters(at)
		if !track.OnGround || flightOf(track) == input.Flight.ID || meters >= own {
			continue
		}
		stopped := track.Motion == contract.MotionStopped && meters <= m.halfLengthMeters(ctx, track.AircraftType)+noseShortMeters
		coming := track.Motion == contract.MotionMoving && !rolling(track) && angleBetween(track.GroundTrackDeg, at.BearingTo(line)) <= toTheLineDeg
		if !stopped && !coming {
			continue
		}
		view := standingAt(at, here)
		view.World.Ownship.HeadingDeg = at.BearingTo(line)
		if _, waits := queuedToCross(surface, on, view); waits {
			continue
		}
		return track, true
	}
	return contract.Track{}, false
}

// lineToCrossAt is the hold line an aircraft is on its way to. Where the field's diagram does
// not show which, as for one still turning onto another taxiway, it is the nearest on its side
// of the runway.
func lineToCrossAt(surface contract.Surface, on pavement, ownship contract.AircraftState) (geo.Point, bool) {
	here := ownship.Position()
	if way := wayToAnyLine(surface, on, ownship); len(way) > 0 && sideOf(on.runway, way[0].to) == sideOf(on.runway, here) {
		return way[0].to, true
	}
	line, found := holdLineNear(surface, on.runway, here)
	return line.Position(), found
}

// halfLengthMeters is from the middle of an aircraft, where its position is taken to be, to
// its nose. One of a type with no published length is an ordinary airliner.
func (m *Module) halfLengthMeters(ctx context.Context, designator string) float64 {
	if m.sizes == nil {
		return noseAtLineMeters
	}
	size, known := m.sizes.AircraftSize(ctx, strings.TrimSpace(designator))
	if !known || size.LengthFt <= 0 {
		return noseAtLineMeters
	}
	return size.LengthFt * 0.3048 / 2
}
