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

// What a clearance becomes once the aircraft has it.
//
// Delivery decided everything and told nobody. The handoff to Ground carried a
// callsign, a destination and a code; the level, the procedure and the route
// stayed in this controller's private state, so the positions that work the
// aircraft afterwards started from whatever the pilot said.

// board is an in-memory public record with the same fence as the real one.
type board struct {
	mu      sync.Mutex
	strips  map[string]contract.Strip
	posts   int
	takes   int
	failure error
}

func newBoard() *board { return &board{strips: map[string]contract.Strip{}} }

func (b *board) Post(_ context.Context, strip contract.Strip) (bool, error) {
	if err := strip.Validate(); err != nil {
		return false, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.posts++
	if b.failure != nil {
		return false, b.failure
	}
	if standing, held := b.strips[strip.FlightID]; held && standing.IssuedAt.After(strip.IssuedAt) {
		return false, nil
	}
	b.strips[strip.FlightID] = strip
	return true, nil
}

func (b *board) Withdraw(_ context.Context, flightID, clearanceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.takes++
	if b.failure != nil {
		return b.failure
	}
	if standing, held := b.strips[flightID]; held && standing.ClearanceID == clearanceID {
		delete(b.strips, flightID)
	}
	return nil
}

func (b *board) Strip(_ context.Context, flightID string) (contract.Strip, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	strip, held := b.strips[flightID]
	return strip, held, nil
}

func (b *board) standing(t *testing.T) (contract.Strip, bool) {
	t.Helper()
	strip, held, err := b.Strip(context.Background(), "flight-1")
	require.NoError(t, err)
	return strip, held
}

// posting is a Delivery controller at Ottawa with a public board behind it.
func posting(t *testing.T, model contract.LanguageModel) (*scenario.Harness, *board) {
	t.Helper()
	record := newBoard()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(), Strips: record,
	})
	return h, record
}

func askingForAClearance() *speaking {
	return &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}}
}

// A clearance said into a radio nobody has answered is not yet a clearance the
// aircraft has. Publishing it as accepted at that point is what 4-2-5 and this
// console's own delivery semantics both refuse.
func TestAClearanceIsNotOnTheBoardUntilTheAircraftHasIt(t *testing.T) {
	h, record := posting(t, askingForAClearance())
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, held := record.standing(t)
	assert.False(t, held, "the radio has not said the aircraft heard it")
	assert.Zero(t, record.posts)
	assert.NotEmpty(t, clearance.ID)
}

// The whole point. What Delivery decided is readable by a position that never
// hears about Delivery.
func TestADeliveredClearanceGoesOnTheBoard(t *testing.T) {
	h, record := posting(t, askingForAClearance())
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	strip, held := record.standing(t)
	require.True(t, held)
	assert.Equal(t, clearance.ID, strip.ClearanceID)
	assert.Equal(t, "CYOW", strip.Facility)
	assert.Equal(t, "CYOW_DEL", strip.IssuedBy)
	assert.Equal(t, "TEST123", strip.Callsign)
	assert.True(t, strip.IFR)
	assert.Equal(t, "CYYZ", strip.DestinationICAO)
	assert.Equal(t, 23000, strip.AltitudeFt)
	assert.Equal(t, clearance.Squawk, strip.SquawkCode)
	assert.False(t, strip.ReadBack, "delivered is not read back")
	assert.True(t, strip.Cleared())
}

// A clearance the aircraft never received was never issued, and it must never
// appear on the board as one that was.
func TestAClearanceTheAircraftNeverReceivedNeverReachesTheBoard(t *testing.T) {
	h, record := posting(t, askingForAClearance())
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)

	_, held := record.standing(t)
	assert.False(t, held)
	assert.Zero(t, record.posts, "nothing was ever posted to withdraw")
}

// A pilot repeating it correctly is the strongest evidence there is, and the
// board says so: a position reading a strip that has not been read back knows
// the aircraft has the clearance and has not confirmed it.
func TestAReadBackClearanceSaysSoOnTheBoard(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	model.turns = append(model.turns, correctReadback(clearance))

	_, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, flight level two three zero, squawk "+clearance.Squawk)
	require.NoError(t, err)

	strip, held := record.standing(t)
	require.True(t, held)
	assert.True(t, strip.ReadBack)
}

// The radio result and the readback arrive in whichever order they arrive, and
// a delivery report must not un-read-back a clearance the pilot has already
// repeated correctly.
func TestADeliveryReportAfterAReadbackDoesNotUndoIt(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	model.turns = append(model.turns, correctReadback(clearance))
	_, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, flight level two three zero, squawk "+clearance.Squawk)
	require.NoError(t, err)

	_, err = h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	strip, held := record.standing(t)
	require.True(t, held)
	assert.True(t, strip.ReadBack, "the pilot read it back; a radio report is weaker evidence")
}

// A pilot giving a clearance back takes it off the board. Leaving it there is
// an aircraft every later position believes is departing.
func TestACancelledClearanceLeavesTheBoard(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)
	_, held := record.standing(t)
	require.True(t, held)

	model.turns = append(model.turns, judgementStub{Intent: "cancel", Confidence: 0.95})
	_, err = h.Pilot(context.Background(), "cancel our IFR, test one two three")
	require.NoError(t, err)

	_, held = record.standing(t)
	assert.False(t, held)
}

// A pilot who has declared an emergency is not departing on the clearance they
// were copying, and this controller already withdraws it. The board follows.
func TestAnEmergencyTakesTheClearanceOffTheBoard(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	model.turns = append(model.turns, judgementStub{
		Intent: "distress", Confidence: 0.95, Slots: map[string]string{"problem": "engine failure"},
	})
	_, err = h.Pilot(context.Background(), "mayday mayday mayday, test one two three, engine failure")
	require.NoError(t, err)

	_, held := record.standing(t)
	assert.False(t, held)
}

// The clearance belonged to a flight that is over. Whoever is in front of this
// controller now, it is not the aircraft that was issued it.
func TestASessionThatEndsTakesItsClearanceOffTheBoard(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	_, err = h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)

	_, held := record.standing(t)
	assert.False(t, held)
}

// An amendment replaces the strip rather than joining it. One flight has one
// clearance, and a later position reading two would not know which it is.
func TestAnAmendmentReplacesTheStrip(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, first := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: first.ID, Delivered: true,
	})
	require.NoError(t, err)

	h.Advance(time.Minute)
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "15000"},
	})
	_, second := issuedClearance(t, h, "test one two three, request flight level one five zero instead")
	require.NotEqual(t, first.ID, second.ID)
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: second.ID, Delivered: true,
	})
	require.NoError(t, err)

	strip, held := record.standing(t)
	require.True(t, held)
	assert.Equal(t, second.ID, strip.ClearanceID)
	assert.Equal(t, 15000, strip.AltitudeFt)
	assert.True(t, strip.Amended)
}

// A record nobody is waiting on must not dead-letter a turn that has already
// gone out over the radio. The pilot is answered and the failure is written
// down, because a strip that could not be posted is why a later position does
// not know about a clearance the pilot heard perfectly well.
func TestABoardThatFailsIsRecordedRatherThanFatal(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	record.failure = errors.New("redis is not answering")

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "redis is not answering", stripIssue(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.False(t, state.Clearance.Posted, "the clearance stands and the board does not know")
}

// A console with no board still clears aircraft. Every port here is optional at
// construction, and a missing one produces a safe outcome rather than a panic.
func TestAConsoleWithNoBoardStillClearsAircraft(t *testing.T) {
	model := askingForAClearance()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)
	assert.True(t, deliveryState(t, h).Clearance.Heard)
}

// The board carries what the aircraft is cleared to do and nothing about how
// the conversation went. What Delivery asked, what it refused and how many
// times it reminded somebody are its own business.
func TestTheBoardCarriesTheClearanceAndNotTheConversation(t *testing.T) {
	model := askingForAClearance()
	h, record := posting(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	strip, _ := record.standing(t)
	body, err := json.Marshal(strip)
	require.NoError(t, err)
	for _, private := range []string{"reminders", "routeNone", "departureNone", "text", "destinationFrom"} {
		assert.NotContains(t, string(body), private,
			"%s is Delivery's own business", private)
	}
}

// stripIssue is the controller's own record of what the board did with a
// clearance, read from the journal.
func stripIssue(t *testing.T, result atcruntime.Result) string {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.strip_posted" {
			continue
		}
		var payload struct {
			Issue string `json:"issue"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Issue
	}
	return ""
}
