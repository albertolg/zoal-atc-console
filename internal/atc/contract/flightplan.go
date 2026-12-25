package contract

import "context"

// FlightPlan is the route a pilot filed, as a controller reads it off a strip.
//
// It is a fact about the flight, resolved elsewhere, published, and read
// through a port. A controller never fetches one.
//
// It supplies the clearance limit: an IFR clearance begins "cleared to" a
// place, which comes from the plan rather than from asking the pilot.
type FlightPlan struct {
	// Callsign is what the strip says this flight is called. It outranks
	// whatever the simulator reports, because it is the one the plan was filed
	// under.
	Callsign string `json:"callsign,omitempty"`
	// Destination is the clearance limit, as an ICAO identifier.
	Destination string `json:"destination,omitempty"`
	// Origin is where it was filed from, so a plan filed for a different flight
	// can be recognised rather than used.
	Origin string `json:"origin,omitempty"`
	// CruiseAltitudeFt is the level the pilot filed for.
	CruiseAltitudeFt float64 `json:"cruise_altitude_ft,omitempty"`
	// AircraftICAO is the type filed, which is what a controller reads back in
	// a full-route clearance and what wake turbulence categories come from.
	AircraftICAO string `json:"aircraft_icao,omitempty"`
	// Route is the filed route string. It is not read out: "cleared as filed"
	// exists so that nobody has to say a route both sides already have.
	Route string `json:"route,omitempty"`
	// Fixes are the points the route string passes through, in order, as the
	// planner expanded it: every fix along each airway, not only the ones the
	// string names. They let a controller ending a vector send the aircraft to
	// the next point on its own route rather than back to one it has passed,
	// and are never used to build a different route. Empty where the plan
	// carries none.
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

// FlightPlans answers what one flight filed. A flight that filed nothing is
// reported as not found, which is an ordinary case and never an error.
type FlightPlans interface {
	FlightPlan(ctx context.Context, flightID string) (FlightPlan, bool, error)
}

// FlightPlansFunc adapts a function to the port.
type FlightPlansFunc func(ctx context.Context, flightID string) (FlightPlan, bool, error)

func (f FlightPlansFunc) FlightPlan(ctx context.Context, flightID string) (FlightPlan, bool, error) {
	return f(ctx, flightID)
}
