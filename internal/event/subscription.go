package event

import (
	"context"
	"log/slog"
	"time"
)

// Every hop in this console is a worker reading one stream through a consumer
// group, and they all read it the same way: take over what another consumer
// left unacknowledged, then take what is new. What a worker does with an entry,
// and when it acknowledges it, which decides its delivery guarantee, stays in
// the worker.

// Pace is how a consumer reads: how many entries it takes at once, how long it
// waits for new work before looking again, and how long another consumer's
// entry sits unacknowledged before this one takes it over.
type Pace struct {
	BatchSize int64
	ReadBlock time.Duration
	ClaimIdle time.Duration
}

const (
	defaultReadBlock = time.Second
	defaultClaimIdle = 30 * time.Second
)

// Or fills in what was left unset. The batch is the worker's own judgement of
// its load; the wait and the takeover window are the same everywhere.
func (p *Pace) Or(batch int64) Pace {
	out := *p
	if out.BatchSize <= 0 {
		out.BatchSize = batch
	}
	if out.ReadBlock <= 0 {
		out.ReadBlock = defaultReadBlock
	}
	if out.ClaimIdle <= 0 {
		out.ClaimIdle = defaultClaimIdle
	}
	return out
}

// Subscription is one consumer's place in one stream's consumer group.
type Subscription struct {
	Stream   string
	Group    string
	Consumer string
	Pace
	// Log, where set, is told when the stream dropped entries before this group
	// had read them (sayDropped).
	Log *slog.Logger
}

// Dropper is a stream that keeps a bounded number of entries, and can say how
// many it has dropped that a group will now never read.
type Dropper interface {
	Dropped(ctx context.Context, stream, group string) (int64, error)
}

// droppedEvery is how often a consumer asks whether it is losing entries.
const droppedEvery = 10 * time.Second

// sayDropped is asked before a pass, because the pass moves the group on past
// what it lost. The count is what was dropped since the group last read, so it
// is the least that was lost and not the total.
func (s *Subscription) sayDropped(ctx context.Context, port Stream) {
	dropper, ok := port.(Dropper)
	if !ok {
		return
	}
	dropped, err := dropper.Dropped(ctx, s.Stream, s.Group)
	if err != nil {
		s.Log.Debug("not known whether the stream dropped entries unread", "stream", s.Stream, "group", s.Group, "error", err)
		return
	}
	if dropped > 0 {
		s.Log.Error("the stream dropped entries before they were read; what they asked for is lost",
			"stream", s.Stream, "group", s.Group, "at_least", dropped)
	}
}

// Handler is given the entries one read returned, in order. Returning an error
// stops the consumer and leaves whatever was not acknowledged to be claimed
// again, by this consumer or another.
type Handler func(context.Context, []Delivery) error

// Each handles a batch one entry at a time, stopping at the first failure.
func Each(handle func(context.Context, Delivery) error) Handler {
	return func(ctx context.Context, deliveries []Delivery) error {
		for _, delivery := range deliveries {
			if err := handle(ctx, delivery); err != nil {
				return err
			}
		}
		return nil
	}
}

// Pass reads the stream once: stale work first, because it has waited longest,
// then new.
func (s *Subscription) Pass(ctx context.Context, port Stream, handle Handler) error {
	reclaimed, err := port.ClaimStale(ctx, s.Stream, s.Group, s.Consumer, s.ClaimIdle, s.BatchSize)
	if err != nil {
		return err
	}
	if err := handle(ctx, reclaimed); err != nil {
		return err
	}
	deliveries, err := port.ReadNew(ctx, s.Stream, s.Group, s.Consumer, s.BatchSize, s.ReadBlock)
	if err != nil {
		return err
	}
	return handle(ctx, deliveries)
}

// Follow reads the stream until the context ends. Anything in after runs once
// every pass, in order, for work a consumer does on the same beat as its
// reading. A failure is returned; a context that ended is not one.
func (s *Subscription) Follow(ctx context.Context, port Stream, handle Handler, after ...func(context.Context) error) error {
	if err := port.EnsureGroup(ctx, s.Stream, s.Group); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	var asked time.Time
	for ctx.Err() == nil {
		if s.Log != nil && time.Since(asked) >= droppedEvery {
			s.sayDropped(ctx, port)
			asked = time.Now()
		}
		err := s.Pass(ctx, port, handle)
		for _, step := range after {
			if err != nil {
				break
			}
			err = step(ctx)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
	return nil
}

// FollowEach reads several streams with one consumer, a pass over each in
// turn, until the context ends. handle is asked for the handler of each
// subscription, so one worker can treat its streams differently.
func FollowEach(ctx context.Context, port Stream, subscriptions []Subscription, handle func(Subscription) Handler) error {
	for _, subscription := range subscriptions {
		if err := port.EnsureGroup(ctx, subscription.Stream, subscription.Group); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
	for ctx.Err() == nil {
		for _, subscription := range subscriptions {
			if err := subscription.Pass(ctx, port, handle(subscription)); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
	}
	return nil
}

// Together runs several loops side by side and waits for all of them. The
// first failure is returned as soon as it happens; the rest stop when the
// caller's context does.
func Together(ctx context.Context, loops ...func(context.Context) error) error {
	errs := make(chan error, len(loops))
	for _, loop := range loops {
		go func() { errs <- loop(ctx) }()
	}
	for range loops {
		if err := <-errs; err != nil && ctx.Err() == nil {
			return err
		}
	}
	return nil
}
