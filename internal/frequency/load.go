package frequency

import (
	"context"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Load is how a channel was used over a recent window: how much of it was
// held, the union of every claim so two voices stepping on each other count
// once, and how long transmissions waited for it. It decides nothing; staffing
// reads it to open and close positions (#1094, #1103). Only what was said in
// range of site counts: a busy Memphis Ground opens nothing at Ottawa (#1384).
type Load interface {
	// Busy is the fraction of [now-window, now] somebody held the channel,
	// from 0 to 1.
	Busy(ctx context.Context, channel contract.FrequencyHz, site Site, window time.Duration, now time.Time) (float64, error)
	// WaitedFor is the 95th percentile of how long the transmissions
	// recorded in [now-window, now] waited for the channel, and how many
	// there were.
	WaitedFor(ctx context.Context, channel contract.FrequencyHz, site Site, window time.Duration, now time.Time) (time.Duration, int, error)
}

// Waits records how long a transmission waited for its channel before it
// went out: behind the voice before it, until the channel was quiet (#1142).
// It is what a pilot on a busy frequency feels, and what a position splits
// on (#1103).
type Waits interface {
	// Waited records that transmission id, sent on channel at site at at,
	// waited wait for it. Recording one id twice keeps one.
	Waited(ctx context.Context, channel contract.FrequencyHz, site Site, id string, at time.Time, wait time.Duration) error
}

// P95 is the 95th percentile of waits by nearest rank: sorted, the element at
// ceil(0.95 n) - 1. Zero for none.
func P95(waits []time.Duration) time.Duration {
	if len(waits) == 0 {
		return 0
	}
	sorted := slices.Sorted(slices.Values(waits))
	return sorted[max((95*len(sorted)+99)/100-1, 0)]
}

// Interval is one claim on a channel, from when it began to when it ended.
type Interval struct {
	From, Until time.Time
}

// BusyFraction is the share of [from, to] covered by the union of intervals,
// each clipped to the window. Zero for an empty or inverted window.
func BusyFraction(intervals []Interval, from, to time.Time) float64 {
	span := to.Sub(from)
	if span <= 0 {
		return 0
	}
	clipped := make([]Interval, 0, len(intervals))
	for _, in := range intervals {
		start, end := in.From, in.Until
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			clipped = append(clipped, Interval{From: start, Until: end})
		}
	}
	slices.SortFunc(clipped, func(a, b Interval) int { return a.From.Compare(b.From) })
	var covered time.Duration
	var current *Interval
	for i := range clipped {
		in := clipped[i]
		if current != nil && !in.From.After(current.Until) {
			if in.Until.After(current.Until) {
				current.Until = in.Until
			}
			continue
		}
		if current != nil {
			covered += current.Until.Sub(current.From)
		}
		current = &in
	}
	if current != nil {
		covered += current.Until.Sub(current.From)
	}
	return float64(covered) / float64(span)
}
