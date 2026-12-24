package main

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// flights is the read side of the flight picture: projected facts joined with
// the live ownership lease. Routing, transmission and the panel all read it.
func (c *console) flights() (*flight.Flights, *redisstore.OwnershipStore, error) {
	ownership, err := redisstore.NewOwnershipStore(c.redis, c.cfg.Instance, 0)
	if err != nil {
		return nil, nil, err
	}
	flights := flight.New(redisstore.NewFlightStore(c.redis, 0), ownership, flight.FlightsConfig{
		// The strip outranks the simulator. On a frequency with several pilots
		// on it, being called the wrong thing is the same as not being called.
		Filed: filedCallsigns(redisstore.NewFlightPlanStore(c.redis, 0)),
	})
	return flights, ownership, nil
}

// filedCallsigns is what a pilot's plan says they are called, for the projection
// that decides who a controller is talking to.
func filedCallsigns(store *redisstore.FlightPlanStore) flight.Filed {
	return flight.FiledFunc(func(ctx context.Context, flightID string) (string, bool, error) {
		plan, found, err := store.Get(ctx, flightID)
		if err != nil || !found {
			return "", false, err
		}
		return plan.Callsign, plan.Callsign != "", nil
	})
}
