package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Pre-departure clearance (docs/architecture/traffic-flow.md, 1).
//
// Airline departures at Canadian and US airline airports get their IFR
// clearance by datalink (PDC over ACARS), which keeps the voice frequency free
// for general aviation and exceptions. It is offered to a cockpit that takes
// datalink, flies an airline callsign and departs a field working to the FAA's
// or Canada's order. Replies to a datalink turn also go by datalink. The
// clearance and its readback policy are the same as on voice.

// datalinkClearance is whether this flight is offered its clearance by
// datalink here.
func (m *Module) datalinkClearance(ctx context.Context, input contract.Input) bool {
	if !input.Flight.Datalink || !airlineCallsign(input.Flight.Callsign) {
		return false
	}
	switch m.standard(ctx, input) {
	case contract.StandardFAA, contract.StandardCanada:
		return true
	}
	return false
}

// airlineCallsign is a callsign that is an operator designator and a flight
// number, "ACA123": three letters and then digits.
func airlineCallsign(callsign string) bool {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))
	if len(callsign) < 4 {
		return false
	}
	for i, r := range callsign {
		switch {
		case i < 3 && (r < 'A' || r > 'Z'):
			return false
		case i == 3 && (r < '0' || r > '9'):
			return false
		}
	}
	return true
}

// answeredInKind marks a reply to a datalink turn as datalink: what is asked
// in text is answered in text, and is not said on the air.
func answeredInKind(input contract.Input, outcome contract.Outcome) contract.Outcome {
	if input.Transcript == nil || !input.Transcript.Datalink || outcome.Transmission == nil {
		return outcome
	}
	transmission := *outcome.Transmission
	transmission.Datalink = true
	outcome.Transmission = &transmission
	return outcome
}
