package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whether the pilot has the current terminal information.
//
// A console that cannot read an ATIS has not learned that the field has none,
// so the two are separate answers. Only the field's published data allows this
// controller to say there is no ATIS.
//
// A pilot who cannot get the ATIS is given the conditions instead (7110.65
// 2-9-2 c.2). Delivery's part of those is the altimeter setting, which every
// clearance already carries.

// information is what this position knows about the field's broadcast.
type information int

const (
	// informationUnknown: the console could not find out, so nothing is said
	// about the ATIS.
	informationUnknown information = iota
	// informationNone: the field publishes no ATIS frequency. It is the only
	// case in which a controller may say the field has none.
	informationNone
	// informationUnreadable: the field broadcasts one and this console does not
	// know its contents. The pilot's letter cannot be checked.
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
		// A source that cannot be reached says nothing about the field.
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

// advise reports whether the clearance should ask the pilot to get the current
// information, and under which letter. It does so only where a current letter
// is known and the pilot has not reported it.
func (m *Module) advise(ctx context.Context, input contract.Input, stated string) (string, bool) {
	state, broadcast := m.checkInformation(ctx, input, stated)
	switch state {
	case informationStale, informationMissing:
		return broadcast.Letter, true
	default:
		return "", false
	}
}
