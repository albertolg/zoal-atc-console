package motion

// Where an aircraft is and where it stops are two places. Its position is the
// one a simulator reports and a cockpit draws a model at: its centre of
// gravity, just ahead of the main gear. That point moves the way the aircraft
// points and the nose swings round it, which is how Step turns it. But a
// stand's point is where the nose wheel stands, and a hold line is one the nose
// stops at. An aircraft whose position was brought to either stood a wheelbase
// too far forward: through the terminal's wall at a gate, and over the line at
// a runway.
//
// So what is measured against a place to stop at is the nose gear,
// Size.NoseGearAheadM ahead of the position (contract.AircraftSize). A type
// with no published wheelbase has 0 there and stops as it did.

// NoseGear is where the nose gear of an aircraft of this performance is: the
// place to measure against a stand's point.
func NoseGear(s State, perf Performance) Point { return noseGear(s, perf.Size.NoseGearAheadM) }

// noseGear is where an aircraft's nose gear is.
func noseGear(s State, aheadM float64) Point {
	if aheadM <= 0 {
		return s.Position
	}
	return Destination(s.Position, s.HeadingDeg, aheadM/MetresPerNM)
}

// behindNoseGear is where an aircraft is whose nose gear stands on a point,
// facing headingDeg.
func behindNoseGear(nose Point, headingDeg, aheadM float64) Point {
	if aheadM <= 0 {
		return nose
	}
	return Destination(nose, Wrap360(headingDeg+180), aheadM/MetresPerNM)
}

// pushFrom is a push's route from where the aircraft is, not from its stand's
// point, which is where its nose gear stands: the aircraft is already back
// from there along the lead-in, and a point of the lead-in that is not behind
// its tail is not one to be pushed to.
func pushFrom(s State, route []Point) []Point {
	if len(route) < 2 || DistanceNM(s.Position, route[0])*MetresPerNM < 0.01 {
		return route
	}
	behind := Destination(s.Position, Wrap360(s.HeadingDeg+180), 1)
	rest := route[1:]
	for len(rest) > 1 && AlongTrackNM(s.Position, behind, rest[0]) <= 0 {
		rest = rest[1:]
	}
	return append([]Point{s.Position}, rest...)
}
