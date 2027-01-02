package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// BoardRequest is an operator putting one AI aircraft at a stand.
type BoardRequest struct {
	Callsign    string  `json:"callsign"`
	ICAOType    string  `json:"icao_type"`
	Airport     string  `json:"airport"`
	Destination string  `json:"destination"`
	CruiseFt    float64 `json:"cruise_ft"`
	Route       string  `json:"route,omitempty"`
	// Stand is the stand's published name; empty takes the first free one.
	Stand string `json:"stand,omitempty"`
	// Airborne puts the aircraft in the air instead of at a stand: where,
	// how high and fast, and the channel its radio is on.
	Airborne *AirborneRequest `json:"airborne,omitempty"`
}

// AirborneRequest places an aircraft in the air.
type AirborneRequest struct {
	LatitudeDeg    float64 `json:"latitude_deg"`
	LongitudeDeg   float64 `json:"longitude_deg"`
	AltitudeFt     float64 `json:"altitude_ft"`
	HeadingDeg     float64 `json:"heading_deg"`
	GroundspeedKts float64 `json:"groundspeed_kts"`
	FrequencyMHz   float64 `json:"frequency_mhz"`
}

// Normalize writes identifiers the way the navdata and the timetable do, and
// refuses a request missing a callsign, an airport or a destination.
func (r *BoardRequest) Normalize() error {
	r.Callsign = strings.ToUpper(strings.TrimSpace(r.Callsign))
	r.Airport = strings.ToUpper(strings.TrimSpace(r.Airport))
	r.Destination = strings.ToUpper(strings.TrimSpace(r.Destination))
	if r.Callsign == "" || r.Airport == "" || r.Destination == "" {
		return ErrBoardIncomplete
	}
	return nil
}

// Boarded is what became of a board request: done here, or queued for the
// console flying the fleet.
type Boarded struct {
	FlightID string
	// Aircraft is the aircraft boarded, as the cockpit describes it. Nil when
	// the request was queued.
	Aircraft any
	Queued   bool
}

// Left is what became of a leave request: done here, or queued for the
// console flying the fleet.
type Left struct {
	FlightID string
	Queued   bool
}

// fleetRequest is an operator's request carried to whichever console flies the
// fleet. An HTTP call lands on any console behind the load balancer, and only
// the fleet's holder may board an aircraft or take one away.
type fleetRequest struct {
	Kind     string        `json:"kind"`
	FlightID string        `json:"flight_id"`
	Board    *BoardRequest `json:"board,omitempty"`
}

const (
	requestBoard = "board"
	requestLeave = "leave"
)

// serveAircraft is the operator's door to the cockpit (internal/web
// controller.Traffic). Any console answers: the one flying the fleet does
// what is asked at once, and any other puts it in line for that one.
func serveAircraft(root context.Context, cockpit *aipilot.Cockpit, pilots *aipilot.Pilots, flying *sky, data published,
	plans *redisstore.FlightPlanStore, aboard *roster, log *slog.Logger) *Operator {
	var issued atomic.Uint32
	if aboard.sharing != nil {
		issued.Store(addressesFrom(aboard.sharing.console))
	}
	board := func(ctx context.Context, request BoardRequest, flightID string) (aipilot.Aircraft, error) {
		now := time.Now().UTC()
		parked, base, err := atStand(ctx, data, request.Airport, request.Stand, request.ICAOType, flying.occupied)
		if air := request.Airborne; air != nil {
			// In the air: no stand, and the radio where it was told.
			parked = motion.Airborne(motion.State{
				Position: motion.At(air.LatitudeDeg, air.LongitudeDeg), AltitudeFt: air.AltitudeFt,
				HeadingDeg: air.HeadingDeg, GroundspeedKts: air.GroundspeedKts,
			}, motion.PerformanceOf(request.ICAOType))
			base, err = wire.TelemetrySnapshot{COM1FreqMHz: air.FrequencyMHz, ActiveCOM: 1, TransponderCode: 1200}, nil
		}
		if err != nil {
			return aipilot.Aircraft{}, Refuse(Unplaceable, err)
		}
		var fixes []flightplan.Fix
		if data.dataset != nil {
			fixes = filedRouteFixes(ctx, data.dataset, parked.State.Position, request.Route,
				routeEnds{Origin: request.Airport, Destination: request.Destination})
		}
		flyRoute(parked, request.Route, fixes)
		if err := plans.Save(ctx, flightplan.Plan{
			FlightID: flightID, Callsign: request.Callsign, Origin: request.Airport, Destination: request.Destination,
			CruiseAltFt: request.CruiseFt, AircraftICAO: strings.ToUpper(request.ICAOType), Route: request.Route,
			Fixes: fixes, FiledAt: now, Source: "operator",
		}); err != nil {
			return aipilot.Aircraft{}, Refuse(Unavailable, err)
		}
		aircraft := aipilot.Aircraft{FlightID: flightID, Callsign: request.Callsign,
			ICAOType: strings.ToUpper(request.ICAOType), ModeS: aiModeSBase + issued.Add(1)}
		var toward *motion.Point
		if field, found, _ := data.dataset.Airport(ctx, request.Destination); found {
			at := motion.At(field.LatitudeDeg, field.LongitudeDeg)
			toward = &at
		}
		flying.add(flightID, parked, request.Airport, request.Destination, toward, base)
		flying.identify(flightID, aircraft.Callsign, aircraft.ICAOType, aircraft.ModeS)
		// Boarded on the console's own context, not the request's: the flight
		// outlives the call that put it there.
		if err := cockpit.Board(root, aircraft, flying.position(flightID)); err != nil {
			flying.remove(flightID)
			if errors.Is(err, gateway.ErrFlightOwned) {
				return aipilot.Aircraft{}, Refuse(Conflict, err)
			}
			return aipilot.Aircraft{}, Refuse(Unavailable, err)
		}
		aboard.boarded(aircraft)
		return aircraft, nil
	}
	leave := func(ctx context.Context, flightID string) error {
		if err := cockpit.Leave(ctx, flightID, "operator"); err != nil {
			return err
		}
		pilots.Forget(flightID)
		flying.remove(flightID)
		aboard.left(ctx, flightID)
		return nil
	}
	return &Operator{cockpit: cockpit, roster: aboard, data: data, board: board, leave: leave, log: log}
}

// Operator is the AI fleet as the operator reaches it (internal/web
// controller.Fleet). Only the console flying the fleet may board an aircraft
// or take one away, so any other puts the request in line for that one.
type Operator struct {
	cockpit *aipilot.Cockpit
	roster  *roster
	data    published
	board   func(context.Context, BoardRequest, string) (aipilot.Aircraft, error)
	leave   func(context.Context, string) error
	log     *slog.Logger
}

// flies is whether this console is the one to put an aircraft there: it flies the
// fleet, or what is at that place.
func (o *Operator) flies(ctx context.Context, request *BoardRequest) bool {
	if o.roster.sharing == nil {
		return o.roster.Holding()
	}
	return o.roster.sharing.flies(placeOf(request, func(icao string) *motion.Point {
		field, found, err := o.data.dataset.Airport(ctx, icao)
		if err != nil || !found {
			return nil
		}
		at := motion.At(field.LatitudeDeg, field.LongitudeDeg)
		return &at
	}))
}

func (o *Operator) aboard(flightID string) bool {
	return slices.Contains(o.cockpit.Aboard(), flightID)
}

// Aircraft is what the fleet has saved, which every console can read, and
// what this one has boarded since it last saved.
func (o *Operator) Aircraft(ctx context.Context) ([]string, error) {
	ids := o.cockpit.Aboard()
	kept, err := o.roster.store.Load(ctx)
	if err != nil {
		return nil, Refuse(Unavailable, err)
	}
	for _, record := range kept {
		if !slices.Contains(ids, record.FlightID) {
			ids = append(ids, record.FlightID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (o *Operator) Board(ctx context.Context, request BoardRequest) (Boarded, error) {
	flightID := fmt.Sprintf("%sop:%s:%d", aipilot.IDPrefix, request.Callsign, time.Now().UTC().UnixMilli())
	if !o.flies(ctx, &request) {
		err := o.queue(ctx, fleetRequest{Kind: requestBoard, FlightID: flightID, Board: &request})
		return Boarded{FlightID: flightID, Queued: true}, err
	}
	aircraft, err := o.board(ctx, request, flightID)
	if err != nil {
		return Boarded{}, err
	}
	return Boarded{FlightID: flightID, Aircraft: aircraft}, nil
}

func (o *Operator) Leave(ctx context.Context, flightID string) (Left, error) {
	if !o.aboard(flightID) {
		flown := !o.roster.Holding()
		if o.roster.sharing != nil {
			var err error
			if flown, err = o.roster.store.Kept(ctx, flightID); err != nil {
				return Left{}, Refuse(Unavailable, err)
			}
		}
		if !flown {
			return Left{}, Refuse(NotFlown,
				errors.New("the ai fleet does not fly "+flightID))
		}
		err := o.queue(ctx, fleetRequest{Kind: requestLeave, FlightID: flightID})
		return Left{FlightID: flightID, Queued: true}, err
	}
	if err := o.leave(ctx, flightID); err != nil {
		return Left{}, Refuse(Unavailable, err)
	}
	return Left{FlightID: flightID}, nil
}

// queue puts a request in line for the console flying the fleet.
func (o *Operator) queue(ctx context.Context, request fleetRequest) error {
	body, err := json.Marshal(request)
	if err == nil {
		err = o.roster.store.Request(ctx, body)
	}
	return Refuse(Unavailable, err)
}

// serve carries out a request another console put in line. Nobody is waiting
// on the answer, so it goes to the log.
func (o *Operator) serve(ctx context.Context, request fleetRequest) {
	switch {
	case request.Kind == requestBoard && request.Board != nil:
		if _, err := o.board(ctx, *request.Board, request.FlightID); err != nil {
			o.log.Warn("operator's ai aircraft not boarded", "flight_id", request.FlightID, "error", err)
			return
		}
		o.log.Info("operator's ai aircraft boarded", "flight_id", request.FlightID)
	case request.Kind == requestLeave && o.aboard(request.FlightID):
		if err := o.leave(ctx, request.FlightID); err != nil {
			o.log.Warn("operator's ai aircraft did not leave", "flight_id", request.FlightID, "error", err)
			return
		}
		o.log.Info("operator's ai aircraft left", "flight_id", request.FlightID)
	case request.Kind == requestLeave:
		o.log.Info("operator asked an ai aircraft the fleet does not fly to leave", "flight_id", request.FlightID)
	}
}
