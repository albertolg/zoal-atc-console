package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const deliveryChannel contract.FrequencyHz = 121300000

// withDelivery is the synthetic field's positions with a Clearance Delivery
// published alongside Ground and Tower.
func withDelivery() contract.Stations {
	return contract.StationsFunc(func(ctx context.Context, airport string) ([]contract.StationView, error) {
		published, err := stations().At(ctx, airport)
		if err != nil || airport != "FAA-COMPLEX" {
			return published, err
		}
		return append(published, contract.StationView{
			ID: "FAA_COMPLEX_DEL", Facility: "FAA-COMPLEX", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel,
		}), nil
	})
}

func groundWith(t *testing.T, positions contract.Stations, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h := groundGiven(t, ground.Dependencies{Model: model, Surfaces: surfaces(), Stations: positions})
	h.World(at("gate12"))
	return h
}

// At CYYZ DAL114 called Ground four times — "Pearson ground, Delta 114 at spot
// 142, looking to pick up IFR to Los Angeles" — and heard "go ahead" twice and
// "Ground has no information on that" twice. Ground does not issue
// clearances; it sends the pilot to the position that does.
func TestAClearanceRequestedFromGroundIsSentToDelivery(t *testing.T) {
	h := groundWith(t, withDelivery(), judging("clearance_request", 0.94, map[string]string{"origin": "spot 142"}))

	result, err := h.Pilot(context.Background(), "pearson ground, delta one one four at spot one four two, looking to pick up IFR to los angeles")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Clearance Delivery one two one point three.", result.Transmission.Text)
	assert.Nil(t, groundState(t, h).Taxi, "nothing is issued")
}

// A field that publishes no Delivery position has nowhere to send the pilot,
// and Ground does not invent one.
func TestAClearanceRequestAtAFieldWithNoDeliveryIsNotSentNowhere(t *testing.T) {
	h := groundWith(t, stations(), judging("clearance_request", 0.94, nil))

	result, err := h.Pilot(context.Background(), "ground, test one two three, ready to copy IFR")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "Clearance Delivery")
	}
}
