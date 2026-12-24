package contract

import "context"

// Airspace is who owns the sky at a point.
//
// It answers with the smallest volume containing the position, because airspace
// nests: a terminal area sits inside a centre's, and an aircraft inside both is
// worked by the terminal controller. That makes one question answerable that a
// controller cannot answer any other way — whether an aircraft is still in its
// own airspace, or has climbed out of it into somebody else's.
//
// Like the other read-only ports it decides nothing. Which controller a pilot
// reaches is routing's explicit assignment; this is the published boundary, and
// a controller uses it to know when to let an aircraft go.
type Airspace interface {
	Controller(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) (StationView, bool, error)
}

// TerminalAreas answers whether a point is inside the terminal airspace an
// airport publishes.
//
// Airspace answers who owns a point, and that is the wrong question for a
// terminal controller asking whether an aircraft is still its own. Over
// Pearson at 6,000 feet the smallest owner is Billy Bishop's, because both
// fields file Toronto's Class C; over Haneda it is the volume X-Plane files
// under Narita. A position belongs to one airport, and its airspace is that
// airport's: another airport's approach is another controller, however alike
// the two are.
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
// Airspace answers with one owner, the smallest, and that is the right answer
// for whose sky an aircraft is entering. It is the wrong one for whether the
// controller already working it still owns where it is. Real airspace is
// delegated to one controller at a time and an aircraft is handed off before it
// enters the next controller's (FAA JO 7110.65 2-1-14, 5-4-5); the published
// files overlap instead. Out of Incheon at 9,650 feet AC21 was inside Seoul
// Departure's own volume and inside Osan Approach's at once. The smallest of
// them flipped twice in a minute, and the aircraft was handed to Osan and then
// back to Seoul.
//
// So the question a controller asks before handing off is "is any of this my
// own airspace?", and only the controller can say which positions are itself.
// This lists them and decides nothing.
type Jurisdictions interface {
	Covering(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) ([]StationView, error)
}

// JurisdictionsFunc adapts a function, for tests and small compositions.
type JurisdictionsFunc func(context.Context, float64, float64, float64) ([]StationView, error)

func (f JurisdictionsFunc) Covering(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) ([]StationView, error) {
	return f(ctx, latitudeDeg, longitudeDeg, altitudeFt)
}
