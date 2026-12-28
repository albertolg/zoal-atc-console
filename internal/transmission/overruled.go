package transmission

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// A safety alert skips the line. What the same aircraft was told before it, and has
// not heard, would be said after it, and the pilot flies what was said last: "climb
// and maintain one zero thousand immediately", and 24 seconds later "descend and
// maintain niner thousand". So an alert that tells the aircraft where to fly ends
// every older call in line that does.

// flownElements are the instructions that say where an aircraft in the air goes.
var flownElements = []contract.ElementKind{
	contract.ElementClimb, contract.ElementDescend, contract.ElementMaintain,
	contract.ElementFlyHeading, contract.ElementThreeSixty, contract.ElementDirectTo, contract.ElementResumeNavigation,
	contract.ElementClearedArrival, contract.ElementDescendVia, contract.ElementHold,
	contract.ElementClearedApproach, contract.ElementClearedVisual, contract.ElementClearedLand, contract.ElementGoAround,
}

// stopElements keep an aircraft on the ground off a runway, or send it off one, and
// runwayElements are the clearances onto one that they end. "Hold position" also ends
// taxiElements, which would move the aircraft again: a pilot who hears an older taxi
// after it goes on towards the runway.
var (
	stopElements   = []contract.ElementKind{contract.ElementHoldPosition, contract.ElementVacate}
	runwayElements = []contract.ElementKind{contract.ElementClearedTakeoff, contract.ElementLineUpAndWait, contract.ElementCrossRunway}
	taxiElements   = []contract.ElementKind{contract.ElementTaxi, contract.ElementContinueTaxi}
)

// overruledBy is the instructions a safety alert ends where they are still in line. An
// alert with no instruction ends none.
func overruledBy(alert *contract.Transmission) (kinds []contract.ElementKind) {
	if says(alert, flownElements) {
		kinds = append(kinds, flownElements...)
	}
	if says(alert, stopElements) {
		kinds = append(kinds, runwayElements...)
	}
	if says(alert, []contract.ElementKind{contract.ElementHoldPosition}) {
		kinds = append(kinds, taxiElements...)
	}
	return kinds
}

func says(said *contract.Transmission, kinds []contract.ElementKind) bool {
	return slices.ContainsFunc(said.Elements, func(element contract.Element) bool {
		return slices.Contains(kinds, element.Kind)
	})
}

// dropOverruled sends back to its role every call in line that a safety alert about
// to be said overrules: one the same position decided for the same aircraft before
// the alert, that says where to fly. "Hold position" and "exit the runway" overrule a
// clearance onto a runway the same way, and "hold position" a taxi. It goes before the alert does, so a console
// that stops between the two leaves the alert in line and never the older call after it.
//
// The whole call goes back, with anything else in it. The role is told it was never
// said, as for one out of date, and decides again. An alert that only calls the
// traffic overrules nothing: an older turn may be the way out of it.
func (w *Worker) dropOverruled(ctx context.Context, station string, alert Waiting, saying atcruntime.OutcomeEvent) error {
	said := saying.Outcome.Transmission
	if said.Category != contract.CategorySafetyAlert {
		return nil
	}
	ended := overruledBy(said)
	if len(ended) == 0 {
		return nil
	}
	inLine, err := w.airtime.InLineFor(ctx, station, w.config.Consumer, saying.FlightID)
	if err != nil {
		return err
	}
	for _, waiting := range inLine {
		var outcome atcruntime.OutcomeEvent
		if waiting.ID == alert.ID || waiting.Duty == DutyImmediate ||
			json.Unmarshal(waiting.Decided.Payload, &outcome) != nil || outcome.Outcome.Transmission == nil {
			continue
		}
		if !says(outcome.Outcome.Transmission, ended) || outcome.Role != saying.Role || outcome.StateVersion >= saying.StateVersion {
			continue
		}
		if settled, err := w.unsaid(ctx, waiting, outcome, "transmission not said, a safety alert to the aircraft overrules it"); err != nil {
			return err
		} else if !settled {
			continue // said already, or no longer this console's: Next knows
		}
		if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
			return err
		}
	}
	return nil
}
