package approach

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller handing an aircraft over.
//
// It is recorded and nothing else. A handoff does carry a runway, and this
// controller deliberately does not read it: the runway in one of these messages
// is whatever the sending controller was talking about, and for an aircraft
// coming from Departure that is the one it took off from. The runway an arrival
// is landing on comes from the pilot, who is the only one here who knows it.
//
// The one exception is the tower giving an arrival back. Tower hands nothing
// to Approach but an aircraft that did not land, so a handoff from it is a
// missed approach: the approach is over, and the pilot's next call here is to
// be sequenced again (A28).
func (*Module) handleCoordination(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: input.Coordination.Kind})
	var handed struct {
		Emergency string `json:"emergency"`
		Problem   string `json:"problem"`
		Arrival   string `json:"arrival"`
		// SameChannel is the centre this seat is worked from handing it over:
		// one controller, who has the aircraft identified already.
		SameChannel bool `json:"sameChannel"`
	}
	if json.Unmarshal(input.Coordination.Payload, &handed) == nil && handed.Emergency != "" && state.Emergency == nil {
		// An aircraft in an emergency handed here to be landed. It is worked
		// with priority from its first call, not asked again what is wrong.
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{
			Distress: handed.Emergency == "distress", Problem: handed.Problem,
		}})
	}
	if handed.SameChannel && !state.Identified {
		rec.Add(eventRadarContact, radarContact{AltitudeFt: int(input.World.Ownship.AltitudeFtMSL)})
	}
	if arrival := strings.ToUpper(strings.TrimSpace(handed.Arrival)); arrival != "" &&
		input.Coordination.From == contract.RoleCenter && input.Station.Facility != "" {
		// The arrival the centre cleared it for, which may not be the one it
		// filed (C61).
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

// handleDelivery is Approach learning what became of something it said.
//
// An approach clearance the aircraft never received was never issued: they are
// not cleared to fly it, and this controller must believe the same thing they
// do.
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

// playedAwaitingReadback restarts the readback window where what has just
// played is still waiting to be read back: the window opens when the pilot has
// heard the words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	return readbacks.Played(result, at, state.Approach.awaited(), state.Assigned.awaited())
}
