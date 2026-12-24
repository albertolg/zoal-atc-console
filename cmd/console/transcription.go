package main

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transcription"
)

// startTranscriptionContext keeps every aircraft that transcribes in the
// cockpit supplied with the prompt this console would have transcribed with.
func (c *console) startTranscriptionContext(ctx context.Context, data published, flights *flight.Flights) error {
	situations := transcription.NewSituations(flights, transcription.SituationsConfig{
		Plans: redisstore.NewFlightPlanStore(c.redis, 0), Dataset: data.dataset, Directory: data.directory,
		Handoffs: redisstore.NewCustodyStore(c.redis), Telephony: airline.Designators(),
	})
	contexts, err := transcription.NewPusher(flights, situations, c.streams, transcription.PusherConfig{}, c.log)
	if err != nil {
		return err
	}
	go c.workers.run(ctx, "transcription context", contexts.Run)
	return nil
}
