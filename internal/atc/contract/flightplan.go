package contract

import "context"

// FlightPlan is the route a pilot filed, as a controller reads it off a strip.
//
// It is a fact about the flight rather than anything this console decided, and
// it arrives the way weather and the airport diagram arrive: resolved
// elsewhere, published, and read through a port. A controller never fetches
// one.
//
// The whole point of it is the clearance limit. An IFR clearance begins
// "cleared to" a place, and in real ATC that place comes from the strip rather
// than from asking the pilot where they are going — they already wrote it down.
// Until something filed a plan with this console there was nothing to read, so
// Delivery had to ask.
type FlightPlan struct {
	// Callsign is what the strip says this flight is called. It outranks
	// whatever the simulator reports the aircraft as, because the callsign is
	// the one a controller and a pilot agreed on when the plan was filed.
	Callsign string `json:"callsign,omitempty"`
	// Destination is the clearance limit, as an ICAO identifier.
	Destination string `json:"destination,omitempty"`
	// Origin is where it was filed from, which is worth having so a plan filed
	// for a different flight can be recognised rather than used.
	Origin string `json:"origin,omitempty"`
	// CruiseAltitudeFt is the level the pilot filed for. It is their own
	// request, made in advance and in writing.
	CruiseAltitudeFt float64 `json:"cruise_altitude_ft,omitempty"`
	// AircraftICAO is the type filed, which is what a controller reads back in
	// a full-route clearance and what wake turbulence categories come from.
	AircraftICAO string `json:"aircraft_icao,omitempty"`
	// Route is the filed route string. It is carried whole and deliberately not
	// read out: "cleared as filed" is the phraseology precisely so that neither
	// controller nor pilot has to say a route both of them already have.
	Route string `json:"route,omitempty"`
	// Fixes are the points the route string passes through, in order, as the
	// planner expanded it: every fix along each airway, not only the ones the
	// string names. "BEKLA Y18 PIGAP" names two and flies over OLBER between
	// them. They are here so a controller ending a vector can send the aircraft
	// to the next point on its own route rather than back to one it has passed,
	// never to build a route of its own. Empty where the plan carries none.
	Fixes []Fix `json:"fixes,omitempty"`
	// DepartureRunway and ArrivalRunway are the runways the plan was made
	// for, where the planner said: a pilot's SimBrief plan names them, and
	// a timetable flight files the ones it was recorded on. A plan is not a
	// clearance, so they are a preference the field takes when it is using
	// that runway (RunwayQuery.Runway) and nothing more.
	DepartureRunway string `json:"departure_runway,omitempty"`
	ArrivalRunway   string `json:"arrival_runway,omitempty"`
}

// IsZero reports a plan that says nothing at all.
func (p *FlightPlan) IsZero() bool {
	return p.Callsign == "" && p.Destination == "" && p.Origin == "" && p.CruiseAltitudeFt == 0 &&
		p.AircraftICAO == "" && p.Route == "" && len(p.Fixes) == 0 &&
		p.DepartureRunway == "" && p.ArrivalRunway == ""
}

// FlightPlans answers what one flight filed. Absent for a flight that filed
// nothing, which is the ordinary case and never an error: most pilots in a
// simulator have not filed anything, and a controller has to work them anyway.
type FlightPlans interface {
	FlightPlan(ctx context.Context, flightID string) (FlightPlan, bool, error)
}

// FlightPlansFunc adapts a function to the port.
type FlightPlansFunc func(ctx context.Context, flightID string) (FlightPlan, bool, error)

func (f FlightPlansFunc) FlightPlan(ctx context.Context, flightID string) (FlightPlan, bool, error) {
	return f(ctx, flightID)
}
