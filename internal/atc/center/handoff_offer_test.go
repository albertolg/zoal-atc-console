package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// offered is the one handoff offer in an outcome.
func offered(t *testing.T, coordination []contract.CoordinationEffect) contract.CoordinationEffect {
	t.Helper()
	for _, effect := range coordination {
		if effect.Kind == contract.CoordinationHandoffOffer {
			return effect
		}
	}
	require.Fail(t, "no handoff offered", "%+v", coordination)
	return contract.CoordinationEffect{}
}

// The pilot is not told to go anywhere until the next position has been asked
// (docs/architecture/handoffs.md). The offer goes out on its own, silently.
func TestAHandoffIsOfferedBeforeThePilotIsTold(t *testing.T) {
	h := identified(t)
	h.Receiving(scenario.ReceiverSilent)

	result, err := h.World(flying(-81, 23000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing said before the next position has answered")
	offer := offered(t, result.Coordination)
	assert.Equal(t, "CZYZ_CTR", offer.StationID)
	assert.Equal(t, contract.RoleCenter, offer.To)
	assert.Equal(t, contract.FrequencyHz(133400000), offer.ChannelHz)
	state := centerState(t, h)
	assert.Empty(t, state.HandedTo, "offered, not handed")
	require.NotNil(t, state.Offers.Pending)
	require.Len(t, result.Timers, 1)

	// An offer nobody answers is not a refusal: the aircraft is about to leave
	// this position's sky either way.
	transferred, err := h.Advance(contract.HandoffAnswerWindow).Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, transferred.Transmission)
	assert.Contains(t, transferred.Transmission.Text, "contact Toronto Center")
	assert.Equal(t, string(contract.RoleCenter), centerState(t, h).HandedTo)
}

// A refused offer leaves the aircraft where it is, and is not made again to
// the same position straight away.
func TestARefusedHandoffKeepsTheAircraft(t *testing.T) {
	h := identified(t)
	h.Receiving(scenario.ReceiverRefuses)

	result, err := h.World(flying(-81, 23000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "the pilot is not sent anywhere")
	state := centerState(t, h)
	assert.Empty(t, state.HandedTo)
	assert.Equal(t, "CZYZ_CTR", state.Offers.RefusedBy)

	h.Receiving(scenario.ReceiverSilent)
	again, err := h.Advance(10*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	for _, effect := range again.Coordination {
		assert.NotEqual(t, contract.CoordinationHandoffOffer, effect.Kind, "not offered again at once")
	}

	later, err := h.Advance(contract.HandoffRefusalHold).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "CZYZ_CTR", offered(t, later.Coordination).StationID, "asked again once the hold is over")
}

// A pilot whose first call reaches a position whose sky they are not in is
// stood by while the next position is asked. Toronto Center answered ACA122's
// check-in "contact Montreal Center", and Montreal had just handed it over.
func TestACheckInIsStoodByWhileTheNextPositionIsAsked(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "23000"}))
	h.Receiving(scenario.ReceiverSilent)

	result, err := h.World(flying(-81, 23000, 270)).Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, stand by.", result.Transmission.Text)
	assert.Equal(t, "CZYZ_CTR", offered(t, result.Coordination).StationID)
}

// Accepted while the pilot could not be reached, the transfer is made when
// they call again, and it is the whole transfer: the "contact" as an element a
// cockpit can tune, and the handoff that tells the receiver the aircraft is
// theirs. Into Ottawa Toronto Center told POE2259 "contact Montreal Center
// one three four point six seven five" with neither; the console's own pilot
// tunes from the element, stayed on Toronto's channel, and circled the field
// at the level it had been caught at.
func TestACheckInAcceptedOffFrequencyIsTransferredWhole(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "23000"}))
	h.Receiving(scenario.ReceiverSilent)
	h.World(flying(-81, 23000, 270))

	stood, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	offer := offered(t, stood.Coordination)

	answer := contract.AnswerHandoff(contract.CoordinationEvent{
		Kind: offer.Kind, From: offer.From, To: offer.To, FromStation: "CZUL_CTR", Offer: offer.Offer,
	}, offer.To, offer.StationID, true, "test")
	h.Tune(0)
	accepted, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: answer.Kind, From: answer.From, To: answer.To, Payload: answer.Payload,
		FromStation: offer.StationID, Offer: answer.Offer,
	})
	require.NoError(t, err)
	require.Nil(t, accepted.Transmission, "the pilot cannot be reached")

	h.Tune(centreChannel)
	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
	assert.Contains(t, result.Transmission.Elements, contract.Contact("CZYZ_CTR", 133400000))
	handed := false
	for _, effect := range result.Coordination {
		handed = handed || (effect.Kind == "center.handoff" && effect.StationID == "CZYZ_CTR")
	}
	assert.True(t, handed, "the receiver is told the aircraft is theirs: %+v", result.Coordination)
}

// Refused, the aircraft that called is this position's, and the check-in is
// answered.
func TestACheckInTheNextPositionRefusesIsIdentifiedHere(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "23000"}))
	h.Receiving(scenario.ReceiverRefuses)

	result, err := h.World(flying(-81, 23000, 270)).Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact.", result.Transmission.Text)
	assert.True(t, centerState(t, h).Identified)
}

// The receiving side. Offered an aircraft deep in the offering centre's sky
// and flying away from this one, this position would hand it straight back,
// so it refuses.
func TestAnOfferThisPositionWouldHandStraightBackIsRefused(t *testing.T) {
	h := working(t, judging("check_in", 0.95, nil))

	result, err := h.World(flying(-81, 23000, 270)).Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationHandoffOffer, From: contract.RoleCenter, To: contract.RoleCenter,
		FromStation: "CZYZ_CTR", Offer: "offer-1",
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	require.Len(t, result.Coordination, 1)
	answer := result.Coordination[0]
	assert.Equal(t, contract.CoordinationHandoffRefused, answer.Kind)
	assert.Equal(t, "CZYZ_CTR", answer.StationID, "addressed to the position that offered it")
	assert.Equal(t, "offer-1", answer.Offer)
}

// An offer made before the boundary, as it should be (FAA JO 7110.65 5-4-5),
// is taken: the aircraft is still in the offering centre's sky and its track
// takes it into this one's within the minute.
func TestAnOfferMadeBeforeTheBoundaryIsAccepted(t *testing.T) {
	h := working(t, judging("check_in", 0.95, nil))

	result, err := h.World(flying(-80.05, 23000, 90)).Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationHandoffOffer, From: contract.RoleCenter, To: contract.RoleCenter,
		FromStation: "CZYZ_CTR", Offer: "offer-1",
	})
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffAccepted, result.Coordination[0].Kind)
}

func TestAVerticalHandoffBetweenCentresUsesTheOfferedAltitude(t *testing.T) {
	ctx := context.Background()
	lower := contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "Montreal Centre",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
	upper := contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "Toronto Centre",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
	module := center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{"altitude_ft": "23000"}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, _, altitude float64) (contract.StationView, bool, error) {
			if altitude >= 22000 {
				return upper, true, nil
			}
			return lower, true, nil
		}),
	})
	sender, err := scenario.New(module)
	require.NoError(t, err)
	sender.Station(lower).Tune(centreChannel).World(flying(-79, 20000, 270))
	_, err = sender.Pilot(ctx, "Montreal Centre, TEST123, flight level two three zero")
	require.NoError(t, err)
	sender.Receiving(scenario.ReceiverSilent)
	result, err := sender.World(flying(-79, 21000, 270)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	offer := offered(t, result.Coordination)
	require.Equal(t, upper.ID, offer.StationID)
	require.JSONEq(t, `{"altitudeFt":23000}`, string(offer.Payload))

	receiver, err := scenario.New(module)
	require.NoError(t, err)
	receiver.Station(upper).Tune(centreChannel).World(flying(-79, 21000, 270))
	answer, err := receiver.Coordination(ctx, contract.CoordinationEvent{
		Kind: offer.Kind, From: offer.From, To: offer.To, FromStation: lower.ID, Offer: offer.Offer, Payload: offer.Payload,
	})
	require.NoError(t, err)
	require.Len(t, answer.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffAccepted, answer.Coordination[0].Kind)
}
