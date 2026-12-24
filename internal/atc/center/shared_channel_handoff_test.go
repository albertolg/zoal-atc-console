package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Kunming and Guangzhou both publish 118.95, and the line between them runs
// along 25°N here.
var (
	kunming = contract.StationView{
		ID: "ZPKM_CTR", Facility: "ZPKM", Name: "KUNMING",
		Role: contract.RoleCenter, FrequencyHz: 118950000,
	}
	guangzhou = contract.StationView{
		ID: "ZGZU_CTR", Facility: "ZGZU", Name: "GUANGZHOU",
		Role: contract.RoleCenter, FrequencyHz: 118950000,
	}
)

func southOverBaise(latitude float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: latitude, LongitudeDeg: 106.4, AltitudeFtMSL: 37100,
		HeadingDeg: 174, GroundspeedKts: 442,
	}}
}

func sharedChannel(t *testing.T, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	return kunmingTo(t, guangzhou, turns...)
}

func kunmingTo(t *testing.T, next contract.StationView, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	owner := func(latitude float64) contract.StationView {
		if latitude > 25 {
			return kunming
		}
		return next
	}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95,
			Slots: map[string]string{"altitude_ft": "37100"}}}, turns...)},
		Airspace: contract.AirspaceFunc(func(_ context.Context, latitude, _, _ float64) (contract.StationView, bool, error) {
			return owner(latitude), true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, latitude, _, _ float64) ([]contract.StationView, error) {
			return []contract.StationView{owner(latitude)}, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(kunming)
	h.Tune(118950000).World(southOverBaise(25.6))
	_, err = h.Pilot(context.Background(), "Kunming centre, Air Canada 21, flight level three seven one")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	return h
}

// Two centres publishing one channel are two controllers. Southbound past
// Baise, AC21 crossed from Kunming's airspace into Guangzhou's and nobody said
// a word, because Guangzhou on 118.95 was read as Kunming itself (C66). The
// pilot is told who they are now talking to, even if the number is the same.
func TestTheNextCentreIsNamedEvenOnTheSameChannel(t *testing.T) {
	h := sharedChannel(t)

	result, err := h.World(southOverBaise(25.1)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Guangzhou")
	assert.Contains(t, result.Transmission.Text, "one one eight point niner five")
}

// A pilot who keeps calling the centre that handed them on hears the handoff
// again, not an answer from a controller who no longer works them. Kunming,
// having handed AC21 on, took a readback and called traffic for forty minutes
// (C65).
func TestAPilotStillCallingAfterTheHandoffIsSentOnAgain(t *testing.T) {
	sanya := contract.StationView{
		ID: "ZGZU_CTR", Facility: "ZGZU", Name: "GUANGZHOU",
		Role: contract.RoleCenter, FrequencyHz: 120550000,
	}
	h := kunmingTo(t, sanya, judgementStub{Intent: "altitude_request", Confidence: 0.95,
		Slots: map[string]string{"altitude_ft": "39100"}})
	handed, err := h.World(southOverBaise(25.1)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "one two zero point five five")

	asked, err := h.Pilot(context.Background(), "Kunming, Air Canada 21, request flight level three niner one")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Equal(t, handed.Transmission.Text, asked.Transmission.Text)
}
