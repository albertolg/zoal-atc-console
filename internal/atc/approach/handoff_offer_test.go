package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func offerFromMontreal() contract.CoordinationEvent {
	return contract.CoordinationEvent{
		Kind: contract.CoordinationHandoffOffer, From: contract.RoleCenter, To: contract.RoleApproach,
		FromStation: "CZUL_CTR", Offer: "offer-1",
	}
}

// Toronto Center offered ACA122, climbing out of Pearson for Thunder Bay, to
// Billy Bishop Approach, which handed it straight back to Toronto Center. An
// aircraft passing through that this position would hand straight back to the
// one offering it is refused, and the pilot is never moved.
func TestAnAircraftPassingThroughThatWouldGoStraightBackIsRefused(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYYZ"), Airspace: centreBeyond(),
	})
	leaving := out(19, 225, 10000)
	leaving.Ownship.HeadingDeg = 225

	result, err := h.World(leaving).Coordination(context.Background(), offerFromMontreal())
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	require.Len(t, result.Coordination, 1)
	answer := result.Coordination[0]
	assert.Equal(t, contract.CoordinationHandoffRefused, answer.Kind)
	assert.Equal(t, "CZUL_CTR", answer.StationID)
	assert.Equal(t, contract.RoleCenter, answer.To)
}

// An arrival for this field is this position's, wherever it is offered from.
func TestAnArrivalOfferedHereIsAccepted(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYOW"), Airspace: centreBeyond(),
	})
	inbound := out(19, 225, 10000)
	inbound.Ownship.HeadingDeg = 225

	result, err := h.World(inbound).Coordination(context.Background(), offerFromMontreal())
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffAccepted, result.Coordination[0].Kind)
}
