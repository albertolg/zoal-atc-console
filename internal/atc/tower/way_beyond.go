package tower

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The way beyond a runway, for an aircraft waiting to cross it.
//
// Ground takes that pavement before it offers the aircraft here, so one cleared across
// never stops on the runway. Kept for as long as the crossing waited, it held pushes and
// taxis for up to 26 minutes (#1693). So a crossing refused for a while gives it back,
// and is not cleared until Ground has it again.
//
// This position starts both steps and records each before Ground hears of it. Ground
// giving it back by itself could cross a clearance on its way to the pilot. A message
// lost costs time only: the pavement stays held, or the question is asked again.

const (
	// wayKeptFor is how long a crossing is refused before the way beyond goes back. Most
	// are cleared sooner, and need no question.
	wayKeptFor = time.Minute
	// wayAskedEvery is how often it is asked for again. Ground keeps newcomers off the
	// pavement for longer than this after each question.
	wayAskedEvery = 15 * time.Second

	reasonWayGivenBack = "way_beyond_given_back"

	coordinationWayReturned = "tower.way_beyond_returned"
	coordinationWayWanted   = "tower.way_beyond_wanted"
	coordinationWayHeld     = "ground.way_beyond_held"

	eventWayRefused  = "tower.way_beyond_refusal_began"
	eventWayReturned = "tower.way_beyond_returned"
	eventWayWanted   = "tower.way_beyond_wanted"
	eventWayHeld     = "tower.way_beyond_held"
)

// WayBeyond is what became of the way beyond the runway since Ground offered the
// aircraft. Nil, Ground has held it since then.
type WayBeyond struct {
	// ID is the question Ground answers, and is asked with it again until it has. An
	// answer to an earlier one is no answer.
	ID      string    `json:"id,omitempty"`
	AskedAt time.Time `json:"wayAskedAt,omitzero"`
	// WantedSince is when it was first asked for in this turn, or in this wait where no
	// turn has begun (crossing_turn.go).
	WantedSince time.Time `json:"wayWantedSince,omitzero"`
	Held        bool      `json:"held,omitempty"`
}

type (
	wayRefused struct {
		Since time.Time `json:"since"`
	}
	wayReturned struct {
		ID string `json:"id,omitempty"`
	}
	wayWanted struct {
		ID string    `json:"id"`
		At time.Time `json:"at"`
	}
	wayHeld struct {
		ID string `json:"id"`
	}
)

// hasTheWay reports that Ground holds the way beyond for this crossing.
func (c *Crossing) hasTheWay() bool { return c.Way == nil || c.Way.Held }

// workTheWay gives the way beyond back for a crossing refused too long, and asks for it
// again where nothing else is left to wait for.
func (m *Module) workTheWay(rec *recorder, input contract.Input, on pavement, crossing Crossing, refused refusal) {
	if crossing.Passing != nil || crossing.Lender == "" {
		return
	}
	now, asked := input.Since(), runwayCoordination{Runway: on.spoken, Callsign: input.Flight.Callsign}
	if crossing.hasTheWay() {
		if crossing.WayRefusedAt.IsZero() {
			rec.Add(eventWayRefused, wayRefused{Since: now})
			return
		}
		if now.Sub(crossing.WayRefusedAt) < wayKeptFor {
			return
		}
		if crossing.Way != nil {
			asked.RequestID = crossing.Way.ID
		}
		rec.Add(eventWayReturned, wayReturned{ID: asked.RequestID})
		rec.coordinateAt(coordinationWayReturned, contract.RoleGround, crossing.Lender, asked)
		return
	}
	if refused.reason != reasonWayGivenBack || now.Sub(crossing.Way.AskedAt) < wayAskedEvery {
		return
	}
	if asked.RequestID = crossing.Way.ID; asked.RequestID == "" {
		asked.RequestID = input.EventID + ":way"
	}
	rec.Add(eventWayWanted, wayWanted{ID: asked.RequestID, At: now})
	rec.coordinateAt(coordinationWayWanted, contract.RoleGround, crossing.Lender, asked)
}

// wayIsHeld is Ground's answer. It clears nobody: the crossing is given if all it needs
// is still so.
func (m *Module) wayIsHeld(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	var answered runwayCoordination
	if event.From != contract.RoleGround || json.Unmarshal(event.Payload, &answered) != nil || answered.RequestID == "" ||
		state.Crossing == nil || state.Crossing.Way == nil || state.Crossing.Way.ID != answered.RequestID {
		return rec.Silent("tower_way_beyond_not_asked_for")
	}
	if state.Crossing.Way.Held {
		return rec.Silent("tower_way_beyond_already_held")
	}
	rec.Add(eventWayHeld, wayHeld{ID: answered.RequestID})
	crossing := *state.Crossing
	crossing.Way = &WayBeyond{ID: answered.RequestID, Held: true}
	crossing.WayRefusedAt = time.Time{}
	state.Crossing = &crossing
	if !crossing.Held || crossing.Issued != "" && crossing.Cancelled == nil {
		return rec.Silent("tower_way_beyond_held")
	}
	return m.giveTheHeldCrossing(ctx, rec, state, input)
}

// applyWay reduces this file's events. It reports false for any other.
func (s *State) applyWay(event contract.DomainEvent) (bool, error) {
	switch event.Kind {
	case eventWayRefused:
		payload, err := contract.DecodeEvent[wayRefused](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		if s.Crossing != nil {
			s.Crossing.WayRefusedAt = payload.Since
		}
	case eventWayReturned:
		if s.Crossing != nil {
			s.Crossing.Way, s.Crossing.WayRefusedAt = &WayBeyond{}, time.Time{}
		}
	case eventWayWanted:
		payload, err := contract.DecodeEvent[wayWanted](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		if s.Crossing != nil {
			since := payload.At
			if standing := s.Crossing.Way; standing != nil && !standing.WantedSince.IsZero() {
				since = standing.WantedSince
			}
			s.Crossing.Way = &WayBeyond{ID: payload.ID, AskedAt: payload.At, WantedSince: since}
		}
	case eventWayHeld:
		payload, err := contract.DecodeEvent[wayHeld](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		if s.Crossing != nil && s.Crossing.Way != nil && s.Crossing.Way.ID == payload.ID {
			s.Crossing.Way, s.Crossing.WayRefusedAt = &WayBeyond{ID: payload.ID, Held: true}, time.Time{}
		}
	default:
		return false, nil
	}
	return true, nil
}
