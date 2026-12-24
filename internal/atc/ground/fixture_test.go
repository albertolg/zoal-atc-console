package ground_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const groundChannel contract.FrequencyHz = 121900000

// The fictional FAA-COMPLEX diagram these scenarios taxi on. Its procedure is
// the FAA profile; its geometry and local facts are deliberately synthetic so
// no invented directive is attached to a real airport. Two runways cross,
// which is the whole point: a departure off 25 has to be stopped at 14 on the
// way, and stopping it is something Ground has to ask Tower for.
//
//	Gate 12 --C-- A1 --A-- A2 --A-- [hold 14] --A-- A3 --A-- A4 --B-- [hold 25]
//	                |            |
//	             [hold 07]   North Ramp
//
// The link off the North Ramp carries no taxiway name, which is not an
// oversight: apt.dat routinely connects a stand to the taxiway system with a
// segment the field never named, and a route that begins on one is the shape
// that broke readback on a live flight.
var places = map[string][2]float64{
	"gate12": {39.000000, -104.000000},
	"nramp":  {39.002978, -103.993610},
	"hold07": {39.000082, -104.003755},
	"a1":     {39.000899, -104.000847},
	"a2":     {39.003876, -103.994457},
	"hold14": {39.006365, -103.989117},
	"a3":     {39.007631, -103.986401},
	"a4":     {39.011073, -103.979016},
	"hold25": {39.014884, -103.971994},
	// On the middle of runway 07/25, which is where no aircraft holding short
	// of it is supposed to be.
	"on0725": {39.008083, -103.988900},
	// Somewhere else entirely, for the aircraft the console cannot place.
	"offfield": {39.150000, -104.220000},
}

func faaComplex() contract.Surface {
	return contract.Surface{
		AirportID: "FAA-COMPLEX",
		Name:      "FAA Complex Test Field",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "07", LatitudeDeg: 39.000533, LongitudeDeg: -104.005100},
				{Ident: "25", LatitudeDeg: 39.015633, LongitudeDeg: -103.972700},
			}, WidthFt: 200},
			{Ends: []contract.RunwayEnd{
				{Ident: "14", LatitudeDeg: 39.017933, LongitudeDeg: -104.000200},
				{Ident: "32", LatitudeDeg: 39.002833, LongitudeDeg: -103.983500},
			}, WidthFt: 200},
		},
		Nodes: []contract.SurfaceNode{
			node("FAA_COMPLEX_GATE12", contract.SurfaceParking, "Gate 12", "", "gate12"),
			node("FAA_COMPLEX_NRAMP", contract.SurfaceParking, "North Ramp", "", "nramp"),
			node("FAA_COMPLEX_H07", contract.SurfaceRunwayHold, "", "07", "hold07"),
			node("FAA_COMPLEX_A1", contract.SurfaceTaxiway, "A", "", "a1"),
			node("FAA_COMPLEX_A2", contract.SurfaceTaxiway, "A", "", "a2"),
			node("FAA_COMPLEX_H14", contract.SurfaceRunwayHold, "", "14", "hold14"),
			node("FAA_COMPLEX_A3", contract.SurfaceTaxiway, "A", "", "a3"),
			node("FAA_COMPLEX_A4", contract.SurfaceTaxiway, "A", "", "a4"),
			node("FAA_COMPLEX_H25", contract.SurfaceRunwayHold, "", "25", "hold25"),
		},
		Edges: []contract.SurfaceEdge{
			{From: "FAA_COMPLEX_GATE12", To: "FAA_COMPLEX_A1", Taxiway: "C"},
			{From: "FAA_COMPLEX_NRAMP", To: "FAA_COMPLEX_A2", Taxiway: ""},
			{From: "FAA_COMPLEX_A1", To: "FAA_COMPLEX_H07", Taxiway: "A"},
			{From: "FAA_COMPLEX_A1", To: "FAA_COMPLEX_A2", Taxiway: "A"},
			{From: "FAA_COMPLEX_A2", To: "FAA_COMPLEX_H14", Taxiway: "A"},
			{From: "FAA_COMPLEX_H14", To: "FAA_COMPLEX_A3", Taxiway: "A"},
			{From: "FAA_COMPLEX_A3", To: "FAA_COMPLEX_A4", Taxiway: "A"},
			{From: "FAA_COMPLEX_A4", To: "FAA_COMPLEX_H25", Taxiway: "B"},
		},
	}
}

func node(id string, kind contract.SurfaceNodeKind, name, runway, at string) contract.SurfaceNode {
	return contract.SurfaceNode{
		ID: id, Kind: kind, Name: name, Runway: runway,
		LatitudeDeg: places[at][0], LongitudeDeg: places[at][1],
	}
}

const towerChannel contract.FrequencyHz = 118800000

// The positions the synthetic facility publishes. Ground reads this to name
// Tower's channel in a handoff; it never uses it to decide who answers a call.
func stations() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "FAA-COMPLEX" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "FAA_COMPLEX_TWR", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
		}, nil
	})
}

func surfaces() contract.Surfaces {
	return contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		if airport != "FAA-COMPLEX" {
			return contract.Surface{}, false, nil
		}
		return faaComplex(), true, nil
	})
}

// judging is a model that reads every transmission the same way, so the
// scenarios exercise Ground's policy rather than a language model.
func judging(kind string, confidence float64, slots map[string]string) contract.LanguageModel {
	return scenario.Judging(kind, confidence, slots)
}

func orEmpty(slots map[string]string) map[string]string {
	if slots == nil {
		return map[string]string{}
	}
	return slots
}

// speaking lets one scenario feed several different transmissions in sequence,
// which is what a whole-Ground scenario needs: a request, then a readback.
type speaking struct {
	turns []judgementStub
	spoke int
	// readback is what the shared readback check concludes for this scenario.
	// Unset means the pilot read it back correctly.
	readback readbackVerdict
}

// judgementStub is one transmission as this role's judge reads it.
type judgementStub = scenario.Judgement

// saying returns all of one transmission's acts. It is deliberately separate
// from speaking, whose entries are sequential radio turns.
func saying(acts ...judgementStub) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if reply, answered := answerReadback(request, readBackCorrectly()); answered {
			return reply, nil
		}
		if len(acts) == 0 {
			return contract.ModelResponse{}, fmt.Errorf("scenario planned no acts")
		}
		primary := acts[0]
		primary.Slots = orEmpty(primary.Slots)
		primary.Also = append([]judgementStub(nil), acts[1:]...)
		for index := range primary.Also {
			if primary.Also[index].Slots == nil {
				primary.Also[index].Slots = map[string]string{}
			}
		}
		return scenario.Reply(request, "compound", primary)
	})
}

func (s *speaking) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	return scenario.ReplyInTurn(request, s.turns, &s.spoke, s.readback)
}

// at puts the aircraft somewhere on the field.
func at(where string) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1], OnGround: true,
	}}
}

// complexGround works the fictional FAA-COMPLEX field.
func complexGround(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return groundGiven(t, ground.Dependencies{Model: model, Surfaces: surfaces(), Stations: stations()})
}

// groundGiven is the FAA-COMPLEX ground position with these ports, on its own
// channel.
func groundGiven(t *testing.T, ports ground.Dependencies) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ports))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

func groundState(t *testing.T, h *scenario.Harness) ground.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state ground.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

func towerSays(kind, runway string) *contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": runway})
	return &contract.CoordinationEvent{
		Kind: kind, From: contract.RoleTower, To: contract.RoleGround, Payload: payload,
	}
}
