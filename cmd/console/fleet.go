package main

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/fleet"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// startFleet flies the aircraft this console flies itself, and gives the
// operator its door to them.
func (c *console) startFleet(ctx context.Context, data published, own gateway.Ownership, flights *flight.Flights,
	day *timetable.Timetable, calls *transmission.Calls, hearings frequency.Hearings, field contract.Configuration) error {
	flying, err := fleet.Start(ctx, fleet.Config{
		Shared: c.redis, Streams: c.streams, Dataset: data.dataset, Directory: data.directory,
		Ownership: own, Flights: flights, Calls: calls, Hearings: hearings, Field: field,
		Timetable: day, TimetableAt: c.cfg.TimetableAt, Traffic: c.cfg.Traffic, Ceiling: c.cfg.FleetCeiling,
		ByGroup:  c.cfg.FleetByGroup,
		Consumer: c.cfg.Instance,
		Run: func(name string, component func(context.Context) error) {
			c.workers.start(ctx, name, component)
		},
	}, c.log)
	if err != nil {
		return err
	}
	c.web.Fleet = flying.Operator
	return nil
}
