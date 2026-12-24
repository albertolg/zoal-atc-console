package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What a VFR pilot actually asked for.
//
// Every VFR request produced the same thing: a code, a departure frequency and
// an altimeter, with nothing written down about what the flight was. And
// `repeats` returned true for every later one, so a pilot who had been doing
// circuits and now wanted to leave to the north was told they already had what
// they were asking for.
//
// The Canadian AIM has pilots with no filed plan tell Clearance Delivery which
// of the two it is, which is the point: a local flight and a departing one are
// different flights to everybody downstream, and they are the same three
// sentences from here. Recording it is most of the value; the one place it
// changes what is said is the departure frequency, because an aircraft staying
// in the circuit is not going to Departure.

// VFRKind is what kind of VFR flight this is, as the pilot described it.
//
// Empty is a pilot who did not say, which is neither of the others and is not a
// reason to guess. It is the ordinary case for "request VFR squawk" and it gets
// the ordinary answer.
type VFRKind string

const (
	// VFRLocal is circuits or work in the vicinity. The aircraft is not leaving,
	// so there is no departure controller to name.
	VFRLocal VFRKind = "local"
	// VFRDeparting is leaving the area, which is what the departure frequency is
	// for.
	VFRDeparting VFRKind = "departing"
	// VFRSpecial is special VFR: authority to operate in a control zone in less
	// than visual conditions. It is not Delivery's to give under any profile —
	// the control zone belongs to Tower — and it is the one VFR request that
	// must never quietly become a squawk code.
	VFRSpecial VFRKind = "special"
)

// vfrKind is what the pilot said their VFR flight was.
//
// Only the three words are accepted. Anything else is a pilot who did not say
// which, because a model returning something this controller does not recognise
// is not evidence of a fourth kind of flight.
func vfrKind(judged judgement) VFRKind {
	switch VFRKind(strings.ToLower(strings.TrimSpace(judged.Slot("vfr")))) {
	case VFRLocal:
		return VFRLocal
	case VFRDeparting:
		return VFRDeparting
	case VFRSpecial:
		return VFRSpecial
	default:
		return ""
	}
}

// leavingTheArea reports whether this VFR flight is going somewhere a departure
// controller would work it.
//
// A pilot who did not say counts as leaving. It is the ordinary request, the
// frequency is useful to them and useless to nobody, and the alternative is
// withholding it from every pilot who did not answer a question this controller
// never asked.
func (k VFRKind) leavingTheArea() bool { return k != VFRLocal }

// specialVFR refuses the one VFR request this position cannot answer, and names
// the one that can.
//
// Special VFR is authority to operate in a control zone in weather below the
// visual minima, and the control zone belongs to Tower. Delivery has no view of
// the zone, no view of what else is in it, and nothing to weigh the request
// against; what it does have is a squawk code, and answering with one would
// look to the pilot exactly like being given what they asked for.
func (m *Module) specialVFR(ctx context.Context, rec *recorder, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	channel, published := m.positionsFor(ctx, input, contract.RoleTower)
	rec.Add(eventRedirected, redirected{To: string(contract.RoleTower), Published: published})
	rec.Add(eventRefused, refused{Element: "special_vfr", Held: false})
	return rec.speak(input, contract.CategoryAdvisory, specialVFRWords(callsign, channel, m.standard(ctx, input)))
}
