package dashboard

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// The route view: for one flight, what it filed, where it has actually been,
// what it was last told to fly on the way out and on the way in, and where on
// its track each instruction was given. It is there to put the console's
// vectors and descents beside the aircraft that flew them, which is how a bad
// heading or a late descent is seen rather than inferred from a transcript.

// Trails is where each flight has been.
type Trails interface {
	Trail(ctx context.Context, flightID string) ([]flight.TrailPoint, error)
}

// RouteView is everything the map draws for one flight.
type RouteView struct {
	FlightID string `json:"flight_id"`
	Callsign string `json:"callsign,omitempty"`
	// Telephony is the callsign as it is said on the radio: DAL141 is "Delta
	// one forty-one".
	Telephony   string `json:"telephony,omitempty"`
	Origin      string `json:"origin,omitempty"`
	Destination string `json:"destination,omitempty"`
	// Filed is the route the pilot filed, point by point as the planner
	// expanded it.
	Filed *FiledRouteView `json:"filed,omitempty"`
	// Flown is where the aircraft has been, oldest first.
	Flown []flight.TrailPoint `json:"flown,omitempty"`
	// Departure is the procedure on the strip, drawn off the runway the
	// aircraft was cleared to take off from where Tower said.
	Departure *ProcedureView `json:"departure,omitempty"`
	// Vector is the heading the aircraft was last given and still has, or the
	// fix it was last sent direct to.
	Vector *VectorView `json:"vector,omitempty"`
	// Arrival is the arrival procedure the aircraft was cleared on, or the one
	// it filed; Approach the approach it is being vectored for or was cleared.
	Arrival  *ProcedureView `json:"arrival,omitempty"`
	Approach *ProcedureView `json:"approach,omitempty"`
	// Instructions are what the console said to this flight, each placed at
	// where the aircraft was when it was said.
	Instructions []InstructionView `json:"instructions,omitempty"`
	// Plans are what each position working the flight intends next — a top
	// of descent, the downwind it will turn base from, where a vector ends —
	// in that position's own geometry.
	Plans []PlanView `json:"plans,omitempty"`
	// Conversation is everything said to and by this flight on every
	// position it has talked to, oldest first, with what other aircraft said
	// on its frequency marked overheard.
	Conversation []FlightLineView `json:"conversation,omitempty"`
}

// FiledRouteView is the plan as filed.
type FiledRouteView struct {
	Route      string       `json:"route,omitempty"`
	CruiseFt   float64      `json:"cruise_ft,omitempty"`
	Points     []RoutePoint `json:"points"`
	AircraftTy string       `json:"aircraft_type,omitempty"`
	// Next is the index in Points of the point the aircraft is flying
	// toward, or -1 where its position is not known.
	Next int `json:"next"`
}

// filedPoints is the filed route as places: the origin, every navlog point
// that has a position, and the destination.
func filedPoints(plan contract.FlightPlan, origin, destination contract.Airport) []RoutePoint {
	var points []RoutePoint
	if placedAirport(origin) {
		points = append(points, RoutePoint{Ident: origin.ICAO, Latitude: origin.LatitudeDeg, Longitude: origin.LongitudeDeg})
	}
	for _, fix := range plan.Fixes {
		if fix.LatitudeDeg == 0 && fix.LongitudeDeg == 0 {
			continue
		}
		points = append(points, RoutePoint{Ident: fix.Ident, Latitude: fix.LatitudeDeg, Longitude: fix.LongitudeDeg})
	}
	if placedAirport(destination) {
		points = append(points, RoutePoint{Ident: destination.ICAO, Latitude: destination.LatitudeDeg, Longitude: destination.LongitudeDeg})
	}
	return points
}

// nextOnRoute is the index of the point an aircraft at latitude, longitude
// is flying toward: the end of the leg it is nearest. It reads where the
// aircraft is, not what it was told, so an aircraft vectored off the route
// is shown the point it would rejoin toward. -1 with fewer than two points.
func nextOnRoute(points []RoutePoint, latitude, longitude float64) int {
	if len(points) < 2 {
		return -1
	}
	scale := math.Cos(latitude * math.Pi / 180)
	local := func(p RoutePoint) (float64, float64) {
		return (p.Longitude - longitude) * 60 * scale, (p.Latitude - latitude) * 60
	}
	best, bestNM := -1, math.Inf(1)
	for i := 0; i+1 < len(points); i++ {
		ax, ay := local(points[i])
		bx, by := local(points[i+1])
		dx, dy := bx-ax, by-ay
		t := 0.0
		if length := dx*dx + dy*dy; length > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/length))
		}
		x, y := ax+t*dx, ay+t*dy
		// At a joint the later leg wins: the point is behind once reached.
		if nm := math.Hypot(x, y); nm <= bestNM {
			best, bestNM = i+1, nm
		}
	}
	return best
}

// RoutePoint is one place on a drawn path.
type RoutePoint struct {
	Ident        string  `json:"ident,omitempty"`
	Latitude     float64 `json:"lat"`
	Longitude    float64 `json:"lon"`
	AltitudeFt   int     `json:"alt_ft,omitempty"`
	AltitudeRule string  `json:"alt_rule,omitempty"`
	SpeedKts     int     `json:"speed_kts,omitempty"`
	// Vectored marks the point a published vector leg starts from: the line
	// after it is ATC's to draw, not the procedure's.
	Vectored bool `json:"vectored,omitempty"`
}

// vectorLineNM is how far ahead of the aircraft a heading is drawn.
const vectorLineNM = 25

// Route is one flight's route as the map draws it: what it filed, what it
// was cleared and told, and where it has been.
func (d *Dashboard) Route(ctx context.Context, flightID string) (RouteView, error) {
	view := RouteView{FlightID: flightID}
	var record flight.Record
	if d.config.Flights != nil {
		if got, ok, err := d.config.Flights.Get(ctx, flightID); err == nil && ok {
			record = got
			view.Callsign = got.Callsign
			if d.config.Telephony != nil && got.Callsign != "" {
				view.Telephony = contract.RadioCallsign(d.config.Telephony, got.Callsign)
			}
		}
	}
	view.Conversation = d.conversationOf(ctx, flightID)
	if d.config.Trails != nil {
		trail, err := d.config.Trails.Trail(ctx, flightID)
		if err != nil {
			return view, err
		}
		view.Flown = trail
	}
	var plan contract.FlightPlan
	if d.config.Plans != nil {
		if got, ok, err := d.config.Plans.FlightPlan(ctx, flightID); err == nil && ok {
			plan = got
		}
	}
	var strip contract.Strip
	var stripped bool
	if d.config.Strips != nil {
		strip, stripped, _ = d.config.Strips.Strip(ctx, flightID)
	}
	view.Origin = firstOf(plan.Origin, strip.Facility)
	view.Destination = firstOf(plan.Destination, strip.DestinationICAO)

	origin, _ := d.airport(ctx, view.Origin)
	destination, _ := d.airport(ctx, view.Destination)
	if !plan.IsZero() {
		filed := &FiledRouteView{Route: plan.Route, CruiseFt: plan.CruiseAltitudeFt, AircraftTy: plan.AircraftICAO, Next: -1}
		filed.Points = filedPoints(plan, origin, destination)
		lat, lon := record.Ownship.LatitudeDeg, record.Ownship.LongitudeDeg
		if n := len(view.Flown); n > 0 && lat == 0 && lon == 0 {
			lat, lon = view.Flown[n-1].LatitudeDeg, view.Flown[n-1].LongitudeDeg
		}
		if lat != 0 || lon != 0 {
			filed.Next = nextOnRoute(filed.Points, lat, lon)
		}
		view.Filed = filed
	}

	if d.config.ControllerPlans != nil {
		if records, err := d.config.ControllerPlans.Plans(ctx, flightID); err == nil {
			view.Plans = plansOf(records, time.Now())
		}
	}

	told, err := d.guidance(ctx, flightID)
	if err != nil {
		return view, err
	}
	view.Instructions = placeOnTrail(told.instructions, view.Flown)

	if stripped && strip.DepartureProcedure != "" {
		departure := &ProcedureView{
			Kind: string(contract.ProcedureSID), Ident: strip.DepartureProcedure,
			Transition: strip.DepartureTransition, Runway: told.takeoffRunway, Source: "strip",
		}
		if procedure, ok := find(origin, contract.ProcedureSID, strip.DepartureProcedure); ok {
			departure.Points = d.placeLegs(ctx, procedure.Path(told.takeoffRunway, strip.DepartureTransition), origin.LatitudeDeg, origin.LongitudeDeg)
		}
		view.Departure = departure
	}

	if told.vector != nil {
		vector := *told.vector
		own := record.Ownship
		if !vector.Direct && vector.TrueDeg == 0 && vector.HeadingDeg != 0 {
			vector.TrueDeg = d.trueHeading(ctx, vector.HeadingDeg, own.LatitudeDeg, own.LongitudeDeg, origin)
		}
		if vector.Toward != "" && d.config.Fixes != nil && fixLike(vector.Toward) {
			if fix, ok, err := d.config.Fixes.Fix(ctx, vector.Toward, own.LatitudeDeg, own.LongitudeDeg); err == nil && ok {
				vector.TowardPoint = &RoutePoint{Ident: fix.Ident, Latitude: fix.LatitudeDeg, Longitude: fix.LongitudeDeg}
			}
		}
		if own.LatitudeDeg != 0 || own.LongitudeDeg != 0 {
			start := [2]float64{own.LatitudeDeg, own.LongitudeDeg}
			switch {
			case vector.Direct && vector.TowardPoint != nil:
				vector.Line = [][2]float64{start, {vector.TowardPoint.Latitude, vector.TowardPoint.Longitude}}
			case !vector.Direct && vector.TrueDeg != 0:
				from := own.Position()
				end := from.Destination(vector.TrueDeg, vectorLineNM)
				vector.Line = [][2]float64{start, {end.LatitudeDeg, end.LongitudeDeg}}
			}
		}
		view.Vector = &vector
	}

	runway := ""
	if told.approach != nil {
		runway = told.approach.Runway
	}
	arrival := told.arrival
	if arrival == nil {
		arrival = filedArrival(destination, plan.Route)
	}
	if arrival != nil {
		arrival.Runway = runway
		if procedure, ok := find(destination, contract.ProcedureSTAR, arrival.Ident); ok {
			if arrival.Transition == "" {
				arrival.Transition = transitionOf(procedure, plan.Route)
			}
			near := plan.Fixes
			lat, lon := destination.LatitudeDeg, destination.LongitudeDeg
			if len(near) > 0 {
				lat, lon = near[len(near)-1].LatitudeDeg, near[len(near)-1].LongitudeDeg
			}
			arrival.Points = d.placeLegs(ctx, procedure.Path(runway, arrival.Transition), lat, lon)
		}
		view.Arrival = arrival
	}
	if told.approach != nil {
		approach := *told.approach
		if procedure, ok := find(destination, contract.ProcedureApproach, approach.Ident); ok {
			approach.Points = d.placeLegs(ctx, procedure.Path(approach.Runway, ""), destination.LatitudeDeg, destination.LongitudeDeg)
		}
		if len(approach.Points) == 0 && approach.Runway != "" {
			// A visual is published nowhere; the final it is flown onto is
			// the runway's own, drawn off the localizer where there is one.
			if localizer, ok := destination.LocalizerFor(approach.Runway); ok {
				antenna := localizer.Position()
				final := antenna.Destination(localizer.CourseTrueDeg+180, 12)
				approach.Points = []RoutePoint{
					{Ident: "FINAL", Latitude: final.LatitudeDeg, Longitude: final.LongitudeDeg},
					{Ident: "RW" + approach.Runway, Latitude: localizer.LatitudeDeg, Longitude: localizer.LongitudeDeg},
				}
			}
		}
		view.Approach = &approach
	}
	return view, nil
}

func (d *Dashboard) airport(ctx context.Context, icao string) (contract.Airport, bool) {
	if d.config.Airports == nil || strings.TrimSpace(icao) == "" {
		return contract.Airport{}, false
	}
	airport, found, err := d.config.Airports.Airport(ctx, icao)
	if err != nil || !found {
		return contract.Airport{}, false
	}
	return airport, true
}

// trueHeading turns a magnetic heading into the true one to draw, with the
// variation where the aircraft is, or the field's own.
func (d *Dashboard) trueHeading(ctx context.Context, magnetic int, latitude, longitude float64, field contract.Airport) float64 {
	variation := 0.0
	if d.config.Declination != nil {
		if got, ok, err := d.config.Declination.Variation(ctx, latitude, longitude); err == nil && ok {
			variation = got
		} else if field.MagneticVariationKnown {
			variation = field.MagneticVariationDeg
		}
	} else if field.MagneticVariationKnown {
		variation = field.MagneticVariationDeg
	}
	heading := math.Mod(float64(magnetic)+variation, 360)
	if heading <= 0 {
		heading += 360
	}
	return heading
}

// fixLike is a word that could be a fix's identifier rather than a controller's
// description of where it was turning somebody.
func fixLike(word string) bool {
	if len(word) < 2 || len(word) > 5 {
		return false
	}
	for _, r := range word {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func placedAirport(a contract.Airport) bool { return a.LatitudeDeg != 0 || a.LongitudeDeg != 0 }

func firstOf(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
