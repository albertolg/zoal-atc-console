package scenario_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The control chain, end to end, through seven packages that never import each
// other.
//
// One aircraft is cleared at the gate, taxied, cleared for takeoff, identified
// leaving the field, climbed, handed to the centre, handed down to the terminal
// controller and cleared for the approach. Every module here is the production
// one and every effect is carried between them by hand, which is what the
// coordination carrier will do in M9. What this proves is not any one
// controller's policy — each package tests its own — but that the vocabulary
// they speak to each other in actually joins up.
func TestAFlightIsWorkedByEveryImplementedController(t *testing.T) {
	field := contract.Airport{
		ICAO: "CYOW", Name: "Ottawa", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692,
		ElevationFt: 374, TransitionAltitudeFt: 18000,
	}
	airports := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch icao {
		case "CYOW":
			return field, true, nil
		case "CYYZ":
			return contract.Airport{
				ICAO: "CYYZ", Name: "Toronto Pearson", LatitudeDeg: 43.6772,
				LongitudeDeg: -79.6306, TransitionAltitudeFt: 18000,
			}, true, nil
		default:
			return contract.Airport{}, false, nil
		}
	})
	stations := contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		}, nil
	})
	// The terminal area to twelve thousand, the centre above it.
	airspace := contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		point := geo.At(latitude, longitude)
		if point.DistanceNM(field.Position()) <= 25 &&
			altitudeFt <= 12000 {
			return contract.StationView{
				ID: "CYOW_TRACON", Facility: "CYOW", Name: "OTTAWA TERMINAL",
				Role: contract.RoleApproach, FrequencyHz: departureChannel,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})

	// Clearance delivery, at the gate.
	del, err := scenario.New(delivery.New(delivery.Dependencies{
		Model: &sequence{turns: []judgement{{
			Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
		}}},
		Airports: airports, Stations: stations,
	}))
	require.NoError(t, err)
	del.Station(contract.StationView{ID: "CYOW_DEL", Facility: "CYOW", FrequencyHz: deliveryChannel})
	del.Tune(deliveryChannel)

	cleared, err := del.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	// The limit carries the word "airport" (4-2-1 b.1), and nothing is filed in
	// this chain, so there is no route to defer to with "as filed".
	assert.Contains(t, cleared.Transmission.Text, "cleared to Toronto Pearson airport")
	assert.Contains(t, cleared.Transmission.Text, "squawk")

	// Departure control, once the aircraft is off the ground. Tower's half of
	// the chain is covered in handoff_test.go; this picks the aircraft up where
	// that leaves it, with the message Tower actually sends.
	dep, err := scenario.New(departure.New(departure.Dependencies{
		Model: &sequence{turns: []judgement{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "5000"}},
			{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "9000"}},
		}},
		Airports: airports, Airspace: airspace,
	}))
	require.NoError(t, err)
	dep.Station(contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", FrequencyHz: departureChannel})
	dep.Tune(departureChannel).World(from(field, 5, 45, 3000))

	_, err = dep.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleDeparture,
		Payload: []byte(`{"runway":"25","callsign":"TEST123"}`),
	})
	require.NoError(t, err)

	identified, err := dep.Pilot(context.Background(), "departure, passing three thousand for five thousand")
	require.NoError(t, err)
	require.NotNil(t, identified.Transmission)
	assert.Contains(t, identified.Transmission.Text, "radar contact")

	climbing, err := dep.Pilot(context.Background(), "request niner thousand")
	require.NoError(t, err)
	require.NotNil(t, climbing.Transmission)
	assert.Equal(t, "TEST123, climb and maintain niner thousand.", climbing.Transmission.Text)

	// Out of the terminal area, and Departure lets them go.
	handedUp, err := dep.World(from(field, 20, 45, 14000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handedUp.Transmission)
	assert.Equal(t, "TEST123, contact Montreal Center one three two point eight five.",
		handedUp.Transmission.Text)
	toCentre := effect(t, handedUp.Coordination, "departure.handoff")
	assert.Equal(t, contract.RoleCenter, toCentre.To)

	// The centre, which takes the message and then identifies the aircraft from
	// its own airspace rather than from the message.
	ctr, err := scenario.New(center.New(center.Dependencies{
		Model: &sequence{turns: []judgement{{
			Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "14000"},
		}}},
		Airspace: airspace,
	}))
	require.NoError(t, err)
	ctr.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	ctr.Tune(centreChannel).World(from(field, 20, 45, 14000))

	recorded, err := ctr.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: toCentre.Kind, From: toCentre.From, To: toCentre.To, Payload: toCentre.Payload,
	})
	require.NoError(t, err)
	assert.Nil(t, recorded.Transmission)
	assert.Equal(t, "center_coordination_recorded", recorded.NoActionReason)

	withCentre, err := ctr.Pilot(context.Background(), "montreal center, one four thousand")
	require.NoError(t, err)
	require.NotNil(t, withCentre.Transmission)
	assert.Equal(t, "TEST123, radar contact.", withCentre.Transmission.Text)

	// Descending back into the terminal area on the way in.
	handedDown, err := ctr.World(from(field, 18, 45, 9000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handedDown.Transmission)
	assert.Equal(t, "TEST123, contact Ottawa Terminal one two eight point one seven five.",
		handedDown.Transmission.Text)
	toTerminal := effect(t, handedDown.Coordination, "center.handoff")
	assert.Equal(t, contract.RoleApproach, toTerminal.To)

	// And the arrival, cleared for the only approach this console can issue.
	app, err := scenario.New(approach.New(approach.Dependencies{
		Model: &sequence{turns: []judgement{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{
				"distance_nm": "18", "direction": "northeast", "altitude_ft": "9000", "runway": "25",
			}},
			{Intent: "field_in_sight", Confidence: 0.95},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
			{Verdict: "correct", Confidence: 0.96},
		}},
		Airports: airports, Stations: stations,
		Weather: contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
			return contract.Observation{}, false, nil
		}),
	}))
	require.NoError(t, err)
	app.Station(contract.StationView{ID: "CYOW_APP", Facility: "CYOW", FrequencyHz: departureChannel})
	app.Tune(departureChannel).World(from(field, 18, 45, 9000))

	_, err = app.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: toTerminal.Kind, From: toTerminal.From, To: toTerminal.To, Payload: toTerminal.Payload,
	})
	require.NoError(t, err)

	withApproach, err := app.Pilot(context.Background(),
		"approach, one eight miles northeast, niner thousand, landing runway two five")
	require.NoError(t, err)
	require.NotNil(t, withApproach.Transmission)
	assert.Contains(t, withApproach.Transmission.Text, "radar contact, one eight miles northeast of Ottawa")

	visual, err := app.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	require.NotNil(t, visual.Transmission)
	assert.Equal(t, "TEST123, weather not available, cleared visual approach runway two five.",
		visual.Transmission.Text)

	// Read back, because nobody is sent to Tower with a clearance they have
	// not said back (A53).
	readBack, err := app.Pilot(context.Background(), "cleared visual approach runway two five")
	require.NoError(t, err)
	assert.Nil(t, readBack.Transmission)

	// Inside ten miles, the runway is Tower's again, which is where the chain
	// started.
	toTower, err := app.World(from(field, 8, 45, 4000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, toTower.Transmission)
	assert.Equal(t, "TEST123, contact Tower one one eight point eight.", toTower.Transmission.Text)
	assert.Equal(t, contract.RoleTower, effect(t, toTower.Coordination, "approach.handoff").To)
}

const (
	deliveryChannel contract.FrequencyHz = 121000000
	centreChannel   contract.FrequencyHz = 132850000
)

// from puts the aircraft a distance and bearing from a field, pointing away.
func from(field contract.Airport, miles, bearingDeg, altitudeFt float64) contract.WorldView {
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: field.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg: field.LongitudeDeg +
			meters*math.Sin(radians)/(111320*math.Cos(field.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, HeadingDeg: bearingDeg, GroundspeedKts: 220,
	}}
}
