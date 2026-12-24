// Package flightplan is the plan a pilot filed, as a fact about the flight.
//
// Nothing files a plan with this console. Delivery's IFR clearance says "as
// filed" because there is no filed route to read out, and three other
// catalogued gaps — a destination named loosely, a route read fix by fix, a
// direct-to clearance enroute — are all waiting on the same missing thing. The
// pilot has already filed one: SimBrief is where flight simulation's plans
// actually live, and the shipped client already sends the pilot's SimBrief
// identity on the hello.
//
// It is a fact about the aircraft rather than a controller's opinion, so it
// belongs where weather and the runway in use belong: fetched once, stored
// canonically, and read through a port by whichever role asks. A controller
// never fetches anything.
package flightplan

import (
	"fmt"
	"strings"
	"time"
)

// Plan is the filed route, reduced to what a controller says out loud.
//
// Deliberately not the whole OFP. Fuel, weights, winds and the dispatcher's
// remarks are a flight-planning document; what ATC reads back is where you are
// going, how high, in what, and by what route.
type Plan struct {
	FlightID string `json:"flight_id"`
	// Callsign is what this flight is called on the radio. It is the single
	// most important field here for a facility with more than one pilot in it:
	// a transmission that names nobody is heard by everybody and answered by
	// whoever guesses it was for them.
	Callsign     string  `json:"callsign,omitempty"`
	Origin       string  `json:"origin,omitempty"`
	Destination  string  `json:"destination,omitempty"`
	DestLatDeg   float64 `json:"dest_lat_deg,omitempty"`
	DestLonDeg   float64 `json:"dest_lon_deg,omitempty"`
	CruiseAltFt  float64 `json:"cruise_alt_ft,omitempty"`
	AircraftICAO string  `json:"aircraft_icao,omitempty"`
	Route        string  `json:"route,omitempty"`
	// Fixes are the real navlog points, with the coordinates the planner used.
	// SimBrief's synthetic top-of-climb and step rows are dropped at parse: they
	// are not places, and a direct clearance to one would send an aircraft to a
	// point that exists only in a fuel calculation.
	Fixes []Fix `json:"fixes,omitempty"`
	// DepartureRunway and ArrivalRunway are the runways the plan was made
	// for, where the planner said: SimBrief's plan_rwy, or the runways a
	// timetable flight was recorded on.
	DepartureRunway string `json:"departure_runway,omitempty"`
	ArrivalRunway   string `json:"arrival_runway,omitempty"`
	// PilotID is the identity this was fetched for, kept so a refresh with no
	// argument knows whose plan to fetch again.
	PilotID string    `json:"pilot_id,omitempty"`
	FiledAt time.Time `json:"filed_at"`
	Source  string    `json:"source,omitempty"`
}

type Fix struct {
	Ident  string  `json:"ident"`
	LatDeg float64 `json:"lat_deg"`
	LonDeg float64 `json:"lon_deg"`
	Kind   string  `json:"kind,omitempty"`
}

func (p *Plan) Validate() error {
	if strings.TrimSpace(p.FlightID) == "" {
		return fmt.Errorf("flightplan: a plan belongs to a flight")
	}
	if strings.TrimSpace(p.Destination) == "" {
		// A plan with no destination is not a plan a clearance limit can be
		// read out of, which is the only reason this console wants one.
		return fmt.Errorf("flightplan: a plan without a destination clears nobody anywhere")
	}
	if p.FiledAt.IsZero() {
		return fmt.Errorf("flightplan: a plan needs the time it was filed")
	}
	return nil
}

// FirstFix is the first enroute point of the filed route: the first token that
// is not DCT, stripped of the speed and level a planner appends to it, so
// "SUNOL/N0120F110" is SUNOL. Empty when nothing was filed.
func (p *Plan) FirstFix() string {
	for token := range strings.FieldsSeq(p.Route) {
		if strings.EqualFold(token, "DCT") {
			continue
		}
		fix, _, _ := strings.Cut(token, "/")
		return strings.ToUpper(fix)
	}
	return ""
}
