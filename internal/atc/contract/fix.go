package contract

import "context"

// Fix is a named point in the sky that a route is flown through.
//
// A controller needs two things about one: what it is called, because the fix
// is named on the radio, and where it is, because a heading toward it has to be
// computed. Everything else the file carries about a waypoint — the region, the
// airway it lies on, whether it is a navaid and on what frequency — is how an
// aeroplane finds it, and that is the crew's job rather than the controller's.
type Fix struct {
	// Ident is the published name, as it is said: "TUKIR".
	Ident        string  `json:"ident"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
}

// Fixes turns a name on a flight plan into a place on the earth.
//
// It exists because a vector SID is an instruction to be turned toward the
// first point on the aircraft's own route, and the route reaches a controller
// as a string. CYOW4 is published with a radar-vectored segment and no
// transitions at all, which is the file saying the aeroplane flies the initial
// climb and then waits: without this the only heading Departure could compute
// was one toward the destination airport, hundreds of miles away and in roughly
// the right direction by luck.
//
// The reference position is not optional and not a convenience. Identifiers are
// not unique — five-letter waypoints very nearly are, but the two- and
// three-letter navaid idents in the same files repeat all over the world — so
// the question "where is TUKIR" has no answer on its own. The one a controller
// means is the nearest one to the aircraft, and asking for it that way is the
// difference between a heading onto the route and a heading at another
// continent.
type Fixes interface {
	Fix(ctx context.Context, ident string, nearLatitudeDeg, nearLongitudeDeg float64) (Fix, bool, error)
}

// FixesFunc adapts a function to the port, for tests and small compositions.
type FixesFunc func(ctx context.Context, ident string, nearLatitudeDeg, nearLongitudeDeg float64) (Fix, bool, error)

func (f FixesFunc) Fix(ctx context.Context, ident string, nearLatitudeDeg, nearLongitudeDeg float64) (Fix, bool, error) {
	return f(ctx, ident, nearLatitudeDeg, nearLongitudeDeg)
}
