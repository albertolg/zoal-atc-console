package approach

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination records another controller handing an aircraft over.
//
// A runway in the handoff is deliberately not read. It is whatever the sending
// controller was talking about, which for an aircraft from Departure is the one
// it took off from. The runway an arrival is landing on comes from the pilot.
//
// Tower hands Approach nothing but an aircraft that did not land, so a handoff
// from it is a missed approach: the approach is over, and the pilot's next call
// here is to be sequenced again.
func (*Module) handleCoordination(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: input.Coordination.Kind})
	var handed struct {
		Emergency string `json:"emergency"`
		Problem   string `json:"problem"`
		Arrival   string `json:"arrival"`
		// SameChannel is set when one controller works both this seat and the
		// centre handing the aircraft over, so it is identified already.
		SameChannel bool `json:"sameChannel"`
	}
	if json.Unmarshal(input.Coordination.Payload, &handed) == nil && handed.Emergency != "" && state.Emergency == nil {
		// It is worked with priority from its first call, and not asked again
		// what is wrong.
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{
			Distress: handed.Emergency == "distress", Problem: handed.Problem,
		}})
	}
	if from := input.Coordination.From; radarPosition(from) && input.Coordination.Kind == string(from)+".handoff" && input.Station.Facility != "" {
		rec.Add(eventRadarHandoff, radarHandoff{Facility: input.Station.Facility})
	}
	if handed.SameChannel && !state.Identified {
		rec.Add(eventRadarContact, radarContact{AltitudeFt: int(input.World.Ownship.AltitudeFtMSL)})
	}
	if arrival := strings.ToUpper(strings.TrimSpace(handed.Arrival)); arrival != "" &&
		input.Coordination.From == contract.RoleCenter && input.Station.Facility != "" {
		// The arrival the centre cleared it for, which may not be the one it
		// filed.
		rec.Add(eventArrivalHanded, arrivalHanded{Facility: input.Station.Facility, Arrival: arrival})
	}
	if input.Coordination.From == contract.RoleDeparture && input.Coordination.Kind == departureHandoff &&
		input.Station.Facility != "" {
		// A departure position hands on nothing but departures.
		rec.Add(eventPassingThrough, passingThrough{
			Facility: input.Station.Facility, Reason: "handed_by_departure",
		})
		return rec.Silent("approach_departure_expected")
	}
	if input.Coordination.From == contract.RoleTower && input.Coordination.Kind == towerHandoff {
		rec.Add(eventMissedApproach, missedApproach{FromTower: true, Runway: state.Runway})
		return rec.Silent("approach_missed_approach_expected", cancelOutstanding(state)...)
	}
	return rec.Silent("approach_coordination_recorded")
}

// towerHandoff is the kind Tower hands an aircraft on with.
const towerHandoff = "tower.handoff"

// handleDelivery records what became of a transmission. An approach clearance
// the aircraft never received was never issued, so it is withdrawn.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := *input.Delivery
	rec.Add(eventDeliveryRecorded, deliveryRecorded{
		TransmissionID: result.TransmissionID, Delivered: result.Delivered, Reason: result.Reason, At: input.Since(),
	})
	if alert := state.TerrainAlert; alert != nil && alert.ID == result.TransmissionID && !result.Delivered {
		rec.Add(eventTerrainUnheard, struct{}{})
	}
	if decision, found := state.settle(result.TransmissionID); found && !result.Delivered && goneBackOn(decision, result.Reason) {
		// Never heard: back to what the aircraft has, for the next report to
		// decide from.
		gone := unsaid{ID: result.TransmissionID, Unplayed: result.Reason != contract.DeliveryStale}
		if before := decision.Before.Assigned; before != nil && assignmentID(state.Assigned) == result.TransmissionID {
			gone.AltitudeFt = before.AltitudeFt
		}
		rec.Add(eventUnsaid, gone)
		return rec.Silent("approach_decision_nobody_heard_unsaid", readbacks.Cancel(result.TransmissionID))
	}
	if outcome, settled, err := reminderResult(rec, state, input); settled || err != nil {
		return outcome, err
	}
	if heardAfterAll(state, result) {
		rec.Add(eventApproachCleared, approachCleared{Clearance: *state.GivenUp})
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("approach_clearance_heard_after_all", readbacks.Arm(result.TransmissionID, input.Since()))
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	if state.Approach == nil || state.Approach.ID != result.TransmissionID {
		return rec.Silent("approach_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("approach_clearance_delivered", restart...)
	}
	rec.Add(eventApproachWithdrawn, approachWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
	return rec.Silent("approach_clearance_not_delivered", readbacks.Cancel(result.TransmissionID))
}

// heardAfterAll is a clearance taken back as never heard that has now been said: it
// had only waited for the channel. The pilot is flying it, so it stands, unless this
// position has cleared the aircraft again or put it on vectors since. Those are said
// after it.
func heardAfterAll(state State, result contract.DeliveryResult) bool {
	return result.Delivered && state.Approach == nil && state.HandedTo == "" &&
		state.GivenUp != nil && state.GivenUp.ID == result.TransmissionID
}

// playedAwaitingReadback restarts the readback window where what has just
// played is still waiting to be read back: the window opens when the pilot has
// heard the words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	return readbacks.Played(result, at, state.Approach.awaited(), state.Assigned.awaited())
}
