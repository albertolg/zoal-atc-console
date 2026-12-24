package delivery_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// turningRunway is the runway in use, until the test turns the field round.
type turningRunway struct {
	mu     sync.Mutex
	runway string
}

func (r *turningRunway) set(runway string) { r.mu.Lock(); r.runway = runway; r.mu.Unlock() }

func (r *turningRunway) configuration() contract.Configuration {
	return contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !strings.EqualFold(icao, "CYYZ") {
			return contract.RunwayInUse{}, false, nil
		}
		return contract.RunwayInUse{Runway: r.runway}, true, nil
	})
}

func turningDelivery(t *testing.T, runway *turningRunway, procedures []contract.Procedure, plan contract.FlightPlan, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	fields, _ := departingUnder(t, "USA United States", "", procedures)
	return working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: &speaking{turns: turns}, Airports: fields, Stations: stations(),
		Plans: filed(plan), Field: runway.configuration(),
	})
}

// A clearance on a departure procedure the field stopped departing is amended
// onto the one for the runway now in use, while the pilot is still on the
// frequency to hear it (#1230). Before, the aircraft kept a SID off a runway
// nobody was using.
func TestADepartureOffARunwayNoLongerInUseIsAmended(t *testing.T) {
	runway := &turningRunway{runway: "01L"}
	h := turningDelivery(t, runway, []contract.Procedure{sstik5(), sahey4()},
		tahoe("SSTIK5 KAYEX V6 SWR DCT"), asksForClearance())
	_, first := issuedClearance(t, h, "request IFR clearance")
	require.Equal(t, "SSTIK5", first.Departure)

	quiet, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if quiet.Transmission != nil {
		assert.NotContains(t, quiet.Transmission.Text, "amended", "nothing has changed")
	}

	runway.set("10L")
	amended, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, amended.Transmission)
	assert.Contains(t, amended.Transmission.Text, "amended clearance")
	assert.Contains(t, amended.Transmission.Text, "SAHEY four departure")
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, "SAHEY4", state.Clearance.Departure)
	assert.True(t, state.Clearance.Amended)
	assert.Equal(t, first.Squawk, state.Clearance.Squawk, "the code is the aircraft's")

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "amended clearance", "amended once")
	}
}

// A clearance whose procedure still serves the new runway stands.
func TestADepartureThatServesTheNewRunwayIsNotAmended(t *testing.T) {
	runway := &turningRunway{runway: "01L"}
	h := turningDelivery(t, runway, []contract.Procedure{sstik5()},
		tahoe("SSTIK5 KAYEX V6 SWR DCT"), asksForClearance())
	_, first := issuedClearance(t, h, "request IFR clearance")
	require.Equal(t, "SSTIK5", first.Departure)

	runway.set("01R")
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "amended")
	}
	assert.False(t, deliveryState(t, h).Clearance.Amended)
}

// With no filed plan, the clearance is amended from what it already held:
// the pilot who did not call is not asked where they are going.
func TestAnAmendmentWithNoFiledPlanAsksNothing(t *testing.T) {
	runway := &turningRunway{runway: "01L"}
	h := turningDelivery(t, runway, []contract.Procedure{sstik5(), sahey4()},
		contract.FlightPlan{}, judgementStub{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYUL", "altitude_ft": "17000"}})
	_, first := issuedClearance(t, h, "request IFR clearance to Montreal, one seven thousand")
	require.Equal(t, "SSTIK5", first.Departure)

	runway.set("10L")
	amended, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, amended.Transmission)
	assert.Contains(t, amended.Transmission.Text, "amended clearance, cleared to Montreal Trudeau Intl airport")
	assert.Equal(t, "SAHEY4", deliveryState(t, h).Clearance.Departure)
}
