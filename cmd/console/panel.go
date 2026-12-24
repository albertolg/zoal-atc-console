package main

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/guidance"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// startPanelService answers the in-sim panel half of the shipped client. Without it a
// pilot's in-sim window asks and is never answered, which looks exactly like a
// console that is not running.
func (c *console) startPanelService(ctx context.Context, flights *flight.Flights) error {
	cfg := panel.WorkerConfig{
		Consumer:     c.cfg.Instance,
		Occupancy:    redisstore.NewOccupancyStore(c.redis),
		Conversation: redisstore.NewConversationStore(c.redis, 0),
		Plans:        redisstore.NewFlightPlanStore(c.redis, 0),
		Flights:      flights,
	}
	if c.cfg.FlightPlans {
		cfg.Filed = flightplan.NewSimBrief(flightplan.SimBriefConfig{})
	}
	answers, err := panel.NewWorker(redisstore.NewTurnOrderStore(c.redis), c.streams, cfg, c.log)
	if err != nil {
		return err
	}
	c.log.Info("panel worker started", "consumer", c.cfg.Instance,
		"actions", strings.Join(panel.Answered(), ","), "flight_plans", c.cfg.FlightPlans)
	go c.workers.run(ctx, "panel", answers.Run)

	// The tiles. A panel is fed by push and never by polling, so without this
	// a pilot's own altitude, radio and facility read as dashes for the whole
	// flight however much the console knows.
	tiles, err := panel.NewProjector(flights, c.streams,
		panel.ProjectorConfig{Consumer: c.cfg.Instance}, c.log)
	if err != nil {
		return err
	}
	go c.workers.run(ctx, "panel tiles", tiles.Run)

	// The call buttons: each position's menu, sent to the cockpit after every
	// turn and whenever it tunes the position (docs/architecture/pilot-menu.md).
	menus, err := panel.NewMenuCarrier(c.streams,
		panel.MenuCarrierConfig{Consumer: c.cfg.Instance, Fence: redisstore.NewMenuFenceStore(c.redis)}, c.log)
	if err != nil {
		return err
	}
	go c.workers.run(ctx, "panel menus", menus.Run)

	// The lights: the taxi route Ground cleared, for a cockpit that draws it
	// (#1041).
	lights, err := guidance.NewCarrier(c.streams, flights,
		guidance.CarrierConfig{Consumer: c.cfg.Instance}, c.log)
	if err != nil {
		return err
	}
	go c.workers.run(ctx, "taxi guidance", lights.Run)
	return nil
}
