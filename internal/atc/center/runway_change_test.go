package center_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

type turningRunway struct {
	mu     sync.Mutex
	runway string
}

func (f *turningRunway) set(runway string) { f.mu.Lock(); f.runway = runway; f.mu.Unlock() }

// clearedIntoChengdu is AC21 cleared via AKDK6K into Chengdu landing 02R, and
// reading it back.
func clearedIntoChengdu(t *testing.T, procedures ...contract.Procedure) (*scenario.Harness, *turningRunway) {
	t.Helper()
	field := chengdu
	if len(procedures) > 0 {
		field.Procedures = procedures
	}
	inUse := &turningRunway{runway: "02R"}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95},
			{Intent: "readback", Confidence: 0.95},
			{Intent: "readback", Confidence: 0.95},
		}},
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{ID: "ZPKM_CTR", Facility: "ZPKM", Name: "KUNMING",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "RKSI", Callsign: "TEST123", IFR: true,
			DestinationICAO: "ZUUU", Route: "NOPIK Y697 AKDIK AKDK6K", AltitudeFt: 38000,
			SquawkCode: "1621", ClearanceID: "cx-1", IssuedBy: "RKSI_DEL",
		}},
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, icao == "ZUUU", nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			inUse.mu.Lock()
			defer inUse.mu.Unlock()
			return contract.RunwayInUse{Runway: inUse.runway}, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "ZPKM_CTR", Facility: "ZPKM", Name: "KUNMING", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(cruising(31.9))
	_, err = h.Pilot(context.Background(), "Kunming centre, test one two three with you")
	require.NoError(t, err)
	cleared := observed(t, h, cruising(31.8))
	require.NotNil(t, cleared)
	require.Equal(t, "TEST123, cleared via the AKDK6K arrival.", cleared.Text)
	_, err = h.Pilot(context.Background(), "cleared via the AKDK6K arrival, test one two three")
	require.NoError(t, err)
	state := centerState(t, h)
	require.NotNil(t, state.ArrivalClearance)
	require.True(t, state.ArrivalClearance.ReadBack)
	require.Equal(t, "02R", state.ArrivalRunway)
	return h, inUse
}

func cruising(latitude float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: latitude, LongitudeDeg: 103.9, AltitudeFtMSL: 38000, HeadingDeg: 180, GroundspeedKts: 450,
	}}
}

// Chengdu turns round from 02R to 20L after AC21 was cleared via AKDK6K,
// which serves the 02s only. Center amends it to the arrival from AKDK that
// serves the 20s, with the reason and the direction, and wants it read back
// (#1237). Before, it kept AKDK6K and handed the aircraft on flying it.
func TestAClearedArrivalIsAmendedWhenTheFieldTurnsRound(t *testing.T) {
	h, field := clearedIntoChengdu(t)
	field.set("20L")
	amended := observed(t, h.Advance(flown), cruising(31.7))
	require.NotNil(t, amended)
	assert.Equal(t, "TEST123, runway change, cleared via the AKDK2E arrival, landing south.", amended.Text)
	assert.True(t, amended.RequiresReadback)
	state := centerState(t, h)
	assert.Equal(t, "AKDK2E", state.Arrival)
	assert.Equal(t, "20L", state.ArrivalRunway)
	assert.False(t, state.ArrivalClearance.ReadBack, "the amendment is owed its readback")

	again := observed(t, h.Advance(flown), cruising(31.6))
	if again != nil {
		assert.NotContains(t, again.Text, "runway change", "said once")
	}
}

// An arrival that serves the new runway as well is flown the same way: the
// runway is recorded and nothing is said.
func TestAnArrivalServingTheNewRunwayIsLeftAlone(t *testing.T) {
	h, field := clearedIntoChengdu(t,
		contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "AKDK6K", Runways: []string{"02L", "02R", "20L", "20R"}})
	field.set("20L")
	said := observed(t, h.Advance(flown), cruising(31.7))
	if said != nil {
		assert.NotContains(t, said.Text, "runway change")
	}
	assert.Equal(t, "20L", centerState(t, h).ArrivalRunway)
	assert.Equal(t, "AKDK6K", centerState(t, h).Arrival)
}

// Where nothing from the same entry serves the new runway, the arrival is
// left as it is and Approach takes the aircraft from its end.
func TestNoArrivalServingTheNewRunwayLeavesTheClearance(t *testing.T) {
	h, field := clearedIntoChengdu(t,
		contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "AKDK6K", Runways: []string{"02L", "02R"}})
	field.set("20L")
	said := observed(t, h.Advance(flown), cruising(31.7))
	if said != nil {
		assert.NotContains(t, said.Text, "runway change")
	}
	assert.Equal(t, "AKDK6K", centerState(t, h).Arrival)
}

// A descent cleared via CANUC7 landing east is cleared again landing west
// when Vancouver turns round to 26L: the runway transition is another path
// with other altitudes, and the pilot has to be told (#1237).
func TestADescendViaIsClearedAgainForTheNewRunwayTransition(t *testing.T) {
	inUse := &turningRunway{runway: "08R"}
	field := contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		inUse.mu.Lock()
		defer inUse.mu.Unlock()
		return contract.RunwayInUse{Runway: inUse.runway}, true, nil
	})
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95}, {Intent: "readback", Confidence: 0.95},
	}}
	h := intoVancouverUsing(t, model, field, "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, 0, eastOfBooth(66, 440))
	due := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, due)
	require.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", due.Text)
	_, err := h.Pilot(context.Background(), "descend via the CANUC seven, landing east, test one two three")
	require.NoError(t, err)
	require.True(t, centerState(t, h).ArrivalClearance.ReadBack)

	inUse.set("26L")
	again := observed(t, h.Advance(flown), eastOfBooth(50, 440))
	require.NotNil(t, again)
	assert.Equal(t, "TEST123, runway change, descend via the CANUC seven arrival, landing west.", again.Text)
	state := centerState(t, h)
	assert.True(t, state.DescendVia)
	assert.Equal(t, "landing west", state.DescendViaLanding)
	assert.Equal(t, "26L", state.ArrivalRunway)
	assert.Equal(t, []contract.Element{{Kind: contract.ElementDescendVia, Procedure: "CANUC7", Runway: "26L"}}, again.Elements,
		"the new runway's transition is the one flown")
}
