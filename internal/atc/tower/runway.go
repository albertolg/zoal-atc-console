package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// pavement is one runway as Tower works it: the concrete, the name the
// authority is held under, and the end that gets said on the radio.
type pavement struct {
	runway contract.Runway
	// name is both ends in a fixed order, because a hold on 07 and a hold on 25
	// are a hold on the same concrete.
	name string
	// spoken is the end the pilot used, or the first end the field publishes.
	spoken string
}

// field is the airport this station works.
//
// The second return is why there is no diagram, which becomes a Tower event
// rather than a log line: a controller that cannot see the field cannot tell
// which ends are one runway, and everything it declines to do follows from it.
func (m *Module) field(ctx context.Context, input contract.Input) (contract.Surface, string) {
	return contract.SurfaceOf(ctx, m.surfaces, input.Station)
}

// runwayFor is the pavement this turn is about.
//
// The pilot's own word comes first. Failing that it is the runway Ground handed
// them over for, then the runway the field is using, then the only runway the
// field has. Anywhere else Tower asks, because a runway assumed is a clearance
// onto pavement nobody checked.
func runwayFor(surface contract.Surface, state State, spoken, inUse string) (pavement, bool) {
	for _, candidate := range []string{spoken, state.ExpectedRunway, inUse, soleRunway(surface)} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		runway, found := surface.FindRunway(candidate)
		if !found {
			continue
		}
		return pavement{
			runway: runway,
			name:   contract.PavementName(runway.Name()),
			spoken: spokenEnd(runway, candidate),
		}, true
	}
	return pavement{}, false
}

func soleRunway(surface contract.Surface) string {
	if len(surface.Runways) != 1 {
		return ""
	}
	return surface.Runways[0].Name()
}

// spokenEnd is the end the pilot used when the field has it, and otherwise the
// first end the field publishes.
func spokenEnd(runway contract.Runway, said string) string {
	if end, found := runway.End(said); found {
		return end.Ident
	}
	if len(runway.Ends) > 0 {
		return runway.Ends[0].Ident
	}
	return said
}

// The runway an aircraft says it is at, and the one it is at.
//
// Out of Incheon AC21 called "hold short of runway 33R" at the 33L hold line.
// Ground had lent it to cross 33L, so Tower cleared the right thing — "cross
// runway three three left, hold short of runway three three right" — and said
// nothing about the runway the pilot had named. A pilot who believes they are
// somewhere else is how runway incursions start, and a controller who can see
// the aircraft corrects it (T33). The same mistake on a departure request was
// worse: the runway is resolved from what the pilot said, so "holding short
// 33R, ready" from the 33L hold line would have been answered with 33R.

// holdingShortOf is the runway an aircraft on the ground is at: the nearest
// within heldShortMeters, named by the end the pilot's words point at — the
// end with the same number — where it has one.
func holdingShortOf(surface contract.Surface, ownship contract.AircraftState, said string) (pavement, bool) {
	ownshipPosition := ownship.Position()
	if !ownship.OnGround || !ownshipPosition.Usable() {
		return pavement{}, false
	}
	best, bestMeters, found := contract.Runway{}, 0.0, false
	for _, runway := range surface.Runways {
		meters, measurable := metersFromRunway(runway, ownship)
		if !measurable || meters > heldShortMeters {
			continue
		}
		if !found || meters < bestMeters {
			best, bestMeters, found = runway, meters, true
		}
	}
	if !found {
		return pavement{}, false
	}
	return pavement{runway: best, name: contract.PavementName(best.Name()), spoken: endNumbered(best, said)}, true
}

// endHeldAt is the end of the runway in use an aircraft holding short of it is
// at, when that is not the end in use (#1230).
//
// The runway in use is the field's, and a new METAR can turn it round while a
// departure waits at the old end. Told nothing by Ground and naming no runway,
// it was cleared for takeoff on the end in use, a runway length away, and with
// an arrival on final to that end the clearance was not even held. It departs
// from where it is, with the wind said, and the arrival on final to the far end
// holds it short as any opposite-direction traffic does. Only the pavement in
// use: an aircraft at the hold line of a runway it is crossing is not asking to
// depart from it.
func endHeldAt(surface contract.Surface, ownship contract.AircraftState, inUse string) (string, bool) {
	if strings.TrimSpace(inUse) == "" {
		return "", false
	}
	field, found := surface.FindRunway(inUse)
	if !found {
		return "", false
	}
	held, at := holdingShortOf(surface, ownship, inUse)
	if !at || held.name != contract.PavementName(field.Name()) {
		return "", false
	}
	nearest, nearestMeters := "", math.Inf(1)
	for _, end := range field.Ends {
		endPosition := end.Position()
		meters := endPosition.SurfaceMeters(ownship.Position())
		if meters < nearestMeters {
			nearest, nearestMeters = end.Ident, meters
		}
	}
	if nearest == "" || contract.NormalizeRunway(nearest) == contract.NormalizeRunway(inUse) {
		return "", false
	}
	return nearest, true
}

// endNumbered is the end of a runway with the same number as the one said:
// "33L" for a pilot who said 33R at the 15R/33L runway.
func endNumbered(runway contract.Runway, said string) string {
	number := strings.TrimRight(contract.NormalizeRunway(said), "LCR")
	for _, end := range runway.Ends {
		if strings.TrimRight(contract.NormalizeRunway(end.Ident), "LCR") == number {
			return end.Ident
		}
	}
	return spokenEnd(runway, said)
}

// misplaced is the runway an aircraft is actually holding short of, where the
// pilot named a different one it is not at.
func misplaced(surface contract.Surface, ownship contract.AircraftState, said string) (pavement, bool) {
	if strings.TrimSpace(said) == "" {
		return pavement{}, false
	}
	named, found := surface.FindRunway(said)
	if !found {
		return pavement{}, false
	}
	actual, at := holdingShortOf(surface, ownship, said)
	if !at || strings.EqualFold(actual.runway.Name(), named.Name()) {
		return pavement{}, false
	}
	if meters, measurable := metersFromRunway(named, ownship); measurable && meters <= heldShortMeters {
		// Close to both, as between close parallels: not a mistake this can
		// tell from where the aircraft is.
		return pavement{}, false
	}
	return actual, true
}

// inUse is the runway the field is working for the aircraft, or nothing when
// the console cannot say. It is a facility fact and not this controller's
// opinion: the flows the airport publishes and the weather it is reporting
// decide it, and a field that answers neither leaves a pilot to name their own
// runway. Where the flow separates them, an aircraft on the ground is a
// departure and one in the air an arrival.
func (m *Module) inUse(ctx context.Context, input contract.Input) string {
	return m.inUseFor(ctx, input, input.World.Ownship.OnGround)
}

// inUseFor is inUse for a departure or an arrival, decided by the caller.
func (m *Module) inUseFor(ctx context.Context, input contract.Input, departing bool) string {
	if m.configuration == nil || input.Station.Facility == "" {
		return ""
	}
	query := contract.ArrivalQuery(input)
	if departing {
		query = contract.DepartureQuery(input)
	}
	query = contract.FiledQuery(ctx, m.plans, input.Flight.ID, input.Station.Facility, query)
	choice, chosen, err := m.configuration.InUse(ctx, input.Station.Facility, query)
	if err != nil || !chosen {
		return ""
	}
	return choice.Runway
}

// halfWidthMeters is how far the pavement reaches either side of the
// centreline, or a common runway's where the field does not say.
func halfWidthMeters(runway contract.Runway) float64 {
	if runway.WidthFt > 0 {
		return runway.WidthFt * 0.3048 / 2
	}
	return 22.5
}

// wind is the field's own report, or nothing at all.
//
// An old wind is worse than none in a takeoff clearance: it is the number a
// pilot sets their expectations by on a runway somebody else chose.
func (m *Module) wind(ctx context.Context, input contract.Input) contract.Words {
	observation, fresh := contract.FreshObservation(ctx, m.weather, input, staleObservation)
	if !fresh {
		return nil
	}
	return windWords(observation.Wind, m.standard(ctx, input))
}

// metersFromRunway reports how close an aircraft is to a piece of pavement,
// measured from its centreline.
func metersFromRunway(runway contract.Runway, position contract.AircraftState) (float64, bool) {
	return runway.MetersFrom(position)
}

func samePavement(left, right string) bool {
	name := contract.PavementName(left)
	return name != "" && name == contract.PavementName(right)
}
