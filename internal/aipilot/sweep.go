package aipilot

import (
	"context"
)

// ReasonAbandoned is why the session of an AI flight whose console died
// without leaving was ended by another.
const ReasonAbandoned = "abandoned"

// sweep ends the session of every AI flight nobody flies any more: no console
// holds its lease and it has said nothing for AbandonedAfter. A console that is
// killed never runs its Leave, and its aircraft's clearances, taxi routes and
// codes would otherwise be held until each lapsed.
func (c *Cockpit) sweep(ctx context.Context) {
	if c.cfg.Ends == nil || c.cfg.Flights == nil {
		return
	}
	records, err := c.cfg.Flights.List(ctx)
	if err != nil {
		c.log.Debug("ai sweep could not list flights", "error", err)
		return
	}
	now := c.cfg.Now()
	for _, record := range records {
		if ctx.Err() != nil {
			return // out of time: the rest are found by the next sweep
		}
		if !Simulated(record.ID) || record.Connected || record.ConnectedAt.IsZero() {
			continue
		}
		heard := record.ObservedAt
		if heard.Before(record.ConnectedAt) {
			heard = record.ConnectedAt
		}
		if now.Sub(heard) < c.cfg.AbandonedAfter {
			continue
		}
		c.mu.Lock()
		_, mine := c.flights[record.ID]
		c.mu.Unlock()
		if mine {
			continue
		}
		if c.cfg.Kept != nil {
			// The fleet will fly it on, or end it itself if it cannot.
			if kept, err := c.cfg.Kept(ctx, record.ID); err != nil || kept {
				continue
			}
		}
		if err := c.endSession(ctx, record.ID, record.ConnectedAt, ReasonAbandoned); err != nil {
			c.log.Warn("ai session not ended", "flight_id", record.ID, "error", err)
			continue
		}
	}
}
