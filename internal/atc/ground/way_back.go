package ground

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The way beyond a runway, given back while Tower cannot clear the crossing (#1693).
//
// The rest of the route is taken before the aircraft is offered to Tower (onward.go).
// Tower says when the crossing has waited too long to keep it, and asks for it again
// before it clears the aircraft across, so the clearance never comes without it.
//
// Once asked for again, nobody new is given that pavement the other way until the
// aircraft has it. Only newcomers are refused: one on its way takes the next piece of
// its route all the same. Refused too, it could stand on the pavement this aircraft
// waits for, and each would wait for the other.

const (
	coordinationWayReturned = "tower.way_beyond_returned"
	coordinationWayWanted   = "tower.way_beyond_wanted"
	coordinationWayHeld     = "ground.way_beyond_held"

	eventWayGivenBack = "ground.way_beyond_given_back"
	eventWayTaken     = "ground.way_beyond_taken"

	// givenBack marks pavement an aircraft waiting to cross has given back. Only a push
	// asks for it, which must not end facing that aircraft (pushedClear).
	givenBack = "given back at a crossing "
	// wanted marks pavement it has asked for again, the way it will go over it.
	wanted = "wanted for a crossing "
	// wantedLease outlives two questions of Tower's that are lost, and little more.
	wantedLease = 45 * time.Second
)

type wayGivenBack struct {
	// Line is the hold line the route is reserved as far as now.
	Line string `json:"line"`
}

type wayTaken struct {
	ID         string  `json:"id"`
	ReservedTo *string `json:"reservedTo,omitempty"`
}

// marksOf is the segments of these zones, marked. The movement is the way each is
// taxied, or the one given.
func marksOf(mark, movement string, zones []contract.SurfaceZone) []contract.SurfaceZone {
	marks := make([]contract.SurfaceZone, 0, len(zones))
	for _, zone := range zones {
		if _, _, segment := zone.Between(); !segment {
			continue
		}
		zone.Place = mark + zone.Place
		if movement != "" {
			zone.Movement = movement
		}
		marks = append(marks, zone)
	}
	return marks
}

func namesOf(zones []contract.SurfaceZone) []string {
	places := make([]string, 0, len(zones))
	for _, zone := range zones {
		places = append(places, zone.Place)
	}
	return places
}

// unmarked is the pavement a zone's place names, whatever mark is on it.
func unmarked(place string) string {
	for _, mark := range []string{pastCrossing, givenBack, wanted} {
		place = strings.TrimPrefix(place, mark)
	}
	return place
}

// beyondLine is the zones of a route past the hold line of the runway it is to cross,
// and that line.
func (m *Module) beyondLine(field *diagram, input contract.Input, instruction TaxiInstruction, runway string) ([]contract.SurfaceZone, string) {
	for _, node := range field.crossingLines(instruction.Path, field.nodes[instruction.DestinationNode]) {
		if !samePavement(field, node.Runway, runway) {
			continue
		}
		at := slices.Index(instruction.Path, node.ID)
		return contract.ZonesAlong(input.Station.Facility, input.Flight.ID, "taxi",
			input.Since().Add(routeAuthority), instruction.Path[at:]), node.ID
	}
	return nil, ""
}

// wayReturned is Tower not able to clear the crossing for now.
func (m *Module) wayReturned(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	runway, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleTower || m.zones == nil || state.Taxi == nil ||
		!samePavement(nil, runway, state.AwayAtTower) || state.Taxi.WayID != requestOf(event) || state.Taxi.GivenBack {
		return rec.Silent("ground_way_beyond_not_returned")
	}
	field, _ := m.field(ctx, input)
	if field == nil {
		return rec.Silent("ground_surface_unavailable")
	}
	beyond, line := m.beyondLine(field, input, *state.Taxi, runway)
	if len(beyond) == 0 || wentOver(field, input, TaxiInstruction{Path: state.Taxi.Path, ReservedTo: line}) {
		return rec.Silent("ground_way_beyond_in_use")
	}
	// The mark first: a push asked for in between must see one of the two.
	if marked, err := m.zones.Reserve(ctx, marksOf(givenBack, "taxi", beyond)); err != nil || !marked.Granted {
		return rec.Silent("ground_way_beyond_kept")
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, append(namesOf(beyond), pastMarks(beyond)...)...)
	rec.Add(eventWayGivenBack, wayGivenBack{Line: line})
	return rec.Silent("ground_way_beyond_given_back")
}

func pastMarks(zones []contract.SurfaceZone) []string { return namesOf(marked(zones, "taxi")) }

// wayWanted is Tower ready to clear the crossing but for the way beyond. An answer is
// only ever that it is held. Tower asks again until then.
func (m *Module) wayWanted(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	runway, ok := coordinatedRunway(event)
	id := requestOf(event)
	if !ok || event.From != contract.RoleTower || id == "" {
		return rec.Silent("ground_coordination_recorded")
	}
	var reservedTo *string
	if m.zones != nil && state.Taxi != nil && state.Taxi.GivenBack {
		field, _ := m.field(ctx, input)
		if field == nil {
			return rec.Silent("ground_surface_unavailable")
		}
		beyond, _ := m.beyondLine(field, input, *state.Taxi, runway)
		var clear bool
		if reservedTo, clear = m.takeOnward(ctx, input, field, *state.Taxi, runway); !clear {
			marks := marksOf(wanted, "", beyond)
			for i := range marks {
				marks[i].Purpose, marks[i].Until = "wanted", input.Since().Add(wantedLease)
			}
			// Refused, another asked first the other way, and goes first.
			_, _ = m.zones.Reserve(ctx, marks)
			return rec.Silent("ground_way_beyond_not_free")
		}
		m.unmark(ctx, input, beyond)
	}
	// Otherwise it was never given back, or there is no route to hold it for.
	rec.Add(eventWayTaken, wayTaken{ID: id, ReservedTo: reservedTo})
	rec.coordinateAt(coordinationWayHeld, contract.RoleTower, event.FromStation, crossingCoordination{
		Runway: runway, Callsign: input.Flight.Callsign, RequestID: id,
	})
	return rec.Silent("ground_way_beyond_held")
}

// unmark takes away the marks of a way beyond that is held again.
func (m *Module) unmark(ctx context.Context, input contract.Input, beyond []contract.SurfaceZone) {
	if len(beyond) == 0 {
		return
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID,
		append(namesOf(marksOf(givenBack, "", beyond)), namesOf(marksOf(wanted, "", beyond))...)...)
}

// requestOf is which question of Tower's a message belongs to.
func requestOf(event contract.CoordinationEvent) string {
	var payload crossingCoordination
	_ = json.Unmarshal(event.Payload, &payload)
	return payload.RequestID
}

// pushedClear takes a push over pavement given back at a crossing, where its whole way
// to its runway is free. Out there with no way but over the crossing, it would face the
// aircraft waiting to come the other way.
func (m *Module) pushedClear(ctx context.Context, input contract.Input, plan pushPlan, zones []contract.SurfaceZone, conflicts []contract.SurfaceZone) bool {
	if len(conflicts) == 0 || len(plan.onward) < 2 ||
		slices.ContainsFunc(conflicts, func(zone contract.SurfaceZone) bool { return !strings.HasPrefix(zone.Place, givenBack) }) {
		return false
	}
	asked := append(marked(zones, "pushback"), marksOf(wanted, "pushback", zones)...)
	onward := contract.ZonesAlong(input.Station.Facility, input.Flight.ID, "pushback", input.Since().Add(routeAuthority), plan.onward)
	kept := namesOf(zones)
	for _, zone := range onward {
		// The push itself has the place where the two meet, facing its way out.
		if !slices.Contains(kept, zone.Place) {
			asked = append(asked, zone)
		}
	}
	reservation, err := m.zones.Reserve(ctx, append(slices.Clone(zones), asked...))
	if err != nil || !reservation.Granted {
		return false
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, namesOf(asked)...)
	return true
}

// applyWay reduces this file's events. It reports false for any other.
func (s *State) applyWay(event contract.DomainEvent) (bool, error) {
	switch event.Kind {
	case eventWayGivenBack:
		payload, err := contract.DecodeEvent[wayGivenBack](contract.RoleGround, event)
		if err != nil {
			return true, err
		}
		if s.Taxi != nil {
			s.Taxi.GivenBack, s.Taxi.ReservedTo = true, payload.Line
		}
	case eventWayTaken:
		payload, err := contract.DecodeEvent[wayTaken](contract.RoleGround, event)
		if err != nil {
			return true, err
		}
		if s.Taxi != nil {
			s.Taxi.WayID = payload.ID
			if payload.ReservedTo != nil {
				s.Taxi.GivenBack, s.Taxi.ReservedTo = false, *payload.ReservedTo
			}
		}
	default:
		return false, nil
	}
	return true, nil
}
