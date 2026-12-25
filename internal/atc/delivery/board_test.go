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

// The strip Delivery posts to the public board, which is how the positions that
// work the aircraft later learn its level, procedure and route.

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

// A clearance is posted only once the aircraft has received it (4-2-5).
func TestAClearanceIsNotOnTheBoardUntilTheAircraftHasIt(t *testing.T) {
	h, record := posting(t, askingForAClearance())
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	_, held := record.standing(t)
	assert.False(t, held, "the radio has not said the aircraft heard it")
	assert.Zero(t, record.posts)
	assert.NotEmpty(t, clearance.ID)
}

// A delivered clearance is readable by a position that never talks to Delivery.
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

// A clearance the aircraft never received never appears on the board.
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

// The board tells a clearance that has been read back from one that was only
// delivered.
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

// The delivery result and the readback arrive in either order, and a late
// delivery result must not undo a correct readback.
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

// A cancelled clearance leaves the board, so later positions do not expect the
// aircraft to depart.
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

// An emergency withdraws the clearance, and the board follows.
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

// A clearance belongs to one flight session and leaves the board when it ends.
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

// An amendment replaces the strip rather than adding a second one: a flight has
// one clearance.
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

// A failed post must not dead-letter a turn that has already gone out over the
// radio. The pilot is answered and the failure is journalled, since it explains
// why a later position does not know about the clearance.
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

// The board is optional at construction, and Delivery still clears aircraft
// without one.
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

// The board carries what the aircraft is cleared to do, not what Delivery
// asked, refused or reminded.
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
