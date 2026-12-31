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
	// Addr is host:port, or the path of a Unix socket Redis listens on (unix://
	// before it, or a leading slash). A console on Redis's own machine reaches it
	// over the socket for less of Redis's one thread than over TCP
	// (docs/development/foundations.md, "Redis").
	Addr     string
	Password string
	DB       int
	Prefix   string
}

// Client is a namespaced Redis connection.
//
// It holds two connection pools. Every command goes through raw, except a
// stream read that blocks waiting for entries, which goes through blocking. A
// blocking read holds its connection for as long as it waits, and there is one
// such reader per worker and per aircraft the console flies. In a shared pool
// enough of them would take every connection, and lease renewals queued behind
// them would expire.
type Client struct {
	raw      *redisgo.Client
	blocking *redisgo.Client
	prefix   string
	memory   *memory
}

// blockingPoolSize caps the connections waiting in blocking stream reads.
// Connections are opened only as readers need them; the cap keeps a runaway
// from exhausting the server's clients, and is well above one reader per
// aircraft and worker.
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
	network, addr := dial(cfg.Addr)
	raw := redisgo.NewClient(&redisgo.Options{
		Network: network, Addr: addr, Password: cfg.Password, DB: cfg.DB,
	})
	if err := raw.Ping(ctx).Err(); err != nil {
		_ = raw.Close()
		if inProcess != nil {
			inProcess.close()
		}
		return nil, fmt.Errorf("redis: connect to %s: %w", cfg.Addr, err)
	}
	blocking := redisgo.NewClient(&redisgo.Options{
		Network: network, Addr: addr, Password: cfg.Password, DB: cfg.DB,
		PoolSize: blockingPoolSize,
	})
	return &Client{raw: raw, blocking: blocking, prefix: strings.TrimSuffix(cfg.Prefix, ":"), memory: inProcess}, nil
}

// dial is how an address is reached: a Unix socket for a path, TCP otherwise.
func dial(addr string) (network, address string) {
	if path, ok := strings.CutPrefix(addr, "unix://"); ok {
		return "unix", path
	}
	if strings.HasPrefix(addr, "/") {
		return "unix", addr
	}
	return "tcp", addr
}

// InMemory reports whether this client's Redis lives inside this process.
// Nothing is then shared or kept: a restart loses every queued message,
// controller state and lease, and another console cannot join it.
func (c *Client) InMemory() bool { return c.memory != nil }

// Addr is the address this client is connected to.
func (c *Client) Addr() string { return c.raw.Options().Addr }

// Raw exposes the client only to infrastructure adapters.
func (c *Client) Raw() *redisgo.Client { return c.raw }

// blockingReads is the pool blocking stream reads use, so a waiting reader
// never holds a connection a command needs.
func (c *Client) blockingReads() *redisgo.Client { return c.blocking }

// Key builds a namespaced key from non-empty parts.
func (c *Client) Key(parts ...string) string {
	var key strings.Builder
	key.WriteString(c.prefix)
	for _, part := range parts {
		if part = strings.Trim(part, ":"); part != "" {
			key.WriteByte(':')
			key.WriteString(part)
		}
	}
	return key.String()
}

func (c *Client) Close() error {
	err := errors.Join(c.raw.Close(), c.blocking.Close())
	if c.memory != nil {
		c.memory.close()
	}
	return err
}
