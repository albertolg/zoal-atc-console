package ground

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A departure already in line for its runway when the field changes runways keeps it.
//
// Sent to the new one, it goes back past everybody behind it and round the field, for
// longer than the line takes to go. It is moved all the same where the field now uses
// the other end of that runway, or the wind there is too much behind it.

const (
	// lineGapMeters is the most between two aircraft of one line, from centre to centre.
	lineGapMeters = 150.0
	// lineKts is faster than an aircraft moves up in a line.
	lineKts = 10.0
	// besideWayMeters is how far from the way an aircraft in line on it is.
	besideWayMeters = 25.0
	// keptTailwindKts is the most wind behind a runway kept in use: FAA JO 7110.65 3-5-1
	// allows five knots, and the field turns at once above it.
	keptTailwindKts = 5.0
	// staleWind is how old a report of the wind may be to keep a runway by.
	staleWind = 90 * time.Minute

	eventRunwayKeptInLine = "ground.runway_kept_in_line"
)

// runwayKeptInLine is a departure left in line for its runway, and the one the field
// changed to.
type runwayKeptInLine struct {
	Runway string `json:"runway"`
	InUse  string `json:"inUse"`
}

// keepsRunway reports a departure that keeps its runway although the field now uses
// another. Once kept it stays so while the line moves up, and the wind is looked at
// again on every report.
func (m *Module) keepsRunway(ctx context.Context, rec *recorder, state State, input contract.Input, now string) bool {
	taxi := *state.Taxi
	field, _ := m.field(ctx, input)
	if field == nil || !m.stillUsable(ctx, input, field, taxi.FieldRunway) {
		return false
	}
	if sameRunway(taxi.KeptFrom, now) {
		return true
	}
	if !inLine(field, taxi, input) {
		return false
	}
	rec.Add(eventRunwayKeptInLine, runwayKeptInLine{Runway: taxi.FieldRunway, InUse: now})
	return true
}

// stillUsable reports a runway end departures may go on using next to the field's new
// ones: the field uses not its other end, and the wind is known and not too much behind
// it.
func (m *Module) stillUsable(ctx context.Context, input contract.Input, field *diagram, end string) bool {
	runway, charted := field.surface.FindRunway(end)
	if !charted || len(runway.Ends) != 2 {
		return false
	}
	from, to := runway.Ends[0], runway.Ends[1]
	if sameRunway(to.Ident, end) {
		from, to = to, from
	}
	used, known, err := m.configuration.InUse(ctx, input.Station.Facility, contract.RunwayQuery{Operation: contract.RunwayForField})
	if err != nil || !known {
		return false
	}
	ends := slices.Concat([]string{used.Runway}, used.Arrivals, used.Landing, used.Departing)
	if slices.ContainsFunc(ends, func(ident string) bool { return sameRunway(ident, to.Ident) }) {
		return false
	}
	observation, fresh := contract.FreshObservation(ctx, m.weather, input, staleWind)
	start := from.Position()
	return fresh && -observation.Wind.HeadwindOn(start.BearingTo(to.Position())) <= keptTailwindKts
}

// inLine reports an aircraft at its runway, or behind others on its way that reach from
// there back to it with no gap.
func inLine(field *diagram, taxi TaxiInstruction, input contract.Input) bool {
	if inRunwayQueue(field, taxi, input.World.Ownship) {
		return true
	}
	here := input.World.Ownship.Position()
	way := make([]geo.Point, 0, len(taxi.Path))
	for _, id := range taxi.Path {
		way = append(way, field.placeOf(id))
	}
	own, onWay := metersToEnd(way, here)
	if !onWay && len(way) > 0 && here.Usable() {
		// Not at the first place of its route yet, which can be the far end of the
		// taxiway it is on.
		way = append([]geo.Point{here}, way...)
		own, onWay = metersToEnd(way, here)
	}
	if !onWay {
		return false
	}
	var line []float64
	for _, track := range input.World.Tracks {
		if track.FlightID == input.Flight.ID || track.GroundspeedKts > lineKts || !onSurfaceWith(track, input.World.Ownship) ||
			track.Observed() && !track.Fresh(input.Since(), trafficFreshness) {
			continue
		}
		if left, there := metersToEnd(way, track.Position()); there && left < own {
			line = append(line, left)
		}
	}
	slices.Sort(line)
	last := atRunwayMeters - lineGapMeters
	for _, left := range line {
		if left-last > lineGapMeters {
			return false
		}
		last = math.Max(last, left)
	}
	return own-last <= lineGapMeters
}

// metersToEnd is how far along a way a place beside it is from the end of it.
func metersToEnd(way []geo.Point, at geo.Point) (float64, bool) {
	if !at.Usable() {
		return 0, false
	}
	after, best, nearest := 0.0, 0.0, besideWayMeters
	found := false
	for i := len(way) - 1; i > 0; i-- {
		from, to := way[i-1], way[i]
		length := from.SurfaceMeters(to)
		if away := at.MetersFromSegment(from, to); away <= nearest {
			nearest, found = away, true
			best = after + math.Min(length, math.Sqrt(math.Max(0, math.Pow(at.SurfaceMeters(to), 2)-away*away)))
		}
		after += length
	}
	return best, found
}
