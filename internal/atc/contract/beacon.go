package contract

import (
	"context"
	"strings"
)

// Beacon codes, and why holding one is a shared decision rather than a private
// one.
//
// A transponder code is how every radar in range tells one aircraft from
// another. Two aircraft squawking the same discrete code are one target as far
// as a data block is concerned, and the controller who has to tell them apart
// is not the controller who issued either code. So the question "is this code
// free?" cannot be answered from one flight's private state, which is all a
// controller has: it is the same shape of question as whether a runway has
// already been given away, and it gets the same shape of answer.
//
// Deriving the code from the flight was the previous answer and it was honest
// about its price — every console agrees without coordinating, a restart gives
// the same aircraft the same code, and two aircraft can collide. In practice it
// was worse than that. The flight ID is the plugin's installation ID, which
// names a configuration file and never changes, so one pilot was assigned one
// code for ever and any two installations either always collided or never did.

// ReservedCodes are the transponder codes that mean something on their own. A
// controller assigning one of these is telling every radar in range that an
// ordinary flight is a VFR aircraft, an emergency, or a hijacking.
//
// It is here rather than in a controller package because the allocator has to
// step over them too: a code nobody may be assigned is not a code the pool may
// hand out, and two lists that agree today are two lists that disagree later.
var ReservedCodes = map[string]bool{
	"0000": true, // no code set
	"1200": true, // VFR conspicuity, North America
	"2000": true, // entering from a non-radar or oceanic environment
	"7000": true, // VFR conspicuity, Europe
	"7500": true, // unlawful interference
	"7600": true, // radio failure
	"7700": true, // emergency
	"7777": true, // military interceptor operations
}

// DiscreteCode reports whether a code may be issued to an ordinary flight: four
// octal digits, and not one of the codes that means something by itself.
func DiscreteCode(code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 4 {
		return false
	}
	for _, char := range code {
		if char < '0' || char > '7' {
			return false
		}
	}
	return !ReservedCodes[code]
}

// BeaconCodes is the transponder-code allocator.
//
// Like the runway authority it is deliberately not part of any controller's
// private state: private state is per flight, and the question this answers is
// whether somebody else already holds the code.
//
// The pool is shared across the whole console rather than per airport. A code
// has to be unique among the aircraft one radar can see, and that is a wider
// picture than one field — two aircraft on adjacent airports appear on the same
// departure controller's screen. Per-facility blocks are how the real
// allocation works, and nothing published here says which block belongs to
// which facility, so the wider guarantee is the one that can actually be kept.
type BeaconCodes interface {
	// Assign gives this flight a discrete code nobody else holds, and keeps
	// giving it the same one for as long as it holds it: a reissued clearance,
	// a corrected readback and a recovered turn all ask again, and all three
	// must get the code the pilot already wrote down.
	//
	// preferred is where to start looking. It is honoured when it is free,
	// which keeps a flight on a stable code across a console restart; when it
	// is not, any other free code will do.
	//
	// The second return is false when every code is taken. That is a facility
	// with nothing left to assign rather than an error, and the caller has to
	// say so rather than invent one.
	Assign(ctx context.Context, flightID, preferred string) (string, bool, error)
	// Release gives the code back. Only the flight holding it may, so a late
	// release from a withdrawn clearance cannot free a code that has since been
	// assigned to somebody else.
	Release(ctx context.Context, flightID, code string) error
}
