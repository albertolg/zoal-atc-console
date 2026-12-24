package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"

	redisgo "github.com/redis/go-redis/v9"
)

// Config identifies one Redis deployment and its key namespace. An empty
// Addr is a Redis server inside this process: see InMemory.
type Config struct {
	Addr     string
	Password string
	DB       int
	Prefix   string
}

// Client is a namespaced Redis connection.
//
// It holds two connection pools. Every command goes through raw, except a
// stream read that blocks waiting for entries, which goes through blocking.
// A blocking read holds its connection for as long as it waits, and there is
// one such reader for every aircraft the console flies as well as every
// worker, so they grow with the traffic. Sharing one pool, on 27 November
// sixty timetable aircraft and the workers held all eighty of go-redis's
// default connections in XREADGROUP; lease renewals queued behind them, the
// fleet's leases expired every minute, every aircraft vanished and came back,
// and a pilot's reply waited half a minute for airtime that never cleared.
type Client struct {
	raw      *redisgo.Client
	blocking *redisgo.Client
	prefix   string
	memory   *memory
}

// blockingPoolSize caps the connections waiting in blocking stream reads.
// Connections are opened only as readers need them; the cap is there so a
// runaway cannot exhaust the server's clients, and it is well above one
// reader per aircraft at the busiest bank flown.
const blockingPoolSize = 2048

// Open connects and verifies Redis before returning. With no address it
// starts a Redis server inside this process and connects to that instead.
func Open(ctx context.Context, cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.Prefix) == "" {
		cfg.Prefix = "atc"
	}
	var inProcess *memory
	if strings.TrimSpace(cfg.Addr) == "" {
		var err error
		if inProcess, err = startMemory(); err != nil {
			return nil, fmt.Errorf("redis: start in-process server: %w", err)
		}
		cfg.Addr = inProcess.addr()
	}
	raw := redisgo.NewClient(&redisgo.Options{
		Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB,
	})
	if err := raw.Ping(ctx).Err(); err != nil {
		_ = raw.Close()
		if inProcess != nil {
			inProcess.close()
		}
		return nil, fmt.Errorf("redis: connect to %s: %w", cfg.Addr, err)
	}
	blocking := redisgo.NewClient(&redisgo.Options{
		Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB,
		PoolSize: blockingPoolSize,
	})
	return &Client{raw: raw, blocking: blocking, prefix: strings.TrimSuffix(cfg.Prefix, ":"), memory: inProcess}, nil
}

// InMemory reports whether this client's Redis lives inside this process.
// Everything works, and nothing is shared or kept: a restart loses every
// queued message, controller state and lease, and another console cannot
// join it.
func (c *Client) InMemory() bool { return c.memory != nil }

// Addr is the address this client is connected to.
func (c *Client) Addr() string { return c.raw.Options().Addr }

// Raw exposes the client only to infrastructure adapters.
func (c *Client) Raw() *redisgo.Client { return c.raw }

// blockingReads is the pool a stream read that blocks waits on, so a reader
// never holds a connection a command is waiting for.
func (c *Client) blockingReads() *redisgo.Client { return c.blocking }

// Key builds a namespaced key from non-empty parts.
func (c *Client) Key(parts ...string) string {
	clean := make([]string, 0, len(parts)+1)
	clean = append(clean, c.prefix)
	for _, part := range parts {
		if part = strings.Trim(part, ":"); part != "" {
			clean = append(clean, part)
		}
	}
	return strings.Join(clean, ":")
}

func (c *Client) Close() error {
	err := errors.Join(c.raw.Close(), c.blocking.Close())
	if c.memory != nil {
		c.memory.close()
	}
	return err
}
