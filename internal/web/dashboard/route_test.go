package dashboard_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

type trails map[string][]flight.TrailPoint

func (t trails) Trail(_ context.Context, id string) ([]flight.TrailPoint, error) { return t[id], nil }

type strips map[string]contract.Strip

func (s strips) Post(context.Context, contract.Strip) (bool, error) { return false, nil }
func (s strips) Withdraw(context.Context, string, string) error     { return nil }
func (s strips) Strip(_ context.Context, id string) (contract.Strip, bool, error) {
	strip, ok := s[id]
	return strip, ok, nil
}

func committed(t *testing.T, role contract.Role, flightID string, at time.Time, tx *contract.Transmission, events ...contract.DomainEvent) event.Delivery {
	t.Helper()
	envelope, err := event.New(string(role)+flightID+at.String(), event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		Role: role, FlightID: flightID, StationID: strings.ToUpper(string(role)), Outcome: contract.Outcome{Events: events, Transmission: tx},
	})
	require.NoError(t, err)
	return event.Delivery{Event: envelope}
}

func domain(t *testing.T, kind string, payload any) contract.DomainEvent {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	return contract.DomainEvent{Kind: kind, Payload: body}
}

var routeFixes = map[string][2]float64{
	"OW001": {45.40, -75.70}, "OW002": {45.50, -75.90}, "OW003": {45.60, -76.20},
	"PLYMH": {44.20, -78.40}, "LINNG": {44.00, -79.00}, "YYZFF": {43.80, -79.40},
}

func routeDashboard(t *testing.T, streams tails) *dashboard.Dashboard {
	t.Helper()
	sid := contract.Procedure{Kind: contract.ProcedureSID, Ident: "OTTW4", Segments: []contract.ProcedureSegment{
		{Kind: contract.SegmentRunway, Transition: "RW25", Runways: []string{"25"}, Legs: []contract.ProcedureLeg{
			{Fix: "OW001", Path: "CF", AltitudeFt: 3000, AltitudeRule: "+"}, {Path: "VM", CourseDeg: 250},
		}},
		{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Fix: "OW002", Path: "TF"}, {Fix: "OW003", Path: "TF"}}},
	}}
	star := contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "LINNG3", Transitions: []string{"PLYMH"}, AllRunways: true,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "PLYMH", Legs: []contract.ProcedureLeg{{Fix: "PLYMH", Path: "IF"}}},
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Fix: "LINNG", Path: "TF", AltitudeFt: 10000, AltitudeRule: "@"}}},
		}}
	approach := contract.Procedure{Kind: contract.ProcedureApproach, Ident: "I24R", Runways: []string{"24R"},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "YYZFF", Path: "CF", Role: contract.FixFinalApproach},
		}}}}
	airports := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch icao {
		case "CYOW":
			return contract.Airport{ICAO: "CYOW", LatitudeDeg: 45.32, LongitudeDeg: -75.67, Procedures: []contract.Procedure{sid}}, true, nil
		case "CYYZ":
			return contract.Airport{ICAO: "CYYZ", LatitudeDeg: 43.68, LongitudeDeg: -79.63, Procedures: []contract.Procedure{star, approach}}, true, nil
		}
		return contract.Airport{}, false, nil
	})
	fixes := contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		at, ok := routeFixes[ident]
		return contract.Fix{Ident: ident, LatitudeDeg: at[0], LongitudeDeg: at[1]}, ok, nil
	})
	plans := contract.FlightPlansFunc(func(_ context.Context, id string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Origin: "CYOW", Destination: "CYYZ", CruiseAltitudeFt: 23000,
			Route: "OTTW4 OW003 PLYMH LINNG3", Fixes: []contract.Fix{
				{Ident: "OW003", LatitudeDeg: 45.6, LongitudeDeg: -76.2}, {Ident: "PLYMH", LatitudeDeg: 44.2, LongitudeDeg: -78.4},
			}}, true, nil
	})
	now := time.Now().UTC()
	dash, err := dashboard.New(&fakeFlow{}, &fakePictures{}, dashboard.Config{
		Tails: streams,
		Flights: flights{"flight-a": {ID: "flight-a", Callsign: "ACA21", Connected: true,
			Ownship: contract.AircraftState{LatitudeDeg: 45.45, LongitudeDeg: -75.80, AltitudeFtMSL: 6000}}},
		Airports: airports, Fixes: fixes, Plans: plans,
		Declination: contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) { return -13, true, nil }),
		Strips:      strips{"flight-a": {FlightID: "flight-a", Facility: "CYOW", DestinationICAO: "CYYZ", DepartureProcedure: "OTTW4"}},
		Trails: trails{"flight-a": {
			{At: now.Add(-3 * time.Minute), LatitudeDeg: 45.32, LongitudeDeg: -75.67, AltitudeFtMSL: 400},
			{At: now.Add(-1 * time.Minute), LatitudeDeg: 45.45, LongitudeDeg: -75.80, AltitudeFtMSL: 6000},
		}},
	})
	require.NoError(t, err)
	return dash
}

func readRoute(t *testing.T, dash *dashboard.Dashboard) dashboard.RouteView {
	t.Helper()
	view, err := dash.Route(t.Context(), "flight-a")
	require.NoError(t, err)
	return view
}

// The route view lays what the aircraft was told beside what it filed and
// flew: the procedure off the runway Tower cleared it from, the heading it has
// now, where each instruction was said, and the arrival it filed.
func TestTheRouteShowsTheFiledRouteTheTrackTheVectorAndTheArrival(t *testing.T) {
	now := time.Now().UTC()
	streams := tails{
		atcruntime.ControllerOutcomeStream(contract.RoleTower): {committed(t, contract.RoleTower, "flight-a", now.Add(-3*time.Minute), nil,
			domain(t, "tower.clearance_issued", map[string]any{"clearance": map[string]any{"kind": "takeoff", "runway": "25"}}))},
		atcruntime.ControllerOutcomeStream(contract.RoleDeparture): {
			committed(t, contract.RoleDeparture, "flight-a", now.Add(-2*time.Minute),
				&contract.Transmission{Text: "ACA21, turn left heading 270.", Category: contract.CategoryInstruction},
				domain(t, "departure.vector_issued", map[string]any{"vector": map[string]any{"headingDeg": 270, "toward": "OW003"}})),
			committed(t, contract.RoleDeparture, "flight-a", now.Add(-time.Minute),
				&contract.Transmission{Text: "ACA21, turn right heading 300.", Category: contract.CategoryInstruction},
				domain(t, "departure.vector_issued", map[string]any{"vector": map[string]any{"headingDeg": 300, "toward": "OW003"}})),
		},
	}
	view := readRoute(t, routeDashboard(t, streams))

	assert.Equal(t, "CYOW", view.Origin)
	assert.Equal(t, "CYYZ", view.Destination)
	require.NotNil(t, view.Filed)
	assert.Equal(t, []string{"CYOW", "OW003", "PLYMH", "CYYZ"}, idents(view.Filed.Points))
	assert.Len(t, view.Flown, 2)

	require.NotNil(t, view.Departure)
	assert.Equal(t, "25", view.Departure.Runway)
	assert.Equal(t, []string{"OW001", "OW002", "OW003"}, idents(view.Departure.Points))
	assert.True(t, view.Departure.Points[0].Vectored, "the vector leg after OW001 is ATC's to draw")

	require.NotNil(t, view.Vector, "the newest heading stands")
	assert.Equal(t, 300, view.Vector.HeadingDeg)
	assert.InDelta(t, 287, view.Vector.TrueDeg, 0.01, "magnetic 300 with 13 west is 287 true")
	require.NotNil(t, view.Vector.TowardPoint)
	assert.Len(t, view.Vector.Line, 2)

	require.NotNil(t, view.Arrival)
	assert.Equal(t, "filed", view.Arrival.Source)
	assert.Equal(t, "PLYMH", view.Arrival.Transition)
	assert.Equal(t, []string{"PLYMH", "LINNG"}, idents(view.Arrival.Points))
	assert.Nil(t, view.Approach)

	require.Len(t, view.Instructions, 2)
	assert.Equal(t, 45.45, view.Instructions[1].Latitude, "placed where the aircraft was when it was said")
}

// On the way in, the arrival Center cleared replaces the filed one, the
// approach is drawn in its own ink, and the approach clearance ends the
// vectors. A session that ended forgets what was said before it.
func TestTheRouteFollowsTheArrivalAndForgetsAnEndedSession(t *testing.T) {
	now := time.Now().UTC()
	streams := tails{
		atcruntime.ControllerOutcomeStream(contract.RoleDeparture): {
			committed(t, contract.RoleDeparture, "flight-a", now.Add(-time.Hour), nil,
				domain(t, "departure.vector_issued", map[string]any{"vector": map[string]any{"headingDeg": 90}})),
			committed(t, contract.RoleDeparture, "flight-a", now.Add(-50*time.Minute), nil,
				domain(t, "departure.flight_session_ended", map[string]any{})),
		},
		atcruntime.ControllerOutcomeStream(contract.RoleCenter): {committed(t, contract.RoleCenter, "flight-a", now.Add(-10*time.Minute), nil,
			domain(t, "center.arrival_cleared", map[string]any{"procedure": "LINNG3", "transition": "PLYMH"}))},
		atcruntime.ControllerOutcomeStream(contract.RoleApproach): {
			committed(t, contract.RoleApproach, "flight-a", now.Add(-5*time.Minute), nil,
				domain(t, "approach.vectors_started", map[string]any{"vectoring": map[string]any{"runway": "24R", "ident": "I24R"}}),
				domain(t, "approach.altitude_issued", map[string]any{"assignment": map[string]any{"headingDeg": 200, "headingTrueDeg": 190}})),
		},
	}
	view := readRoute(t, routeDashboard(t, streams))
	require.NotNil(t, view.Arrival)
	assert.Equal(t, "cleared", view.Arrival.Source)
	assert.Equal(t, "24R", view.Arrival.Runway)
	require.NotNil(t, view.Approach)
	assert.Equal(t, "vectoring", view.Approach.Source)
	assert.Equal(t, []string{"YYZFF"}, idents(view.Approach.Points))
	require.NotNil(t, view.Vector, "Approach's heading, not Departure's from the session before")
	assert.Equal(t, 200, view.Vector.HeadingDeg)
	assert.Equal(t, 190.0, view.Vector.TrueDeg)

	streams[atcruntime.ControllerOutcomeStream(contract.RoleApproach)] = append(streams[atcruntime.ControllerOutcomeStream(contract.RoleApproach)],
		committed(t, contract.RoleApproach, "flight-a", now.Add(-2*time.Minute), nil,
			domain(t, "approach.approach_cleared", map[string]any{"clearance": map[string]any{"kind": "ils", "ident": "I24R", "runway": "24R"}})))
	view = readRoute(t, routeDashboard(t, streams))
	require.NotNil(t, view.Approach)
	assert.True(t, view.Approach.Cleared)
	assert.Nil(t, view.Vector, "cleared for the approach is the end of the vectors")
}

func idents(points []dashboard.RoutePoint) []string {
	out := make([]string, 0, len(points))
	for _, p := range points {
		out = append(out, p.Ident)
	}
	return out
}

type plans []atcruntime.PlanRecord

func (p plans) Plans(context.Context, string) ([]atcruntime.PlanRecord, error) { return p, nil }

// A position's plan is drawn while it is fresh: Center's top of descent in
// Center's geometry, and nothing from a position that stopped planning a
// while ago.
func TestTheRouteCarriesEachPositionsFreshPlan(t *testing.T) {
	now := time.Now().UTC()
	withPlans, err := dashboard.New(&fakeFlow{}, &fakePictures{}, dashboard.Config{
		ControllerPlans: plans{
			{Role: contract.RoleCenter, StationID: "CZYZ_CTR", At: now.Add(-2 * time.Second), Plan: contract.Plan{
				Marks: []contract.PlanMark{{Kind: "top_of_descent", Point: geo.At(44.5, -77.9), AltitudeFt: 23000, DueInNM: contract.Due(18)}},
				Lines: []contract.PlanLine{{Kind: "descent_path", Points: []geo.Point{geo.At(44.6, -77.5), geo.At(44.2, -78.4)}}},
			}},
			{Role: contract.RoleDeparture, StationID: "CYOW_DEP", At: now.Add(-10 * time.Minute), Plan: contract.Plan{
				Marks: []contract.PlanMark{{Kind: "end_vector", Point: geo.At(45.4, -75.8)}},
			}},
		},
	})
	require.NoError(t, err)
	view := readRoute(t, withPlans)
	require.Len(t, view.Plans, 1, "the departure plan from ten minutes ago is a position that stopped working the flight")
	plan := view.Plans[0]
	assert.Equal(t, "center", plan.Role)
	require.Len(t, plan.Marks, 1)
	assert.Equal(t, "top_of_descent", plan.Marks[0].Kind)
	assert.Equal(t, 44.5, plan.Marks[0].Latitude)
	require.NotNil(t, plan.Marks[0].DueInNM)
	assert.Equal(t, 18.0, *plan.Marks[0].DueInNM)
	require.Len(t, plan.Lines, 1)
	assert.Equal(t, [2]float64{44.2, -78.4}, plan.Lines[0].Points[1])
}

// A flight's route carries its whole conversation, every position it talked
// to and what others said on its channel, and its callsign as it is spoken.
func TestTheRouteCarriesTheFlightsConversation(t *testing.T) {
	now := time.Now().UTC()
	lines := said{"flight-a": {
		{Kind: conversation.SpeakerATC, Text: "ACA21, radar contact.", At: now.Add(-2 * time.Minute), TurnID: "t1",
			SpokenBy: contract.RoleDeparture, Station: "CYOW_DEP", FrequencyHz: 127700000, Delivered: true},
		{Kind: conversation.SpeakerPilot, Text: "Departure, Air Canada 21 with you.", At: now.Add(-2 * time.Minute), TurnID: "t1", FrequencyHz: 127700000},
		{Kind: conversation.SpeakerPilot, Text: "Jazz 8432 level 6000.", At: now.Add(-time.Minute), TurnID: "t2",
			Overheard: true, SpokenBy: "JZA8432", FrequencyHz: 127700000},
		{Kind: conversation.SpeakerATC, Text: "ACA21, contact Ottawa Ground.", At: now.Add(-9 * time.Minute), TurnID: "t0",
			SpokenBy: contract.RoleDelivery, Station: "CYOW_DEL", FrequencyHz: 121100000},
	}}
	dash, err := dashboard.New(&fakeFlow{}, &fakePictures{}, dashboard.Config{
		Flights:       flights{"flight-a": {ID: "flight-a", Callsign: "ACA21", Connected: true}},
		Conversations: lines,
		Telephony: contract.TelephonyFunc(func(designator string) (string, bool) {
			return "AIR CANADA", designator == "ACA"
		}),
	})
	require.NoError(t, err)

	view := readRoute(t, dash)
	assert.Equal(t, "Air Canada twenty-one", view.Telephony)
	require.Len(t, view.Conversation, 4)
	assert.Equal(t, "CYOW_DEL", view.Conversation[0].Station, "oldest first, across positions")
	assert.Equal(t, "delivery", view.Conversation[0].Role)
	assert.Equal(t, "pilot", view.Conversation[1].Kind, "the pilot's call before the answer in one turn")
	assert.Equal(t, "atc", view.Conversation[2].Kind)
	assert.True(t, view.Conversation[2].Delivered)
	assert.True(t, view.Conversation[3].Overheard)
	assert.Equal(t, "JZA8432", view.Conversation[3].Other)
}
