package delivery_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Where the transponder code comes from, and when it is given back. It is
// reserved from a pool because the flight ID names the plugin installation, so
// a code derived from it would be the same for every flight that pilot makes.

// pool is an in-memory allocator with the store's own rules.
type pool struct {
	mu       sync.Mutex
	byCode   map[string]string
	byFlight map[string]string
	failure  error
	full     bool
	released []string
}

func newPool() *pool {
	return &pool{byCode: map[string]string{}, byFlight: map[string]string{}}
}

func (p *pool) Assign(_ context.Context, flightID, preferred string) (string, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return "", false, p.failure
	}
	if held, ok := p.byFlight[flightID]; ok {
		return held, true, nil
	}
	if p.full {
		return "", false, nil
	}
	code := preferred
	if !contract.DiscreteCode(code) {
		code = "0271"
	}
	for range 4096 {
		if _, held := p.byCode[code]; !held && contract.DiscreteCode(code) {
			p.byCode[code], p.byFlight[flightID] = flightID, code
			return code, true, nil
		}
		code = nextCode(code)
	}
	return "", false, nil
}

func (p *pool) Release(_ context.Context, flightID, code string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return p.failure
	}
	p.released = append(p.released, code)
	if p.byCode[code] == flightID {
		delete(p.byCode, code)
		delete(p.byFlight, flightID)
	}
	return nil
}

func (p *pool) holder(code string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.byCode[code]
}

func (p *pool) gaveBack() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.released...)
}

// nextCode walks the octal space the way the store does.
func nextCode(code string) string {
	value := 0
	for _, digit := range code {
		value = value*8 + int(digit-'0')
	}
	value = (value + 1) % 4096
	digits := []byte("0000")
	for i := 3; i >= 0; i-- {
		digits[i] = byte('0' + value%8)
		value /= 8
	}
	return string(digits)
}

// clearingWith is Delivery at Ottawa with a pool and a board behind it.
func clearingWith(t *testing.T, codes contract.BeaconCodes, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
		Strips: newBoard(), Codes: codes,
	})
}

func requestingIFR() *speaking {
	return &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}}
}

// The code in the clearance is the one the pool gave out, and the pool knows
// who holds it.
func TestTheCodeInTheClearanceComesFromThePool(t *testing.T) {
	codes := newPool()
	h := clearingWith(t, codes, requestingIFR())

	text, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.True(t, contract.DiscreteCode(clearance.Squawk))
	assert.Contains(t, text, "squawk "+spokenDigits(clearance.Squawk))
	assert.Equal(t, "flight-1", codes.holder(clearance.Squawk))
}

// A reissued clearance, a correction and a recovered turn all ask the pool
// again, and all must get the same code.
func TestAskingAgainKeepsTheCodeThePilotWroteDown(t *testing.T) {
	codes := newPool()
	model := requestingIFR()
	h := clearingWith(t, codes, model)
	_, first := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	h.Advance(time.Minute)
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "15000"},
	})
	_, amended := issuedClearance(t, h, "request one five thousand instead")

	assert.Equal(t, first.Squawk, amended.Squawk,
		"an amendment changes the level, not the aircraft's identity to radar")
	assert.Empty(t, codes.gaveBack(), "and nothing was released on the way")
}

// Cancelling a clearance frees its code for another aircraft.
func TestCancellingGivesTheCodeBack(t *testing.T) {
	codes := newPool()
	model := requestingIFR()
	h := clearingWith(t, codes, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	model.turns = append(model.turns, judgementStub{Intent: "cancel", Confidence: 0.95})
	result, err := h.Pilot(context.Background(), "cancel our IFR, test one two three")
	require.NoError(t, err)

	assert.Equal(t, []string{clearance.Squawk}, codes.gaveBack())
	assert.Empty(t, codes.holder(clearance.Squawk))
	assert.Equal(t, clearance.Squawk, releasedCode(t, result))
}

// A clearance the aircraft never received gives its code back.
func TestAClearanceTheAircraftNeverHeardGivesItsCodeBack(t *testing.T) {
	codes := newPool()
	h := clearingWith(t, codes, requestingIFR())
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)

	assert.Equal(t, []string{clearance.Squawk}, codes.gaveBack())
	assert.Empty(t, codes.holder(clearance.Squawk))
}

// A session that ends gives its code back.
func TestASessionThatEndsGivesTheCodeBack(t *testing.T) {
	codes := newPool()
	h := clearingWith(t, codes, requestingIFR())
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	_, err = h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)

	assert.Equal(t, []string{clearance.Squawk}, codes.gaveBack())
}

// The flight ID names the plugin installation, not one flight, so a new session
// for the same installation must start at a new candidate code.
func TestANewSessionForTheSameInstallationGetsANewCode(t *testing.T) {
	codes := newPool()
	model := requestingIFR()
	h := clearingWith(t, codes, model)
	_, first := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)

	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	})
	_, second := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	assert.NotEqual(t, first.Squawk, second.Squawk)
}

// A clearance cannot be issued without a code, so a facility that has run out
// tells the pilot to stand by.
func TestAFacilityOutOfCodesStandsThePilotBy(t *testing.T) {
	codes := newPool()
	codes.full = true
	h := clearingWith(t, codes, requestingIFR())

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, stand by.", result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// When the pool cannot be reached, the clearance goes out on a derived code and
// the record says the code was not reserved.
func TestAPoolThatCannotBeReachedStillClearsTheAircraft(t *testing.T) {
	codes := newPool()
	codes.failure = errors.New("redis is not answering")
	h := clearingWith(t, codes, requestingIFR())

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared to")

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, contract.DiscreteCode(state.Clearance.Squawk))
	assert.Equal(t, "redis is not answering", unreservedReason(t, result))
}

// The pool is optional at construction.
func TestAConsoleWithNoPoolStillClearsAircraft(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: requestingIFR(), Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.True(t, contract.DiscreteCode(clearance.Squawk))
}

// Two flights on one console get different codes.
func TestTwoFlightsOnOneConsoleGetDifferentCodes(t *testing.T) {
	codes := newPool()

	first := clearingWith(t, codes, requestingIFR())
	_, one := issuedClearance(t, first, "IFR to CYYZ, flight level two three zero")

	second := clearingWith(t, codes, requestingIFR())
	second.Flight(contract.FlightView{
		ID: "flight-2", Callsign: "TEST456", ActiveFrequencyHz: deliveryChannel,
	})
	_, two := issuedClearance(t, second, "IFR to CYYZ, flight level two three zero")

	assert.NotEqual(t, one.Squawk, two.Squawk)
}

func releasedCode(t *testing.T, result atcruntime.Result) string {
	t.Helper()
	return payloadField(t, result, "delivery.code_released", "code")
}

func unreservedReason(t *testing.T, result atcruntime.Result) string {
	t.Helper()
	return payloadField(t, result, "delivery.code_unreserved", "reason")
}

func payloadField(t *testing.T, result atcruntime.Result, kind, field string) string {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != kind {
			continue
		}
		var payload map[string]any
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		if value, ok := payload[field].(string); ok {
			return value
		}
	}
	return ""
}
