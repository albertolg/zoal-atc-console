package transmission_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// overruling is a station somebody else is speaking for, so what is decided stays in
// line until it is let go.
type overruling struct {
	*frequency
	version uint64
}

func newOverruling(t *testing.T) *overruling {
	t.Helper()
	o := &overruling{frequency: newFrequency(t)}
	held, err := o.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	return o
}

// says is Approach deciding something, each after the last.
func (o *overruling) says(flightID, id string, category contract.TransmissionCategory, elements ...contract.Element) event.Delivery {
	o.t.Helper()
	o.version++
	at := o.now.Add(time.Duration(o.version) * time.Second)
	envelope, err := event.New(id, event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		InputEventID: id + ":input", Role: contract.RoleApproach, FlightID: flightID, StationID: airtimeStation, StateVersion: o.version,
		Outcome: contract.Outcome{Transmission: &contract.Transmission{ID: id, Role: contract.RoleApproach, StationID: airtimeStation,
			FrequencyHz: airtimeChannel, Category: category, Text: id, Elements: elements}},
	})
	require.NoError(o.t, err)
	envelope.FlightID, envelope.StationID = flightID, airtimeStation
	delivery := event.Delivery{Event: envelope}
	require.NoError(o.t, o.worker.Process(o.t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleApproach), delivery))
	return delivery
}

// free lets the station go and has it drained. The aircraft then hears what is left.
func (o *overruling) free() []string {
	o.t.Helper()
	require.NoError(o.t, o.airtime.Yield(o.t.Context(), airtimeStation, "console-b"))
	o.says("another", "last", contract.CategoryInstruction)
	return o.aired()
}

// unsaid is what Approach is told was never said to the flight.
func (o *overruling) unsaid(flightID string) (ids []string) {
	o.t.Helper()
	stream := atcruntime.InputStreamFor(contract.RoleApproach, flightID)
	require.NoError(o.t, o.streams.EnsureGroup(o.t.Context(), stream, "overruled"))
	told, err := o.streams.ReadNew(o.t.Context(), stream, "overruled", "reader", 16, 50*time.Millisecond)
	require.NoError(o.t, err)
	for _, delivery := range told {
		var input contract.Input
		require.NoError(o.t, json.Unmarshal(delivery.Event.Payload, &input))
		require.NotNil(o.t, input.Delivery)
		assert.False(o.t, input.Delivery.Delivered)
		assert.Equal(o.t, contract.DeliveryStale, input.Delivery.Reason, "so that the role decides again")
		ids = append(ids, input.Delivery.TransmissionID)
	}
	return ids
}

var (
	climbTo10  = contract.Climb(contract.FeetOf(10000))
	descendTo9 = contract.Descend(contract.FeetOf(9000))
	left065    = contract.FlyHeading(65, contract.TurnLeft)
)

// At a simulated Denver VOI760 was told "climb and maintain one zero thousand
// immediately", and 24 seconds later "turn left heading zero six five, descend and
// maintain niner thousand", decided four seconds before the alert. It descended.
func TestNothingOlderIsSaidAfterAnAlertThatSaysWhereToFly(t *testing.T) {
	o := newOverruling(t)
	o.says(airtimeFlight, "turn left and descend", contract.CategoryInstruction, left065, descendTo9)
	o.says(airtimeFlight, "climb immediately", contract.CategorySafetyAlert, climbTo10)
	assert.Equal(t, []string{"climb immediately", "last"}, o.free())
	assert.Equal(t, []string{"turn left and descend"}, o.unsaid(airtimeFlight))
}

// The same for each thing that says where to fly, an approach clearance and a radar
// contact with a level included: all of the call goes back.
func TestAnAlertOverrulesEveryOlderCallThatSaysWhereToFly(t *testing.T) {
	for name, elements := range map[string][]contract.Element{
		"a heading":                     {left065},
		"direct":                        {{Kind: contract.ElementDirectTo, Fix: "FUZZZ"}},
		"radar contact with a level":    contract.Identified(descendTo9),
		"a clearance with no turn":      {{Kind: contract.ElementClearedApproach, Procedure: "I26", Runway: "26"}},
		"a clearance with a turn":       {left065, contract.OnRunway(contract.ElementClearedVisual, "26")},
		"a level with the next channel": {descendTo9, {Kind: contract.ElementContact, Station: "KDEN_TWR"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOverruling(t)
			o.says(airtimeFlight, "older", contract.CategoryInstruction, elements...)
			o.says(airtimeFlight, "turn immediately", contract.CategorySafetyAlert, contract.FlyHeading(100, contract.TurnRight))
			assert.Equal(t, []string{"turn immediately", "last"}, o.free())
			assert.Equal(t, []string{"older"}, o.unsaid(airtimeFlight))
		})
	}
}

// What does not say where to fly, what is for another aircraft and what was decided
// after the alert are all said.
func TestAnAlertLeavesTheRestOfTheLine(t *testing.T) {
	o := newOverruling(t)
	o.says(airtimeFlight, "contact Tower", contract.CategoryInstruction, contract.Element{Kind: contract.ElementContact, Station: "KDEN_TWR"})
	o.says(airtimeFlight, "reduce speed", contract.CategoryInstruction, contract.Speed(210))
	o.says("another", "another descends", contract.CategoryInstruction, descendTo9)
	o.says(airtimeFlight, "climb immediately", contract.CategorySafetyAlert, climbTo10)
	o.says(airtimeFlight, "descend now", contract.CategoryInstruction, descendTo9)
	assert.Equal(t, []string{"climb immediately", "contact Tower", "reduce speed", "another descends", "descend now", "last"}, o.free())
	assert.Empty(t, o.unsaid(airtimeFlight))
}

// An alert that only calls the traffic gives no other way to fly, and the turn in line
// may be the way out of it.
func TestAnAlertWithNoInstructionOverrulesNothing(t *testing.T) {
	o := newOverruling(t)
	o.says(airtimeFlight, "turn left", contract.CategoryInstruction, left065)
	o.says(airtimeFlight, "traffic alert", contract.CategorySafetyAlert)
	assert.Equal(t, []string{"traffic alert", "turn left", "last"}, o.free())
}

// A console that settled the older call as unsaid and stopped has another report it
// once more, and nobody says it.
func TestAnOlderCallSettledByAConsoleThatStoppedIsNotSaid(t *testing.T) {
	o := newOverruling(t)
	older := o.says(airtimeFlight, "older", contract.CategoryInstruction, descendTo9)
	o.says(airtimeFlight, "climb immediately", contract.CategorySafetyAlert, climbTo10)
	report, err := atcruntime.NewControllerInputEnvelope(contract.Input{
		EventID: "older:undelivered", Kind: contract.InputDeliveryResult, OccurredAt: o.now,
		Flight:   contract.FlightView{ID: airtimeFlight},
		Station:  contract.StationView{ID: airtimeStation, Role: contract.RoleApproach, FrequencyHz: airtimeChannel},
		Delivery: &contract.DeliveryResult{TransmissionID: "older", Reason: contract.DeliveryStale},
	})
	require.NoError(t, err)
	_, ours, err := o.airtime.Settle(t.Context(), airtimeStation, "console-b", older.Event.ID, transmission.Settlement{
		Fate: transmission.FateUnsaid, Stream: atcruntime.InputStreamFor(contract.RoleApproach, airtimeFlight), Envelope: report})
	require.NoError(t, err)
	require.True(t, ours)
	assert.Equal(t, []string{"climb immediately", "last"}, o.free())
	assert.Equal(t, []string{"older"}, o.unsaid(airtimeFlight))
}

// Tower takes a clearance onto a runway back for an aircraft in distress on final. Still
// in line behind "hold position", the clearance would have been the last thing said.
func TestAnAlertToHoldPositionOverrulesAClearanceOntoTheRunway(t *testing.T) {
	for _, alert := range []contract.Element{contract.Actionless(contract.ElementHoldPosition), contract.OnRunway(contract.ElementVacate, "25")} {
		for _, cleared := range []contract.ElementKind{contract.ElementClearedTakeoff, contract.ElementLineUpAndWait, contract.ElementCrossRunway} {
			t.Run(string(alert.Kind)+" over "+string(cleared), func(t *testing.T) {
				o := newOverruling(t)
				o.says(airtimeFlight, "older", contract.CategoryClearance, contract.OnRunway(cleared, "25"))
				o.says(airtimeFlight, "wind", contract.CategoryAdvisory)
				o.says(airtimeFlight, "stop", contract.CategorySafetyAlert, alert)
				assert.Equal(t, []string{"stop", "wind", "last"}, o.free())
				assert.Equal(t, []string{"older"}, o.unsaid(airtimeFlight))
			})
		}
	}
}

// SKW5250 at Springfield was told to hold position at the runway and then heard the taxi
// that was in line before it. "Contact Tower" moves nobody, and only Tower can let the
// aircraft go on.
func TestAnAlertToHoldPositionOverrulesAnOlderTaxi(t *testing.T) {
	taxi, on := contract.Element{Kind: contract.ElementTaxi, Fix: "D42"}, contract.Element{Kind: contract.ElementContinueTaxi}
	tower := contract.Element{Kind: contract.ElementContact, Station: "tower"}
	for name, c := range map[string]struct {
		alert contract.Element
		said  []string
		ended []string
	}{
		"hold position":   {contract.Actionless(contract.ElementHoldPosition), []string{"stop", "tower", "last"}, []string{"taxi", "on"}},
		"exit the runway": {contract.OnRunway(contract.ElementVacate, "25"), []string{"stop", "taxi", "on", "tower", "last"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOverruling(t)
			o.says(airtimeFlight, "taxi", contract.CategoryInstruction, taxi)
			o.says(airtimeFlight, "on", contract.CategoryInstruction, on)
			o.says(airtimeFlight, "tower", contract.CategoryInstruction, tower)
			o.says(airtimeFlight, "stop", contract.CategorySafetyAlert, c.alert)
			assert.Equal(t, c.said, o.free())
			assert.ElementsMatch(t, c.ended, o.unsaid(airtimeFlight))
		})
	}
}
