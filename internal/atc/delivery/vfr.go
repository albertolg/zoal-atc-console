package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What a VFR pilot asked for.
//
// A local flight and a departing one matter to every later position, and only
// the pilot can say which it is, so it is recorded. Here it changes only the
// departure frequency, which an aircraft staying in the circuit does not need.

// VFRKind is what kind of VFR flight this is, as the pilot described it. Empty
// means the pilot did not say, which is ordinary for "request VFR squawk".
type VFRKind string

const (
	// VFRLocal is circuits or work in the vicinity, with no departure
	// controller.
	VFRLocal VFRKind = "local"
	// VFRDeparting is leaving the area, with a departure frequency.
	VFRDeparting VFRKind = "departing"
	// VFRSpecial is special VFR: authority to operate in a control zone in less
	// than visual conditions. Tower owns the control zone, so Delivery always
	// refuses it.
	VFRSpecial VFRKind = "special"
)

// vfrKind is what the pilot said their VFR flight was. Any value other than the
// three known ones counts as not having said.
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

// leavingTheArea reports whether a departure controller would work this VFR
// flight. A pilot who did not say counts as leaving, because an unneeded
// frequency does less harm than a missing one.
func (k VFRKind) leavingTheArea() bool { return k != VFRLocal }

// specialVFR refuses special VFR and names Tower, which owns the control zone.
// Answering with a squawk code would look to the pilot like approval.
func (m *Module) specialVFR(ctx context.Context, rec *recorder, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	channel, published := m.positionsFor(ctx, input, contract.RoleTower)
	rec.Add(eventRedirected, redirected{To: string(contract.RoleTower), Published: published})
	rec.Add(eventRefused, refused{Element: "special_vfr", Held: false})
	return rec.speak(input, contract.CategoryAdvisory, specialVFRWords(callsign, channel, m.standard(ctx, input)))
}
