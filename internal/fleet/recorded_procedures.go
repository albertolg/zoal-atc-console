package fleet

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// A timetable flight's departure and arrival were recorded against the runway
// the field was using that day, and today it may be using the other end. A
// SID flown off 24 is the wrong way out when 06 is in use, and the aircraft
// flies the fixes it filed. So each end of the recorded route is kept only
// where the runway it was recorded on is the runway the field gives this
// aircraft now. The flight files the runways it was recorded on, and every
// controller asks for the runway with them, so where the field is using the
// recorded runway at all, that is the runway this aircraft is given:
//
//  1. The runway in use matches the recorded one: the recorded SID or STAR,
//     with its runway, is filed and flown as it was.
//  2. It does not: the flight files neither the procedure nor the runway, as
//     if it had filed none, and the controllers choose one for the runway in
//     use, the way they do for any flight that filed none (Delivery off the
//     runway toward the first fix of the route, Center from the arrival
//     serving the landing runway).
//
// A field that has no runway in use to give says nothing about the recording
// either way, and the recording stands: without a runway Delivery and Center
// choose nothing, so dropping it would leave the aircraft with no procedure at
// all. The approach is not recorded; Approach always gives the one for the
// runway it lands the aircraft on.

// endInUse is the runway a field gives an aircraft now, at one end of its
// flight. Known is false where the field has no runway to give.
type endInUse struct {
	Runway string
	Known  bool
}

// refitProcedures is the flight with its recorded departure and arrival kept
// only where they fit the runways in use (see above). A departure already
// flown, by a flight caught aloft, is the zero endInUse and stands.
func refitProcedures(f timetable.Flight, departure, arrival endInUse) timetable.Flight {
	tokens := strings.Fields(f.Route)
	if f.SID != "" && departure.Known && !sameRunway(f.DepartureRunway, departure.Runway) {
		if len(tokens) > 0 && strings.EqualFold(tokens[0], f.SID) {
			tokens = tokens[1:]
		}
		f.SID, f.DepartureRunway = "", ""
	}
	if f.STAR != "" && arrival.Known && !sameRunway(f.ArrivalRunway, arrival.Runway) {
		if n := len(tokens); n > 0 && strings.EqualFold(tokens[n-1], f.STAR) {
			tokens = tokens[:n-1]
		}
		f.STAR, f.ArrivalRunway = "", ""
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

// runwayFor is the runway a field gives this aircraft now for one operation,
// the same question every controller asks about it: with the plan it would
// file as recorded (contract.RunwayQuery.Filed), so the runway compared is the
// one they will give it. A field using the recorded runway gives it, whichever
// other runways the flow also uses for the operation: Toronto departing 05 and
// 06L keeps a departure recorded off 06L on 06L.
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
	return endInUse{Runway: inUse.Runway, Known: true}
}

// refit is the flight as it is filed and flown today: its recorded procedures
// checked against the runways its fields give it now. departing is a flight
// at its stand, whose departure is still to come.
func (s *spawner) refit(ctx context.Context, f timetable.Flight, flightID string, at geo.Point, departing bool) timetable.Flight {
	var departure endInUse
	if departing && f.SID != "" {
		departure = s.runwayFor(ctx, f.Origin, contract.RunwayDeparture, f, flightID, at)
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
	return fitted
}

// recordedPlan is the plan a flight files as it was recorded, the runways
// with it: what the controllers will read, before anything is refitted.
func recordedPlan(f timetable.Flight) contract.FlightPlan {
	return contract.FlightPlan{Origin: f.Origin, Destination: f.Destination, Route: f.Route,
		DepartureRunway: f.DepartureRunway, ArrivalRunway: f.ArrivalRunway}
}
