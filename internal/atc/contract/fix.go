package contract

import "context"

// Fix is a named point in the sky that a route is flown through.
//
// A controller needs what it is called, to name it on the radio, and where it
// is, to compute a heading toward it. The rest of what the file carries about a
// waypoint is left out.
type Fix struct {
	// Ident is the published name, as it is said: "TUKIR".
	Ident        string  `json:"ident"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
}

// Fixes turns a name on a flight plan into a place on the earth.
//
// A vector SID turns the aircraft toward the first point on its own route, and
// the route reaches a controller as a string. Without the fix's position the
// only heading Departure could compute is one toward the destination.
//
// The reference position is required because identifiers are not unique: navaid
// idents of two and three letters repeat all over the world. The one a
// controller means is the nearest to the aircraft.
type Fixes interface {
	Fix(ctx context.Context, ident string, nearLatitudeDeg, nearLongitudeDeg float64) (Fix, bool, error)
}

// FixesFunc adapts a function to the port, for tests and small compositions.
type FixesFunc func(ctx context.Context, ident string, nearLatitudeDeg, nearLongitudeDeg float64) (Fix, bool, error)

func (f FixesFunc) Fix(ctx context.Context, ident string, nearLatitudeDeg, nearLongitudeDeg float64) (Fix, bool, error) {
	return f(ctx, ident, nearLatitudeDeg, nearLongitudeDeg)
}
