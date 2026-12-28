package fleet

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// A timetable flight's departure and arrival were recorded against the runway
// the field was using that day, and today it may be using another. A SID flown
// off the wrong end leads the wrong way out, so each end of the recorded route
// is kept only where it leads from or to the runway the field gives this aircraft
// now:
//
//   1. The runways match: the recorded SID or STAR is filed with its runway.
//   2. They do not, but the SID is published for the runway given too: it is filed
//      with that runway. The field gives parallels by the way the SID turns, and
//      could not without it.
//   3. Otherwise the flight does not file the procedure, and the controllers
//      choose one for the runway in use as they do for any flight that filed
//      none (Delivery the departure, Center the arrival). An arrival files the
//      runway the field gives it now. The field chose it by the gate of the
//      recorded STAR, and without that would go by its origin: into Miami a
//      flight from St Louis comes in from the west, for either parallel, and its
//      origin is north.
//
// A field with no runway in use to give keeps the recording: without a runway
// the controllers choose no procedure either, and dropping it would leave the
// aircraft with none. The approach is not recorded; Approach always assigns
// it.

// endInUse is the runway a field gives an aircraft now, at one end of its
// flight. Known is false where the field has no runway to give.
type endInUse struct {
	Runway string
	Known  bool
	// ServesSID is the recorded departure being published for Runway.
	ServesSID bool
	// Others are the ends it could as well give an arrival
	// (contract.RunwayInUse).
	Others []string
}

// refitProcedures is the flight with its recorded departure and arrival kept
// only where they fit the runways in use (see above). A departure already
// flown, by a flight caught aloft, is the zero endInUse and stands.
func refitProcedures(f timetable.Flight, departure, arrival endInUse) timetable.Flight {
	tokens := strings.Fields(f.Route)
	if f.SID != "" && departure.Known && !sameRunway(f.DepartureRunway, departure.Runway) {
		if departure.ServesSID {
			f.DepartureRunway = departure.Runway
		} else {
			if len(tokens) > 0 && strings.EqualFold(tokens[0], f.SID) {
				tokens = tokens[1:]
			}
			f.SID, f.DepartureRunway = "", ""
		}
	}
	if f.STAR != "" && arrival.Known && !sameRunway(f.ArrivalRunway, arrival.Runway) {
		if n := len(tokens); n > 0 && strings.EqualFold(tokens[n-1], f.STAR) {
			tokens = tokens[:n-1]
		}
		f.STAR, f.ArrivalRunway = "", arrival.Runway
	}
	for len(tokens) > 0 && strings.EqualFold(tokens[0], "DCT") {
		tokens = tokens[1:]
	}
	for n := len(tokens); n > 0 && strings.EqualFold(tokens[n-1], "DCT"); n = len(tokens) {
		tokens = tokens[:n-1]
	}
	f.Route = strings.Join(tokens, " ")
	return f
}

// sameRunway is whether two names are one runway end: "6L", "06L" and
// "RW06L" are. An empty recorded runway is no runway and matches nothing.
func sameRunway(recorded, inUse string) bool {
	a, b := runwayName(recorded), runwayName(inUse)
	return a != "" && a == b
}

func runwayName(runway string) string {
	name := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(runway)), "RW")
	if name != "" && (len(name) == 1 || name[1] < '0' || name[1] > '9') {
		name = "0" + name
	}
	return name
}

// runwayFor is the runway a field gives this aircraft now for one operation.
// It asks the question every controller asks, with the recorded plan filed
// (contract.RunwayQuery.Filed), so the runway compared is the one they will
// give it. A field using the recorded runway gives that one, whichever others
// it also uses for the operation.
func (s *spawner) runwayFor(ctx context.Context, airport string, operation contract.RunwayOperation,
	f timetable.Flight, flightID string, at geo.Point) endInUse {
	if s.field == nil || strings.TrimSpace(airport) == "" {
		return endInUse{}
	}
	query := contract.RunwayQuery{Operation: operation, FlightID: flightID, AircraftType: f.ICAOType, Position: &at}
	inUse, known, err := s.field.InUse(ctx, airport, query.Filed(recordedPlan(f), airport))
	if err != nil || !known || inUse.Runway == "" {
		return endInUse{}
	}
	return endInUse{Runway: inUse.Runway, Known: true, Others: inUse.Others}
}

// refit is the flight as it is filed and flown today: its recorded procedures
// checked against the runways its fields give it now. departing is a flight
// at its stand, whose departure is still to come. The second answer is the runway
// it is to land on, asked only where it recorded a STAR.
func (s *spawner) refit(ctx context.Context, f timetable.Flight, flightID string, at geo.Point, departing bool) (timetable.Flight, endInUse) {
	var departure endInUse
	if departing && f.SID != "" {
		departure = s.runwayFor(ctx, f.Origin, contract.RunwayDeparture, f, flightID, at)
		departure.ServesSID = s.servesSID(ctx, f, departure.Runway)
	}
	var arrival endInUse
	if f.STAR != "" {
		arrival = s.runwayFor(ctx, f.Destination, contract.RunwayArrival, f, flightID, at)
	}
	fitted := refitProcedures(f, departure, arrival)
	if fitted.SID != f.SID || fitted.STAR != f.STAR {
		s.log.Info("traffic flight's recorded procedures refitted to the runways in use", "flight_id", flightID,
			"callsign", f.Callsign, "recorded_sid", f.SID, "recorded_departure_runway", f.DepartureRunway,
			"departure_runway_in_use", departure.Runway, "recorded_star", f.STAR,
			"recorded_arrival_runway", f.ArrivalRunway, "arrival_runway_in_use", arrival.Runway,
			"route", fitted.Route)
	}
	return fitted, arrival
}

// servesSID reports whether the recorded departure is published for a runway of its
// origin.
func (s *spawner) servesSID(ctx context.Context, f timetable.Flight, runway string) bool {
	if s.data.dataset == nil || runway == "" {
		return false
	}
	airport, found, err := s.data.dataset.Airport(ctx, f.Origin)
	if err != nil || !found {
		return false
	}
	sid, published := filedProcedure(airport.Procedures, contract.ProcedureSID, f.SID)
	return published && sid.Serves(runway)
}

// recordedPlan is the plan a flight files as it was recorded, the runways
// with it: what the controllers will read, before anything is refitted.
func recordedPlan(f timetable.Flight) contract.FlightPlan {
	return contract.FlightPlan{Origin: f.Origin, Destination: f.Destination, Route: f.Route,
		DepartureRunway: f.DepartureRunway, ArrivalRunway: f.ArrivalRunway}
}
