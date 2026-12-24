package tower

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// occupant is what surveillance can see on the pavement.
//
// An aircraft passing over the runway well above it is not on it. Height was
// once left out because nothing here knew the field elevation, which erred
// toward holding aircraft short; it erred toward sending them around too. Into
// Toronto POE604 circled the field at its capture level for fifteen minutes
// and Tower sent POE2616 and AC252 around for "traffic on the runway" (#1188).
// Where the elevation is unknown every track still counts.
func (m *Module) occupant(ctx context.Context, runway contract.Runway, input contract.Input) (contract.Track, bool) {
	elevation, known := m.fieldElevation(ctx, input)
	return occupantAt(runway, input, elevation, known)
}

// occupantAhead is what is on the pavement in the way of a departure lined up
// and waiting: occupant, less the aircraft on the ground behind it.
//
// An aircraft lined up behind this one, or stopped at the hold line it entered
// from, is not in the way of its takeoff roll. Counted, it held this one, and
// this one held it: at San Diego three departures were told to line up and wait
// on 27, each saw the others on the runway, and none was cleared for eleven
// minutes while every arrival was sent around. Of two lined up at the same
// spot the flight ID decides, so exactly one of them goes.
func (m *Module) occupantAhead(ctx context.Context, on pavement, input contract.Input) (contract.Track, bool) {
	elevation, known := m.fieldElevation(ctx, input)
	from, heading, ok := departureEnd(on)
	if !ok {
		return occupantAt(on.runway, input, elevation, known)
	}
	radians := heading * math.Pi / 180
	along := func(p geo.Point) float64 {
		fromPosition := from.Position()
		east, north := fromPosition.OffsetMeters(p)
		return east*math.Sin(radians) + north*math.Cos(radians)
	}
	own := along(input.World.Ownship.Position())
	for _, track := range input.World.Tracks {
		meters, measurable := metersFromRunway(on.runway, contract.AircraftState{
			LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg,
		})
		if !measurable || meters > occupiedMeters || holdingShort(on.runway, track, meters) || overflying(track, elevation, known) {
			continue
		}
		if track.OnGround && !rolling(track) {
			behind := along(track.Position()) - own
			if behind < -sameSpotMeters || (behind <= sameSpotMeters && flightOf(track) > input.Flight.ID) {
				continue
			}
		}
		return track, true
	}
	return contract.Track{}, false
}

func occupantAt(runway contract.Runway, input contract.Input, elevationFt float64, known bool) (contract.Track, bool) {
	for _, track := range input.World.Tracks {
		if overflying(track, elevationFt, known) {
			continue
		}
		position := contract.AircraftState{
			LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg,
		}
		meters, measurable := metersFromRunway(runway, position)
		if !measurable || meters > occupiedMeters {
			continue
		}
		if holdingShort(runway, track, meters) {
			continue
		}
		return track, true
	}
	return contract.Track{}, false
}

// sameSpotMeters is how close along the runway two aircraft are when neither
// is behind the other: less than an airliner's length.
const sameSpotMeters = 30.0

// flightOf is the flight a track is, or its track ID where it carries none.
func flightOf(track contract.Track) string {
	if track.FlightID != "" {
		return track.FlightID
	}
	return track.ID
}

// overflyingAboveFieldFt is how high above the field an airborne target is
// flying over the runway rather than on or about to be on it. A departure
// 1,000 feet up is miles past every distance 3-10-3 asks of it, and the
// circuit is flown at this height.
const overflyingAboveFieldFt = 1000

// overflying is an airborne target too high above the field to be using the
// runway it is over.
func overflying(track contract.Track, elevationFt float64, known bool) bool {
	return known && !track.OnGround && track.AltitudeFtMSL-elevationFt > overflyingAboveFieldFt
}

// holdingClearanceMeters is how far beyond the edge of the pavement a stopped
// aircraft has to be before it is waiting at a holding point rather than on the
// runway.
const holdingClearanceMeters = 20.0

// holdingShort is an aircraft stopped clear of the pavement: one waiting at a
// holding point, which is where an aircraft that has not been given the runway
// is supposed to be.
//
// occupiedMeters is wide on purpose, to catch an aircraft on the runway edge
// and one about to enter, and a moving one inside it still counts. A stopped
// one beyond the edge is the opposite: into Hanoi VJ156 was waiting at a
// crossing 2.2 km down 11R, 54 metres from a centreline of a 45-metre runway,
// and AC21 calling ready at the threshold was told "hold short, traffic on the
// runway" (T39). A runway that publishes no width is measured as forty-five
// metres, the commonest width there is.
func holdingShort(runway contract.Runway, track contract.Track, metersFromCentreline float64) bool {
	if track.Motion != contract.MotionStopped {
		return false
	}
	return metersFromCentreline > halfWidthMeters(runway)+holdingClearanceMeters
}

// Traffic on final is an aircraft that will be on this runway before one
// cleared onto it now could be off it.
const (
	// finalMeters is three miles: at a typical approach speed, about the
	// time a departure needs to line up, roll and lift off.
	finalMeters = 5556
	// finalLateralMeters is how far off the extended centreline an aircraft
	// can be and still be lined up for the runway.
	finalLateralMeters = 450
	// finalAlignedDeg is how far its track can differ from the runway's and
	// still be heading down it.
	finalAlignedDeg = 30
)

// onFinal is the nearest airborne aircraft lined up for either end of this
// runway inside three miles, and how far it is from the threshold.
//
// A departure is not cleared in front of it and a crossing is not put in its
// path: an arrival must not cross the landing threshold until a departure on
// the same runway is airborne and past the end (FAA JO 7110.65 3-9-6), and the
// runway authority cannot see it, because nobody here cleared it. At Ottawa a
// DH8D was on a one-mile final to 14, lined up and descending through 700 feet,
// and the aircraft holding short of 14 was told "cleared for takeoff".
func onFinal(runway contract.Runway, input contract.Input) (contract.Track, float64, bool) {
	if len(runway.Ends) != 2 {
		return contract.Track{}, 0, false
	}
	best, bestMeters, found := contract.Track{}, 0.0, false
	for i := range runway.Ends {
		track, meters, inbound := finalTo(runway.Ends[i], runway.Ends[1-i], input, finalMeters, finalLateralMeters)
		if inbound && (!found || meters < bestMeters) {
			best, bestMeters, found = track, meters, true
		}
	}
	return best, bestMeters, found
}

// Opposite direction: an arrival on final to the far end of a departure's
// runway is coming straight at it, and closes at both their speeds.
const (
	// opposingFinalMeters is ten miles: a departure rolling toward an arrival
	// is not cleared while the arrival is inside it.
	opposingFinalMeters = 10 * 1852.0
	// opposingLateralMeters is wider than finalLateralMeters because an
	// arrival ten miles out is lined up less exactly than one at three.
	opposingLateralMeters = 1852.0
)

// departureFinal is the traffic that holds a departure on this pavement: an
// arrival inside three miles of either end, as onFinal, or one inside ten
// miles of the end the departure rolls toward. At San Diego the runway in use
// turned from 27 to 09 with arrivals still on final to 27, and a departure was
// cleared off 09 toward an A321 three miles out, which Departure then had to
// turn away with a traffic alert.
func departureFinal(on pavement, input contract.Input) (contract.Track, float64, bool) {
	if track, meters, inbound := onFinal(on.runway, input); inbound {
		return track, meters, true
	}
	from, _, ok := departureEnd(on)
	if !ok {
		return contract.Track{}, 0, false
	}
	for _, end := range on.runway.Ends {
		if contract.NormalizeRunway(end.Ident) != contract.NormalizeRunway(from.Ident) {
			return finalTo(end, from, input, opposingFinalMeters, opposingLateralMeters)
		}
	}
	return contract.Track{}, 0, false
}

// arrivalToDepartureEnd is the nearest arrival lined up to land on the end a
// departure on this pavement rolls from, within maxMeters of it: the traffic
// that will want the runway the departure is waiting on.
func arrivalToDepartureEnd(on pavement, input contract.Input, maxMeters float64) (contract.Track, float64, bool) {
	from, _, ok := departureEnd(on)
	if !ok {
		return contract.Track{}, 0, false
	}
	for _, end := range on.runway.Ends {
		if contract.NormalizeRunway(end.Ident) != contract.NormalizeRunway(from.Ident) {
			return finalTo(from, end, input, maxMeters, opposingLateralMeters)
		}
	}
	return contract.Track{}, 0, false
}

// finalTo is the nearest airborne aircraft lined up to land at threshold,
// heading toward far, within maxMeters of it and lateral of its centreline.
func finalTo(threshold, far contract.RunwayEnd, input contract.Input, maxMeters, lateral float64) (contract.Track, float64, bool) {
	thresholdPosition := threshold.Position()
	axisX, axisY := thresholdPosition.OffsetMeters(far.Position())
	length := math.Hypot(axisX, axisY)
	if length == 0 {
		return contract.Track{}, 0, false
	}
	unitX, unitY := axisX/length, axisY/length
	landing := math.Mod(math.Atan2(unitX, unitY)*180/math.Pi+360, 360)
	best, bestMeters, found := contract.Track{}, 0.0, false
	for _, track := range input.World.Tracks {
		if track.OnGround || track.Motion != contract.MotionMoving {
			continue
		}
		position := contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg}
		at := position.Position()
		if !at.Usable() {
			continue
		}
		x, y := thresholdPosition.OffsetMeters(track.Position())
		along := x*unitX + y*unitY
		across := math.Abs(x*unitY - y*unitX)
		if along >= 0 || -along > maxMeters || across > lateral {
			// On the runway side of the threshold, too far out, or off
			// the centreline.
			continue
		}
		difference := math.Abs(math.Mod(track.GroundTrackDeg-landing+540, 360) - 180)
		if difference > finalAlignedDeg {
			continue
		}
		if !found || -along < bestMeters {
			best, bestMeters, found = track, -along, true
		}
	}
	return best, bestMeters, found
}

// landingSequenceMeters is how far out an arrival ahead on the same final is
// still the one landing first: any distance this aircraft is behind it, up to
// twenty miles.
const landingSequenceMeters = 20 * 1852.0

// landingAhead is an arrival on the same final as this aircraft and nearer the
// threshold it is landing at: the aircraft landing first, airborne still.
//
// Into Chengdu AC21 was cleared to land on 20R nine miles out while 3U8768
// was on a two-mile final to the same runway. The runway was clear and nobody
// held it, because 3U8768 was simulator traffic and not one of this console's
// aircraft. It landed, rolled out slowly, and AC21 was sent around from two
// miles (T35). Under ICAO procedure a landing clearance is not issued until the
// preceding landing aircraft has vacated (ICAO Doc 4444 7.10). The aircraft
// behind is told to continue, and cleared when the runway is free.
func landingAhead(on pavement, input contract.Input) (contract.Track, float64, bool) {
	best, bestMeters, ahead := contract.Track{}, 0.0, false
	_, arrivals := arrivalsAhead(on, input)
	for _, arrival := range arrivals {
		if !ahead || arrival.out < bestMeters {
			best, bestMeters, ahead = arrival.track, arrival.out, true
		}
	}
	return best, bestMeters, ahead
}

// inTrailMeters is how close behind an arrival still in the air another one
// cannot land: a mile, half a minute at approach speed, and a landed airliner
// takes longer than that to leave the runway (FAA JO 7110.65 3-10-3).
// inTrailFt is how far above or below it is another aircraft's business.
const (
	inTrailMeters = 1852.0
	inTrailFt     = 1000.0
)

// tooCloseBehind is the arrival this one is too close behind to land after,
// once it is on a three-mile final. Farther out than that Approach's spacing
// may still open, and the aircraft is told to continue.
//
// Into Los Angeles on 8 December DAL996 was told "continue, traffic three mile
// final" 0.4 miles behind SKW5390, and the two flew down to the threshold of
// 06L together. Only an aircraft on the pavement sent an arrival around, and
// SKW5390 was not on it until DAL996 was over it (T55).
func tooCloseBehind(on pavement, input contract.Input) (contract.Track, bool) {
	ownOut, arrivals := arrivalsAhead(on, input)
	if ownOut > finalMeters {
		return contract.Track{}, false
	}
	for _, arrival := range arrivals {
		if ownOut-arrival.out < inTrailMeters &&
			math.Abs(arrival.track.AltitudeFtMSL-input.World.Ownship.AltitudeFtMSL) <= inTrailFt {
			return arrival.track, true
		}
	}
	return contract.Track{}, false
}

// arrivalOut is an airborne arrival and how far it is from the threshold.
type arrivalOut struct {
	track contract.Track
	out   float64
}

// arrivalsAhead is how far out on the final this aircraft is, and every
// arrival on it nearer the threshold.
func arrivalsAhead(on pavement, input contract.Input) (float64, []arrivalOut) {
	threshold, far, found := ends(on)
	if !found {
		return 0, nil
	}
	thresholdPosition := threshold.Position()
	axisX, axisY := thresholdPosition.OffsetMeters(far.Position())
	length := math.Hypot(axisX, axisY)
	ownshipPosition := input.World.Ownship.Position()
	if length == 0 || !ownshipPosition.Usable() {
		return 0, nil
	}
	unitX, unitY := axisX/length, axisY/length
	landing := math.Mod(math.Atan2(unitX, unitY)*180/math.Pi+360, 360)
	ownX, ownY := thresholdPosition.OffsetMeters(input.World.Ownship.Position())
	ownOut := -(ownX*unitX + ownY*unitY)
	var arrivals []arrivalOut
	for _, track := range input.World.Tracks {
		if track.OnGround || track.Motion != contract.MotionMoving {
			continue
		}
		x, y := thresholdPosition.OffsetMeters(track.Position())
		out := -(x*unitX + y*unitY)
		across := math.Abs(x*unitY - y*unitX)
		if out <= 0 || out >= ownOut || out > landingSequenceMeters || across > finalLateralMeters {
			// Over the runway already, behind this aircraft, too far out, or
			// off the centreline.
			continue
		}
		if math.Abs(math.Mod(track.GroundTrackDeg-landing+540, 360)-180) > finalAlignedDeg {
			continue
		}
		arrivals = append(arrivals, arrivalOut{track: track, out: out})
	}
	return ownOut, arrivals
}
