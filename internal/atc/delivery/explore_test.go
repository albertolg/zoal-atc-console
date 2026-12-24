package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/exploration"
)

// Every state a flight can reach with Delivery by button, with no model, and
// whether it can still be handed to Ground from each of them.
func TestDeliveryHasNoDeadEnds(t *testing.T) {
	field := fields["CYOW"]
	report, err := exploration.Run(context.Background(), exploration.Console{
		Build: func(shared *exploration.Shared) []contract.Module {
			return []contract.Module{delivery.New(delivery.Dependencies{
				Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(),
				Weather: reporting(observedAt), Strips: shared.Strips(), Codes: shared.Codes(),
				Exchanges: shared.Exchanges(),
				Plans:     filed(contract.FlightPlan{Destination: "CYYZ", CruiseAltitudeFt: 23000}),
			})}
		},
		Positions: []contract.StationView{{ID: "CYOW_DEL", Facility: "CYOW", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel}},
		Flight:    contract.FlightView{ID: "flight-1", Callsign: "TEST123"},
		Tuned:     "CYOW_DEL",
		Start:     "gate",
		Places: map[string]exploration.Place{
			"gate": {World: onTheGroundAt(field.LatitudeDeg, field.LongitudeDeg)},
		},
		Skip:      []string{"radio_check"},
		Squawks:   true,
		Failures:  true,
		MaxStates: 1000000,
		// The pilot has left for the frequency Delivery gave them.
		Goal: func(v exploration.View) bool { return v.Tuned == "" },
	})
	require.NoError(t, err)
	t.Log(report.String())
	require.True(t, report.Complete, "the space was not covered")
	require.Empty(t, report.Failures)
	require.NotZero(t, report.Goals)
	require.Empty(t, report.DeadEnds)
}
