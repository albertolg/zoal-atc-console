package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// booth1 is an arrival into the vectoring field, so a route can name one.
var booth1 = contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "BOOTH1", AllRunways: true}

// handedOver is an arrival identified forty-five miles out, the way a centre
// hands one over, with the route it filed.
func handedOver(t *testing.T, route string, world contract.WorldView) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R, booth1}
	h := working(t, approach.Dependencies{
		Model:    &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}},
		Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: "CYOW", Route: route}, true, nil
		}),
	})
	h.World(world)
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Identified)
	return h
}

// Into Sanya, CCA858 filed no arrival and was handed over fifty miles out,
// pointed at the middle of the airport. Approach identified it, descended it
// and told it to expect the ILS, and then said nothing about where to fly for
// twenty-five miles (A49). With no route to fly, the radar controller is the
// route from the moment it has the aircraft.
func TestAnArrivalFlyingNoProcedureIsRoutedOnceIdentified(t *testing.T) {
	out := relativeTo(45, 12, 110, 10000)
	h := handedOver(t, "DCT YOW", out)
	said, err := h.Advance(flown).World(relativeTo(43, 11, 110, 9000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission, said.NoActionReason)
	assert.Contains(t, said.Transmission.Text, "heading")
	assert.Contains(t, said.Transmission.Text, "runway zero eight right")
	assert.NotNil(t, approachState(t, h).Vectoring)
}

// An arrival on a published arrival flies it: vectors start where they
// always did, inside twenty-five miles.
func TestAnArrivalOnAProcedureFliesItToTheTerminal(t *testing.T) {
	out := relativeTo(45, 12, 110, 10000)
	h := handedOver(t, "DCT BOOTH BOOTH1", out)
	said, err := h.Advance(flown).World(relativeTo(43, 11, 110, 9000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if said.Transmission != nil {
		assert.NotContains(t, said.Transmission.Text, "heading")
	}
	assert.Nil(t, approachState(t, h).Vectoring)
}
