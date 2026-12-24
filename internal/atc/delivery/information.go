package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whether the pilot has the current terminal information.
//
// Four answers and they are all different, which is the whole of this file.
// v1 had a currency flag and a prompt and no way to tell them apart, and the
// one that matters is the one it is easiest to get wrong: a console that cannot
// see an ATIS has not learned that the field has none. "Ottawa has no ATIS" is
// a statement about a facility and this controller may only make it when the
// field's own published data says so.
//
// 2-9-2 c.2 is the sentence for the case underneath: a pilot who cannot get the
// service is given the conditions instead. Delivery's share of 3-9-1 is the
// altimeter and it already says that on every clearance, so a pilot who reports
// no ATIS is not left with nothing.

// information is what this position knows about the field's broadcast.
type information int

const (
	// informationUnknown: the console could not find out. Say nothing about the
	// ATIS at all — not that it exists, not that it does not.
	informationUnknown information = iota
	// informationNone: the field publishes no ATIS frequency. The only case in
	// which a controller may say the field has none.
	informationNone
	// informationUnreadable: the field broadcasts one and this console cannot
	// say what is on it. A pilot may be asked to have it; their letter cannot
	// be checked.
	informationUnreadable
	// informationCurrent: the pilot reported the letter being broadcast.
	informationCurrent
	// informationStale: the pilot reported a letter, and it is not this one.
	informationStale
	// informationMissing: the field is broadcasting a letter and the pilot has
	// not said they have it.
	informationMissing
)

// checkInformation compares what the pilot said against what the field is
// broadcasting.
func (m *Module) checkInformation(ctx context.Context, input contract.Input, stated string) (information, contract.Broadcast) {
	if m.information == nil {
		return informationUnknown, contract.Broadcast{}
	}
	broadcast, published, err := m.information.Current(ctx, input.Station.Facility)
	if err != nil {
		// The source being unavailable is this console's problem and never a
		// statement about the field.
		return informationUnknown, contract.Broadcast{}
	}
	if !published {
		return informationNone, contract.Broadcast{}
	}
	if !broadcast.Current() {
		return informationUnreadable, broadcast
	}
	switch {
	case broadcast.Has(stated):
		return informationCurrent, broadcast
	case strings.TrimSpace(stated) != "":
		return informationStale, broadcast
	default:
		return informationMissing, broadcast
	}
}

// advise reports whether the clearance should ask the pilot to have the current
// information, and under which letter.
//
// Only where there is a letter to have and the pilot has not got it. A pilot
// who reported the current one is not asked again, a field with no ATIS has
// nothing to advise, and a console that cannot see one says nothing rather than
// asking a pilot to go and listen to a broadcast it cannot confirm exists.
func (m *Module) advise(ctx context.Context, input contract.Input, stated string) (string, bool) {
	state, broadcast := m.checkInformation(ctx, input, stated)
	switch state {
	case informationStale, informationMissing:
		return broadcast.Letter, true
	default:
		return "", false
	}
}
