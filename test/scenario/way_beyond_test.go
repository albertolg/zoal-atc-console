package scenario_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// pavement is the shared surface authority, without the expiry.
type pavement struct{ held []contract.SurfaceZone }

func (p *pavement) Reserve(_ context.Context, zones []contract.SurfaceZone) (contract.SurfaceReservation, error) {
	var conflicts []contract.SurfaceZone
	for _, zone := range zones {
		for _, standing := range p.held {
			if standing.FlightID != zone.FlightID && !standing.Compatible(zone) {
				conflicts = append(conflicts, standing)
			}
		}
	}
	if len(conflicts) > 0 {
		return contract.SurfaceReservation{Conflicts: conflicts}, nil
	}
	for _, zone := range zones {
		_ = p.Release(context.Background(), zone.Facility, zone.FlightID, zone.Place)
		p.held = append(p.held, zone)
	}
	return contract.SurfaceReservation{Granted: true}, nil
}

func (p *pavement) Release(_ context.Context, _, flightID string, places ...string) error {
	p.held = slices.DeleteFunc(p.held, func(zone contract.SurfaceZone) bool {
		return zone.FlightID == flightID && (len(places) == 0 || slices.Contains(places, zone.Place))
	})
	return nil
}

func (p *pavement) Held(_ context.Context, _, flightID string) ([]contract.SurfaceZone, error) {
	var held []contract.SurfaceZone
	for _, zone := range p.held {
		if zone.FlightID == flightID {
			held = append(held, zone)
		}
	}
	return held, nil
}

// waitingToCross is an aircraft at the line for 14 on its way to 25, on Tower's
// channel, with 14 given to a departure.
type waitingToCross struct {
	t        *testing.T
	gnd, twr *scenario.Harness
	zones    *pavement
	runways  *scenario.Runways
}

func waiting(t *testing.T) *waitingToCross {
	t.Helper()
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	w := &waitingToCross{t: t, zones: &pavement{}, runways: scenario.NewRunways()}
	var err error
	w.gnd, err = scenario.New(ground.New(ground.Dependencies{Surfaces: surfaces, Zones: w.zones, Model: &sequence{turns: []judgement{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"}},
	}}}))
	require.NoError(t, err)
	w.gnd.Station(contract.StationView{ID: "CYOW_GND", Facility: "CYOW", FrequencyHz: groundChannel}).Tune(groundChannel).World(at("gate12"))
	w.twr, err = scenario.New(tower.New(tower.Dependencies{Surfaces: surfaces, Runways: w.runways,
		Model: &sequence{turns: []judgement{{Intent: "contact", Confidence: 0.95}}}}))
	require.NoError(t, err)
	w.twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel}).Tune(towerChannel).World(at("hold14"))

	_, err = w.gnd.Pilot(t.Context(), "gate twelve, taxi runway two five")
	require.NoError(t, err)
	offered, err := w.gnd.World(at("hold14")).Pilot(t.Context(), "holding short runway one four")
	require.NoError(t, err)
	w.runways.Give("departing", "14/32", "departure")
	accepted := w.toTower(effect(t, offered.Coordination, "ground.handoff"))
	w.toGround(effect(t, accepted, "tower.handoff_accepted"))
	refused, err := w.twr.Pilot(t.Context(), "tower, holding short one four")
	require.NoError(t, err)
	require.Contains(t, refused.Transmission.Text, "hold short")
	require.True(t, w.holdsBeyond(), "taken before the offer, as ever")
	return w
}

func carried(sent contract.CoordinationEffect, from string) contract.CoordinationEvent {
	return contract.CoordinationEvent{Kind: sent.Kind, From: sent.From, To: sent.To, Payload: sent.Payload, FromStation: from}
}

func (w *waitingToCross) toTower(sent contract.CoordinationEffect) []contract.CoordinationEffect {
	w.t.Helper()
	result, err := w.twr.Coordination(w.t.Context(), carried(sent, "CYOW_GND"))
	require.NoError(w.t, err)
	if result.Transmission != nil {
		assert.Contains(w.t, result.Transmission.Text, "cross runway one four")
		assert.True(w.t, w.holdsBeyond(), "never cleared across without the way beyond")
	}
	return result.Coordination
}

func (w *waitingToCross) toGround(sent contract.CoordinationEffect) []contract.CoordinationEffect {
	w.t.Helper()
	result, err := w.gnd.Coordination(w.t.Context(), carried(sent, "CYOW_TWR"))
	require.NoError(w.t, err)
	return result.Coordination
}

// after is what Tower tells Ground at the next position report, this much later.
func (w *waitingToCross) after(wait time.Duration) []contract.CoordinationEffect {
	w.t.Helper()
	w.gnd.Advance(wait)
	result, err := w.twr.Advance(wait).WorldChanged(w.t.Context(), contract.WorldPositionReport, "")
	require.NoError(w.t, err)
	if result.Transmission != nil {
		assert.True(w.t, w.holdsBeyond(), "never cleared across without the way beyond")
	}
	return result.Coordination
}

func (w *waitingToCross) holdsBeyond() bool {
	return slices.ContainsFunc(w.zones.held, func(zone contract.SurfaceZone) bool {
		from, to, segment := zone.Between()
		return zone.FlightID == "flight-1" && segment && strings.Contains(strings.ToLower(from+to), "a4")
	})
}

func (w *waitingToCross) cleared() bool {
	standing, held := w.runways.Held("CYOW", "14/32")
	return held && standing.Purpose == "crossing"
}

// returned waits until Tower gives the way beyond back.
func (w *waitingToCross) returned() contract.CoordinationEffect {
	w.t.Helper()
	require.Empty(w.t, w.after(50*time.Second), "most crossings are cleared by then")
	return effect(w.t, w.after(20*time.Second), "tower.way_beyond_returned")
}

func (w *waitingToCross) runwayFree() {
	require.NoError(w.t, w.runways.Release(w.t.Context(), "CYOW", "14/32", "departing"))
}

// UAL1558 stood 15 minutes at 27L with the pavement beyond it reserved, and AAL570 and
// UAL2212 could not be pushed for as long (#1693).
func TestTheWayBeyondIsGivenBackAndTakenAgainBeforeTheCrossing(t *testing.T) {
	w := waiting(t)
	w.toGround(w.returned())
	assert.False(t, w.holdsBeyond(), "somebody else may use it")

	w.runwayFree()
	asked := effect(t, w.after(5*time.Second), "tower.way_beyond_wanted")
	assert.False(t, w.cleared(), "not on a question")
	w.toTower(effect(t, w.toGround(asked), "ground.way_beyond_held"))
	assert.True(t, w.cleared())
}

// Each message in turn never arrives. Time is lost, and nothing else.
func TestALostMessageNeverClearsACrossingWithoutTheWayBeyond(t *testing.T) {
	for _, lost := range []string{"returned", "wanted", "held"} {
		t.Run(lost, func(t *testing.T) {
			w := waiting(t)
			returned := w.returned()
			if lost != "returned" {
				w.toGround(returned)
			}
			w.runwayFree()
			asked := effect(t, w.after(5*time.Second), "tower.way_beyond_wanted")
			if lost == "held" {
				w.toGround(asked)
			}
			if lost != "returned" {
				assert.Empty(t, w.after(5*time.Second), "not asked at every report")
				assert.False(t, w.cleared())
				asked = effect(t, w.after(15*time.Second), "tower.way_beyond_wanted")
			}
			w.toTower(effect(t, w.toGround(asked), "ground.way_beyond_held"))
			assert.True(t, w.cleared())
		})
	}
}

// A message that comes late, after the one that followed it, changes nothing.
func TestALateMessageAboutTheWayBeyondIsNotActedOn(t *testing.T) {
	w := waiting(t)
	first := w.returned()
	w.toGround(first)
	w.runwayFree()
	held := effect(t, w.toGround(effect(t, w.after(5*time.Second), "tower.way_beyond_wanted")), "ground.way_beyond_held")

	w.runways.Give("next", "14/32", "departure")
	w.toTower(held)
	require.False(t, w.cleared(), "the runway has gone since")
	w.toGround(first)
	assert.True(t, w.holdsBeyond(), "an old message gives nothing back")

	w.after(time.Second)
	w.toGround(effect(t, w.after(70*time.Second), "tower.way_beyond_returned"))
	require.False(t, w.holdsBeyond())
	require.NoError(t, w.runways.Release(t.Context(), "CYOW", "14/32", "next"))
	w.toTower(held)
	assert.False(t, w.cleared(), "an answer to an earlier question is no answer")
}

// While it is asked for, nobody new is let onto it the other way. The one already on it
// goes, and then it is the turn of the aircraft at the line.
func TestAnAircraftWaitingForTheWayBeyondHasATurn(t *testing.T) {
	w := waiting(t)
	var beyond contract.SurfaceZone
	for _, zone := range w.zones.held {
		if from, to, segment := zone.Between(); segment && strings.Contains(strings.ToLower(from+to), "a4") {
			beyond = zone
		}
	}
	require.NotEmpty(t, beyond.Place)
	w.toGround(w.returned())
	from, to, _ := beyond.Between()
	if beyond.Movement == to {
		to = from
	}
	coming := beyond
	coming.FlightID, coming.Movement = "coming", to
	granted, err := w.zones.Reserve(t.Context(), []contract.SurfaceZone{coming})
	require.NoError(t, err)
	require.True(t, granted.Granted, "it was given back")

	w.runwayFree()
	require.Empty(t, w.toGround(effect(t, w.after(5*time.Second), "tower.way_beyond_wanted")), "not free, so no answer")
	assert.False(t, w.cleared())
	newcomer := coming
	newcomer.FlightID, newcomer.Place = "newcomer", "wanted for a crossing "+coming.Place
	refused, err := w.zones.Reserve(t.Context(), []contract.SurfaceZone{newcomer})
	require.NoError(t, err)
	assert.False(t, refused.Granted, "what every new route asks")

	require.NoError(t, w.zones.Release(t.Context(), "CYOW", "coming"))
	w.toTower(effect(t, w.toGround(effect(t, w.after(20*time.Second), "tower.way_beyond_wanted")), "ground.way_beyond_held"))
	assert.True(t, w.cleared())
	assert.False(t, slices.ContainsFunc(w.zones.held, func(zone contract.SurfaceZone) bool {
		return strings.HasPrefix(zone.Place, "wanted") || strings.HasPrefix(zone.Place, "given back")
	}), "no mark is left behind")
}
