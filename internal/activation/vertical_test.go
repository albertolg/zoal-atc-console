package activation_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The loop this package exists to close, with nothing simulated in the middle.
//
// Ground has no authority over a runway, so a pilot asking to cross one leaves
// its package as a coordination effect and the aircraft holds short. Tower owns
// the pavement, takes the aeroplane, and clears it across itself. This runs the
// production modules on the production runtime and lets the carrier move the
// messages, which is what a live console does.
func TestGroundLendsTheAircraftToTowerOverTheCarrier(t *testing.T) {
	runways := scenario.NewRunways()
	surfaces := contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{
			AirportID: "CYOW",
			Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
				{Ident: "14", LatitudeDeg: 45.3306, LongitudeDeg: -75.6764},
				{Ident: "32", LatitudeDeg: 45.3155, LongitudeDeg: -75.6597},
			}}},
		}, true, nil
	})

	gnd, err := scenario.New(ground.New(ground.Dependencies{
		Model:    say("crossing_request", map[string]string{"runway": "14"}),
		Surfaces: surfaces,
	}))
	require.NoError(t, err)
	gnd.Flight(contract.FlightView{ID: "flight-a", Callsign: "TEST123", ActiveFrequencyHz: groundChannel})
	gnd.Station(contract.StationView{ID: "CYOW_GND", Facility: "CYOW", FrequencyHz: groundChannel})

	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model: say("contact", nil), Surfaces: surfaces, Runways: runways,
	}))
	require.NoError(t, err)
	// The aircraft changes frequency when Tower takes it, which is the whole
	// shape of the change: the position that owns the pavement is the position
	// that can address the pilot about it.
	twr.Flight(contract.FlightView{ID: "flight-a", Callsign: "TEST123", ActiveFrequencyHz: towerChannel})
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})

	worker, out, _, _ := console(t)

	// The pilot asks Ground, and Ground offers the aircraft to Tower. Nothing
	// is said: a transfer of communications belongs after the receiving
	// controller has the aircraft (7110.65 2-1-14).
	asked, err := gnd.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	assert.Nil(t, asked.Transmission)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcomeOf(contract.RoleGround, "turn-ask", asked.Outcome)))
	toTower := out.inputs(t, contract.RoleTower)
	require.Len(t, toTower, 1, "the carrier put Ground's offer in front of Tower")

	// Tower takes the aircraft, and still says nothing: it is not here yet.
	accepted, err := twr.Execute(context.Background(), toTower[0])
	require.NoError(t, err)
	assert.Nil(t, accepted.Transmission)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
		outcomeOf(contract.RoleTower, "turn-accept", accepted.Outcome)))
	toGround := out.inputs(t, contract.RoleGround)
	require.Len(t, toGround, 1, "and Tower's acceptance in front of Ground")

	// Ground sends them over.
	sent, err := gnd.Execute(context.Background(), toGround[0])
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Equal(t, contract.RoleGround, sent.Transmission.Role)
	assert.Contains(t, sent.Transmission.Text, "contact Tower")

	// And Tower, which owns the pavement, clears them across on its own
	// frequency. The runway is taken by the position that says the words.
	scenario.RequireCrossing(t, twr, runways)
}

// say is a model that reads every transmission the same way.
func say(kind string, slots map[string]string) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if slots == nil {
			slots = map[string]string{}
		}
		body, err := json.Marshal(struct {
			Intent     string            `json:"intent"`
			Confidence float64           `json:"confidence"`
			Slots      map[string]string `json:"slots"`
		}{kind, 0.95, slots})
		if err != nil {
			return contract.ModelResponse{}, err
		}
		return contract.ModelResponse{
			RequestID: request.ID, Task: request.Task, Text: string(body),
			Provider: "test", Model: "fixed", CompletedAt: time.Now(),
		}, nil
	})
}
