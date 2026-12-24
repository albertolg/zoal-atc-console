package main

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/recording"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// startRecords keeps what was said and what was flown.
//
// The conversation is the only scrollback a radio has. It is written from the
// two places words exist — what the pilots said and what the controllers
// decided to say — through consumer groups of its own, so it takes no work
// away from routing or transmission.
//
// The recording keeps every flight on disk as it is flown so it can be flown
// again: one directory per flight session under -recordings, bounded by the
// pilot pressing "new flight", and written as events arrive, so clearing Redis
// afterwards costs nothing that was already recorded.
func (c *console) startRecording(ctx context.Context) error {
	if strings.TrimSpace(c.cfg.Recordings) == "" {
		c.log.Info("not recording flights: no -recordings directory")
		return nil
	}
	recorder, err := recording.NewWorker(redisstore.NewRecordingSessionStore(c.redis, 0),
		redisstore.NewFlightPlanStore(c.redis, 0), c.streams,
		recording.WorkerConfig{Dir: c.cfg.Recordings, Keep: c.cfg.RecordingsKeep, Consumer: c.cfg.Instance}, c.log)
	if err != nil {
		return err
	}
	c.log.Info("recording flights", "dir", c.cfg.Recordings, "keep", c.cfg.RecordingsKeep, "consumer", c.cfg.Instance)
	go c.workers.run(ctx, "recording", recorder.Run)
	return nil
}
