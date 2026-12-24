package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Pre-departure clearance (docs/architecture/traffic-flow.md, 1).
//
// Airline departures at Canadian and US airline airports get their IFR
// clearance by datalink (PDC over ACARS) and call Ground with it; Delivery's
// voice frequency is general aviation and exceptions. Forty departures on one
// clearance frequency is twenty-three minutes of airtime, which no real field
// puts on the air. So a cockpit that takes datalink, flying an airline
// callsign, at a field working to the FAA's or Canada's order, is offered the
// clearance by datalink, and this position answers whatever it is asked by
// datalink the same way: the clearance, and the "readback correct, contact
// Ground" that answers its WILCO. The clearance and its readback policy are
// unchanged; only the channel is.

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
