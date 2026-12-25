package contract

import (
	"context"
	"strings"
)

// Beacon codes are allocated from shared state rather than by each controller.
//
// A transponder code is how every radar in range tells one aircraft from
// another, and two aircraft on the same discrete code cannot be told apart,
// perhaps by a controller who issued neither. Whether a code is free cannot be
// answered from one flight's private state.
//
// Nor can a code be derived from the flight: the flight ID is the plugin's
// installation ID, which never changes, so a derived code would be the same on
// every flight and two installations could collide permanently.

// ReservedCodes are the transponder codes that mean something on their own. A
// controller assigning one of these is telling every radar in range that an
// ordinary flight is a VFR aircraft, an emergency, or a hijacking.
//
// It is here rather than in a controller package because the allocator must
// skip the same codes a controller may not assign.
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
// Like the runway authority it is not part of any controller's private state:
// private state is per flight, and this answers whether another flight already
// holds the code.
//
// The pool is shared across the whole console rather than per airport. A code
// has to be unique among the aircraft one radar can see, and aircraft at
// adjacent airports appear on the same departure controller's screen. Real
// allocation uses per-facility blocks, but no data available here says which
// block belongs to which facility.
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
