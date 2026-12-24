package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// G40. A taxi to a runway across another runway carries two runways, and
// reaching the one at the end used to hand the aircraft to nobody.
//
// A live aircraft at CYYZ sat at the threshold of 05. It had been taxied to 05
// holding short of 15R, missed the hold short reissued when Tower handed it
// back from crossing 15L, crossed 15R, taxied on to its departure runway and
// reported holding short of it:
//
//	16:17:18  Pilot   ...hold short of runway 05.
//	16:17:18  Ground  AC21, roger.
//
// Both of the ways Ground finishes a taxi compared the aircraft against the
// hold short alone. The pilot's report did not match "15R", so it was a report
// about pavement Ground knew nothing about. Ground's own eyes were watching the
// hold lines for 15R, which the aeroplane was past. Nothing offered it to
// Tower, and the pilot eventually tuned Tower themselves — putting the aircraft
// somewhere Ground could not transmit to at all, which is how it was found.

// acrossToZeroFive taxis an aircraft to runway 25 with runway 14 in the way,
// which is the FAA-COMPLEX shape of the same thing: a destination runway and a
// different runway to stop at first.
func acrossToTwoFive(t *testing.T, later ...judgementStub) *scenario.Harness {
	t.Helper()
	h := atTheHold(t, taxiingToTwoFive(later...))
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	require.Equal(t, "25", state.Taxi.Destination)
	require.Equal(t, "14", state.Taxi.HoldShort, "with another runway in the way")
	return h
}

// The report that was answered "roger". The aircraft is at the runway it was
// taxied to, and that is Tower's.
func TestReportingTheDestinationRunwayOffersTheAircraftToTower(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"},
	})

	h.World(at("hold25"))
	result, err := h.Pilot(context.Background(), "holding short runway two five, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing is said until Tower has taken it")
	assert.NotContains(t, result.NoActionReason, "roger")

	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "ground.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleTower, result.Coordination[0].To)
	assert.Equal(t, "25", groundState(t, h).OfferedToTower)
}

// And Tower taking it is what sends the pilot, so the aeroplane is not left at
// the threshold with a frequency nobody gave it.
func TestTheDestinationHandoffCompletesTheTaxi(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"},
	})
	h.World(at("hold25"))
	_, err := h.Pilot(context.Background(), "holding short runway two five, test one two three")
	require.NoError(t, err)

	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "25"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}

// The runway in the way still means what it meant. A report at the hold short
// is a crossing, not a departure, and it is answered first because it is the
// nearer of the two.
func TestReportingTheHoldShortIsStillACrossing(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"},
	})

	result, err := h.Pilot(context.Background(), "holding short runway one four, test one two three")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "14", groundState(t, h).OfferedToTower)
	assert.Equal(t, handoffPurpose(t, result.Coordination[0]), "crossing")
}

// Ground's own eyes, which had the same blind spot and are fixed with it: the
// two halves of this must not answer differently depending on which came first.
func TestGroundSeesTheAircraftReachItsDepartureRunway(t *testing.T) {
	h := acrossToTwoFive(t)

	// Past the runway that was in the way, stopped at the one it was sent to.
	h.World(at("hold25"))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "25", groundState(t, h).OfferedToTower,
		"offered for departure without waiting to be told")
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, handoffPurpose(t, result.Coordination[0]), "departure")
}

// Still short of the runway in the way, this is the crossing it always was.
func TestGroundStillSeesTheRunwayInTheWayFirst(t *testing.T) {
	h := acrossToTwoFive(t)

	h.World(at("hold14"))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "14", groundState(t, h).OfferedToTower)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, handoffPurpose(t, result.Coordination[0]), "crossing")
}

// A report about pavement this taxi has nothing to do with is still just
// acknowledged. Widening what counts as arriving must not turn every runway
// name into a handoff.
func TestAReportAboutAnotherRunwayIsStillOnlyAcknowledged(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "07"},
	})

	result, err := h.Pilot(context.Background(), "holding short runway zero seven, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger")
	assert.Empty(t, groundState(t, h).OfferedToTower)
}

// handoffPurpose is why Ground gave the aircraft to Tower.
func handoffPurpose(t *testing.T, event contract.CoordinationEffect) string {
	t.Helper()
	var payload map[string]string
	require.NoError(t, json.Unmarshal(event.Payload, &payload))
	return payload["purpose"]
}
