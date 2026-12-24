package oceanic_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The handoff protocol, Oceanic's side of it (docs/architecture/handoffs.md):
// an aircraft leaving the area is offered to the next position before the pilot
// is told to contact it, and an offer made to this position is refused only
// where taking the aircraft would mean handing it straight back.
//
// The harness answers an offer the way the scenario says the next position
// does. A scenario about the offer itself leaves it silent.

// overShanwick is an aircraft past Gander's half of the ocean and inside
// Shanwick's, which is the boundary this package's areas() draws.
func overShanwick() contract.WorldView { return overWater(-20, 35000) }

// offered is the handoff offer in an outcome.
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

// unansweredOceanic is Gander, which answers nothing offered to it, so an offer
// it makes stays outstanding and its own deadline decides.
func unansweredOceanic(t *testing.T, model ...contract.LanguageModel) *scenario.Harness {
	t.Helper()
	chosen := judging("unknown", 0.9, nil)
	if len(model) > 0 {
		chosen = model[0]
	}
	h := working(t, chosen)
	h.Receiving(scenario.ReceiverSilent)
	return h
}

func TestAHandoffIsOfferedBeforeThePilotIsTold(t *testing.T) {
	h := unansweredOceanic(t)

	result, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing is said before the next position has answered")

	offer := offered(t, result.Coordination)
	assert.Equal(t, "EGGX_OCEANIC", offer.StationID)
	assert.Equal(t, contract.RoleOceanic, offer.To)
	assert.Equal(t, shanwick, offer.ChannelHz, "the offer reaches the position on its own channel")

	state := oceanicState(t, h)
	assert.Empty(t, state.HandedTo, "offered, not handed")
	require.NotNil(t, state.Offers.Pending)
	require.Len(t, result.Timers, 1, "and the offer bounds its own wait")
	assert.Equal(t, "oceanic.handoff_answer_due", result.Timers[0].Kind)
}

// Silence is not refusal: an offer nobody answers transfers the aircraft
// anyway, because it is leaving this position's sky either way.
func TestAnUnansweredOfferTransfersTheAircraftAnyway(t *testing.T) {
	h := unansweredOceanic(t)
	standBy, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, standBy.Timers, 1)

	transferred, err := h.Advance(contract.HandoffAnswerWindow).Fire(context.Background(), standBy.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, transferred.Transmission)
	assert.Equal(t, "TEST123, contact Shanwick Oceanic eight point eight seven niner.",
		transferred.Transmission.Text, "the offer's own words are what is said")
	assert.Equal(t, string(contract.RoleOceanic), oceanicState(t, h).HandedTo)
}

// The deadline fires once. Firing it again after the offer is done with says
// nothing and moves nothing.
func TestAnAnsweredOffersDeadlineSaysNothing(t *testing.T) {
	h := unansweredOceanic(t)
	standBy, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, standBy.Timers, 1)

	_, err = h.Advance(contract.HandoffAnswerWindow).Fire(context.Background(), standBy.Timers[0])
	require.NoError(t, err)

	again, err := h.Fire(context.Background(), standBy.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "oceanic_handoff_offer_already_answered", again.NoActionReason)
	assert.Equal(t, string(contract.RoleOceanic), oceanicState(t, h).HandedTo)
}

// A refusal leaves the aircraft where it is, and is not made again to the same
// position straight away.
func TestARefusedHandoffKeepsTheAircraft(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	h.Receiving(scenario.ReceiverRefuses)

	refused, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, refused.Transmission, "the pilot is not sent anywhere")
	state := oceanicState(t, h)
	assert.Empty(t, state.HandedTo)
	assert.Equal(t, "EGGX_OCEANIC", state.Offers.RefusedBy)

	h.Receiving(scenario.ReceiverSilent)
	again, err := h.Advance(10*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "oceanic_handoff_refused_kept", again.NoActionReason)
	for _, effect := range again.Coordination {
		assert.NotEqual(t, contract.CoordinationHandoffOffer, effect.Kind, "not offered again at once")
	}

	later, err := h.Advance(contract.HandoffRefusalHold).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "EGGX_OCEANIC", offered(t, later.Coordination).StationID,
		"asked again once the hold is over")
}

// An offer already outstanding is not made again while it waits.
func TestAnOfferAlreadyOutstandingIsNotMadeAgain(t *testing.T) {
	h := unansweredOceanic(t)
	first, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, first.Timers, 1)

	second, err := h.Advance(5*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, second.Transmission)
	assert.Equal(t, "oceanic_handoff_offer_outstanding", second.NoActionReason)
	for _, effect := range second.Coordination {
		assert.NotEqual(t, contract.CoordinationHandoffOffer, effect.Kind)
	}
}

// An answer that is not about the offer outstanding changes nothing: the offer
// still waits, and the aircraft is not moved on an answer to some other one.
func TestAnAnswerToAnotherOfferChangesNothing(t *testing.T) {
	h := unansweredOceanic(t)
	first, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	offer := offered(t, first.Coordination)

	answer := contract.AnswerHandoff(contract.CoordinationEvent{
		Kind: offer.Kind, From: offer.From, To: offer.To, FromStation: offer.StationID, Offer: "another-offer",
	}, offer.To, offer.StationID, true, "test")
	stale, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: answer.Kind, From: answer.From, To: answer.To, Payload: answer.Payload,
		FromStation: offer.StationID, Offer: "another-offer",
	})
	require.NoError(t, err)
	assert.Nil(t, stale.Transmission)
	assert.Equal(t, "oceanic_handoff_answer_stale", stale.NoActionReason)

	held := oceanicState(t, h)
	require.NotNil(t, held.Offers.Pending)
	assert.Equal(t, "EGGX_OCEANIC", held.Offers.Pending.Station, "the offer still waits")
	assert.Empty(t, held.HandedTo)
}

// An aircraft already handed on is not handed on again, however long it stays
// past the boundary.
func TestAnAircraftAlreadyHandedOnStaysHanded(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	crossed, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, crossed.Transmission)

	again, err := h.World(overWater(-25, 35000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "oceanic_already_handed_this_aircraft_on", again.NoActionReason)
}

// The receiving side (contract.HandoffDesk.Reply): an offer is taken unless
// taking the aircraft would mean handing it straight back, which is only where
// the sky it is in belongs to the position offering it and not to this one.
func TestAnOfferMadeToThisPositionIsAnswered(t *testing.T) {
	for _, one := range []struct {
		name string
		// Aircraft puts the aircraft where the published area says it is.
		world       contract.WorldView
		fromStation string
		from        contract.Role
		want        string
		why         string
	}{
		{
			name: "already in the offerer's own sky", world: overShanwick(),
			fromStation: "EGGX_OCEANIC", from: contract.RoleOceanic,
			want: contract.CoordinationHandoffRefused,
			why:  "it would go straight back to Shanwick",
		},
		{
			name: "still in this position's own sky", world: overWater(-40, 35000),
			fromStation: "CZQX_OCEANIC", from: contract.RoleOceanic,
			want: contract.CoordinationHandoffAccepted,
			why:  "the oceanic area starts where the domestic one ends",
		},
		{
			name: "in a position nobody here offered from", world: overShanwick(),
			fromStation: "CZQX_CTR", from: contract.RoleCenter,
			want: contract.CoordinationHandoffAccepted,
			why:  "the sky it is in is not the offerer's",
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			h := unansweredOceanic(t)
			result, err := h.World(one.world).Coordination(context.Background(), contract.CoordinationEvent{
				Kind: contract.CoordinationHandoffOffer, From: one.from, To: contract.RoleOceanic,
				FromStation: one.fromStation, Offer: "offer-1",
			})
			require.NoError(t, err)
			assert.Nil(t, result.Transmission, one.why)
			require.Len(t, result.Coordination, 1)
			answer := result.Coordination[0]
			assert.Equal(t, one.want, answer.Kind)
			assert.Equal(t, one.fromStation, answer.StationID, "addressed to the position that offered it")
			assert.Equal(t, "offer-1", answer.Offer)
		})
	}
}

// An offer that names no position is taken: there is nobody to hand it back to.
func TestAnOfferFromNoPositionInParticularIsTaken(t *testing.T) {
	h := unansweredOceanic(t)
	result, err := h.World(overShanwick()).Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationHandoffOffer, From: contract.RoleCenter, To: contract.RoleOceanic,
		Offer: "offer-1",
	})
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffAccepted, result.Coordination[0].Kind)
}

// handedOn is the coordination that tells the next position the aircraft is
// theirs, and what it says it is flying.
func handedOn(t *testing.T, effects []contract.CoordinationEffect) struct {
	Callsign   string `json:"callsign"`
	AltitudeFt int    `json:"altitudeFt"`
} {
	t.Helper()
	for _, effect := range effects {
		if effect.Kind != "oceanic.handoff" {
			continue
		}
		var handed struct {
			Callsign   string `json:"callsign"`
			AltitudeFt int    `json:"altitudeFt"`
		}
		require.NoError(t, json.Unmarshal(effect.Payload, &handed))
		return handed
	}
	require.Fail(t, "no handoff coordinated", "%+v", effects)
	return struct {
		Callsign   string `json:"callsign"`
		AltitudeFt int    `json:"altitudeFt"`
	}{}
}

// transferredToShanwick is what is said and told once the aircraft has crossed
// into Shanwick's sky and Shanwick has not answered the offer in time.
func transferredToShanwick(t *testing.T, h *scenario.Harness) atcruntime.Result {
	t.Helper()
	ctx := context.Background()
	moved, err := h.World(overShanwick()).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, moved.Timers, 1)

	transferred, err := h.Advance(contract.HandoffAnswerWindow).Fire(ctx, moved.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, transferred.Transmission)
	return transferred
}

// The next position is told the level this position put the aircraft at, not
// the one it happened to be flying when the boundary was crossed. A pilot
// climbing through three five zero and cleared three seven zero is handed on at
// three seven zero, and the position taking it does not ask again.
func TestTheLevelHandedOnIsTheOneThisPositionGave(t *testing.T) {
	h := unansweredOceanic(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	ctx := context.Background()

	issued, err := h.Pilot(ctx, "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.NotNil(t, oceanicState(t, h).Assigned)

	handed := handedOn(t, transferredToShanwick(t, h).Coordination)
	assert.Equal(t, "TEST123", handed.Callsign)
	assert.Equal(t, 37000, handed.AltitudeFt)
}

// Where this position assigned nothing, what the pilot reported is what is
// handed on: it is the only level anyone here knows about.
func TestTheReportedLevelIsHandedOnWhereNothingWasAssigned(t *testing.T) {
	h := unansweredOceanic(t, judging("position_report", 0.95, map[string]string{"altitude_ft": "35000"}))
	ctx := context.Background()

	_, err := h.Pilot(ctx, "gander, position five one north five zero west, flight level three five zero")
	require.NoError(t, err)
	require.Nil(t, oceanicState(t, h).Assigned)

	assert.Equal(t, 35000, handedOn(t, transferredToShanwick(t, h).Coordination).AltitudeFt)
}

// The protocol is between radar positions. A position taking the aircraft that
// is not in it — the surface, say, where the published area puts the sky — is
// told at once, because there is nobody on the other end to ask and an aircraft
// leaving the area is not held for an answer that cannot come.
func TestAnAircraftHandedOutsideTheProtocolIsToldAtOnce(t *testing.T) {
	tower := contract.StationView{ID: "CYYT_TWR", Facility: "CYYT", Name: "St John's Tower",
		Role: contract.RoleTower, FrequencyHz: 118_100_000}
	h, err := scenarioFor(oceanic.Dependencies{
		Model: &contract.AbsentModel{},
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return tower, true, nil
		}),
	})
	require.NoError(t, err)

	result, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact St John's Tower")

	for _, effect := range result.Coordination {
		assert.Equal(t, "oceanic.handoff", effect.Kind, "told, not offered")
		assert.Empty(t, effect.Offer)
	}
	assert.Empty(t, result.Timers, "and there is no offer to wait for")
	assert.Equal(t, string(contract.RoleTower), oceanicState(t, h).HandedTo)
}
