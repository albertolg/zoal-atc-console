package contract

import "context"

// Airspace is who owns the sky at a point.
//
// It answers with the smallest volume containing the position, because airspace
// nests: a terminal area sits inside a centre's, and an aircraft inside both is
// worked by the terminal controller. A controller uses it to know when an
// aircraft has left its airspace for somebody else's.
//
// It decides nothing. Which controller a pilot reaches is routing's explicit
// assignment; this is only the published boundary.
type Airspace interface {
	Controller(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) (StationView, bool, error)
}

// TerminalAreas answers whether a point is inside the terminal airspace an
// airport publishes.
//
// Airspace answers with the smallest owner of a point, which cannot tell a
// terminal controller whether an aircraft is still its own: neighbouring fields
// can file the same terminal volume, and a volume can be filed under another
// airport's name. A position belongs to one airport, and its airspace is the
// airspace that airport publishes.
type TerminalAreas interface {
	InTerminalArea(ctx context.Context, airport string, latitudeDeg, longitudeDeg, altitudeFt float64) (bool, error)
}

// TerminalAreasFunc adapts a function, for tests and small compositions.
type TerminalAreasFunc func(context.Context, string, float64, float64, float64) (bool, error)

func (f TerminalAreasFunc) InTerminalArea(ctx context.Context, airport string, latitudeDeg, longitudeDeg, altitudeFt float64) (bool, error) {
	return f(ctx, airport, latitudeDeg, longitudeDeg, altitudeFt)
}

// AirspaceFunc adapts a function, for tests and small compositions.
type AirspaceFunc func(context.Context, float64, float64, float64) (StationView, bool, error)

func (f AirspaceFunc) Controller(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) (StationView, bool, error) {
	return f(ctx, latitudeDeg, longitudeDeg, altitudeFt)
}

// Jurisdictions is every position whose published airspace contains a point,
// smallest volume first.
//
// Airspace answers with the smallest owner, which says whose sky an aircraft is
// entering but not whether the controller already working it still owns where
// it is. Real airspace is delegated to one controller at a time and an aircraft
// is handed off before it enters the next controller's (FAA JO 7110.65 2-1-14,
// 5-4-5), but the published volumes overlap. In an overlap the smallest owner
// can change back and forth along one track, and handing off on it would bounce
// the aircraft between positions.
//
// Before handing off, a controller therefore asks whether any of the covering
// positions is itself. Only the controller can say which are; this lists them
// and decides nothing.
type Jurisdictions interface {
	Covering(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) ([]StationView, error)
}

// JurisdictionsFunc adapts a function, for tests and small compositions.
type JurisdictionsFunc func(context.Context, float64, float64, float64) ([]StationView, error)

func (f JurisdictionsFunc) Covering(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) ([]StationView, error) {
	return f(ctx, latitudeDeg, longitudeDeg, altitudeFt)
}
