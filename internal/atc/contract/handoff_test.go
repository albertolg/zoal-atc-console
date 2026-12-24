package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestAHandoffToARadarPositionIsOfferedFirstAndAnsweredOnce(t *testing.T) {
	now := time.Date(2026, 11, 13, 19, 35, 0, 0, time.UTC)
	toronto := contract.StationView{ID: "CZYZ_CTR", Role: contract.RoleCenter, FrequencyHz: 124025000}
	tower := contract.StationView{ID: "CYYZ_TWR", Role: contract.RoleTower}

	var offers contract.HandoffOffers
	assert.Equal(t, contract.HandoffTransfer, offers.Step(tower, now), "a tower is not asked")
	assert.Equal(t, contract.HandoffOfferFirst, offers.Step(toronto, now))

	offers.Offered(contract.PendingOffer{ID: "offer-1", Station: toronto.ID, Role: toronto.Role, At: now})
	assert.Equal(t, contract.HandoffWait, offers.Step(toronto, now.Add(time.Second)))

	offers.Answered(contract.HandoffAnswered{Offer: "stale", Accepted: true, At: now})
	require.NotNil(t, offers.Pending, "an answer to another offer changes nothing")

	offers.Answered(contract.HandoffAnswered{Offer: "offer-1", Accepted: true, At: now})
	assert.Nil(t, offers.Pending)
	assert.Equal(t, contract.HandoffTransfer, offers.Step(toronto, now))
	offers.Transferred()
	assert.Nil(t, offers.Accepted)
}

func TestARefusedOfferIsNotMadeAgainUntilTheHoldIsOver(t *testing.T) {
	now := time.Date(2026, 11, 13, 19, 35, 0, 0, time.UTC)
	bishop := contract.StationView{ID: "CYTZ_APP", Role: contract.RoleApproach}

	var offers contract.HandoffOffers
	offers.Offered(contract.PendingOffer{ID: "offer-1", Station: bishop.ID, Role: bishop.Role, At: now})
	offers.Answered(contract.HandoffAnswered{Offer: "offer-1", Accepted: false, At: now})

	assert.Equal(t, contract.HandoffKeep, offers.Step(bishop, now.Add(time.Minute)))
	assert.Equal(t, contract.HandoffOfferFirst, offers.Step(bishop, now.Add(contract.HandoffRefusalHold)))
}

func TestAnAnswerGoesBackToThePositionThatOffered(t *testing.T) {
	offer := contract.CoordinationEvent{
		Kind: contract.CoordinationHandoffOffer, From: contract.RoleCenter, To: contract.RoleApproach,
		FromStation: "CZYZ_CTR", Offer: "offer-1",
	}
	answer := contract.AnswerHandoff(offer, contract.RoleApproach, "CYTZ_APP", false, "would_hand_back")

	assert.Equal(t, contract.CoordinationHandoffRefused, answer.Kind)
	assert.Equal(t, contract.RoleCenter, answer.To)
	assert.Equal(t, "CZYZ_CTR", answer.StationID)
	assert.Equal(t, "offer-1", answer.Offer)
	event := contract.CoordinationEvent{Kind: answer.Kind, Payload: answer.Payload}
	assert.True(t, event.IsHandoffAnswer())
	assert.Equal(t, "would_hand_back", event.HandoffAnswer().Reason)
}

// Two centres at one facility are two people on two sectors, and only the ID
// says which. Matching on the facility would hand an aircraft to the neighbour,
// and the pilot would be told to contact a controller who has never heard of
// them.
func TestTwoCentresAtOneFacilityAreOnlyToldApartByID(t *testing.T) {
	east := contract.StationView{ID: "CYYZ_CTR_E", Role: contract.RoleCenter}
	west := contract.StationView{ID: "CYYZ_CTR_W", Role: contract.RoleCenter}

	assert.False(t, east.Is("CYYZ_CTR_W", contract.RoleCenter))
	assert.False(t, west.Is("CYYZ_CTR_E", contract.RoleCenter))
	assert.True(t, east.Is("CYYZ_CTR_E", contract.RoleCenter), "the ID is enough on its own")

	// Everywhere else the facility says it: a role asked for by name is that
	// field's, whatever its own ID.
	tower := contract.StationView{ID: "CYYZ_TWR", Role: contract.RoleTower}
	assert.True(t, tower.Is("CYYZ_GND", contract.RoleTower))
	assert.False(t, tower.Is("CYTZ_APP", contract.RoleApproach), "another field")
	assert.False(t, tower.Is("", contract.RoleTower), "and no ID is nobody")
}
