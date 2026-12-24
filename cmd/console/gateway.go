package main

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

// startGateway builds the aircraft leg — the turns open between push-to-talk
// and transcript, and the socket endpoint — over the same ownership lease
// everything else reads to find out where a pilot is, and projects what the
// aircraft send into who is flying.
func (c *console) startGateway(ctx context.Context, own *redisstore.OwnershipStore) (*gateway.Server, error) {
	turns, err := turn.NewOpenTurns(redisstore.NewTurnOrderStore(c.redis))
	if err != nil {
		return nil, err
	}
	air, err := gateway.NewServer(own, turns, c.streams, gateway.Config{
		Console:   c.cfg.Instance,
		Occupancy: redisstore.NewOccupancyStore(c.redis),
		Handover:  own,
		Records:   redisstore.NewFlightStore(c.redis, 0),
	}, c.log)
	if err != nil {
		return nil, err
	}
	go c.workers.run(ctx, "gateway leases", air.Run)
	c.web.Aircraft, c.web.AircraftToken = air, c.cfg.Token

	return air, nil
}
