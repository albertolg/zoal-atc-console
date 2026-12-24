package main

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
)

// startTraffic serves traffic_v1 clients: a publisher on every console, all
// of them sharing one ledger of what each cockpit has been sent (#1334),
// sending each the pilots near them as they report and the AI aircraft near
// them ahead of the clock.
func (c *console) startTraffic(ctx context.Context, flights *flight.Flights) error {
	if !c.cfg.Traffic {
		c.log.Info("traffic disabled")
		return nil
	}
	plans := redisstore.NewFlightPlanStore(c.redis, 0)
	publisher, err := traffic.NewPublisher(redisstore.NewTrafficStore(c.redis), redisstore.NewTrafficLedgerStore(c.redis), flights, c.streams,
		traffic.PublisherConfig{Consumer: c.cfg.Instance, Destination: func(ctx context.Context, flightID string) string {
			plan, found, err := plans.Get(ctx, flightID)
			if err != nil || !found {
				return ""
			}
			return plan.Destination
		}}, c.log)
	if err != nil {
		return err
	}
	go c.workers.run(ctx, "traffic publisher", publisher.Run)
	c.log.Info("traffic started")
	return nil
}
