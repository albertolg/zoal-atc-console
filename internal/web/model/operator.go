package model

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Streams is what the operator model reads from the durable streams, without a
// consumer group: looking never takes work from a worker.
type Streams interface {
	Stats(ctx context.Context, names ...string) ([]redisstore.StreamStat, error)
	Tail(ctx context.Context, stream string, count int64) ([]event.Delivery, error)
	TraceFlow(ctx context.Context, correlation string, scan int64) ([]event.FlowRecord, error)
}

// Failing is the last thing that went wrong with a hosted component and how
// many times in a row it has gone wrong. The count is what tells a crash loop
// from a blip.
type Failing struct {
	Reason string `json:"reason"`
	Runs   int    `json:"consecutive_failures"`
}

// Operator answers the questions an operator or a scraper asks about this
// console.
type Operator struct {
	// Streams is shared state, which every number is read from.
	Streams Streams
	// Instance names this console.
	Instance string
	// Started is when this console started.
	Started time.Time
	// Components are what this console hosts, and Roles the controllers.
	Components []string
	Roles      func() []contract.Role
	// Failing is every hosted component currently restarting.
	Failing func() map[string]Failing
	// AircraftReady reports whether the aircraft leg can take a new aircraft:
	// whether shared state answered its last heartbeat. Optional: without it
	// the console is assumed ready.
	AircraftReady func() bool
}

func (o *Operator) roles() []contract.Role {
	if o.Roles == nil {
		return nil
	}
	return o.Roles()
}

func (o *Operator) failing() map[string]Failing {
	if o.Failing == nil {
		return nil
	}
	return o.Failing()
}

// Health is whether this console is whole.
type Health struct {
	Status      string             `json:"status"`
	Instance    string             `json:"instance"`
	Components  []string           `json:"components"`
	Controllers []contract.Role    `json:"controllers"`
	Failing     map[string]Failing `json:"failing"`
	// Ready is false when the aircraft leg is refusing new aircraft, which a
	// load balancer has to be told rather than left to keep sending pilots.
	Ready bool `json:"-"`
}

// Health answers a load balancer and an operator alike. A gateway that cannot
// see shared state is refusing new aircraft, so the console is not ready; a
// console whose workers are restarting is running but not whole, and is
// degraded while still ready.
func (o *Operator) Health() Health {
	health := Health{
		Status: "ready", Instance: o.Instance, Ready: true,
		Components: o.Components, Controllers: o.roles(), Failing: o.failing(),
	}
	if o.AircraftReady != nil && !o.AircraftReady() {
		health.Status, health.Ready = "degraded", false
	}
	if len(health.Failing) > 0 {
		health.Status = "degraded"
	}
	return health
}

// Controllers is which controllers this console hosts.
type Controllers struct {
	Controllers []contract.Role `json:"controllers"`
}

// Controllers names the controllers this console hosts.
func (o *Operator) Controllers() Controllers {
	return Controllers{Controllers: o.roles()}
}
