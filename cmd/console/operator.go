package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
)

// components is what every console hosts, in the order a pilot's words travel:
// in at the socket, projected, assigned to a controller, decided, and spoken
// back. Nothing here transcribes: the aircraft does, and sends the words.
// /metrics and /healthz report it, so a scraper reading several consoles sees
// the same list from each.
var components = []string{
	"navdata", "gateway", "flights", "surveillance", "weather",
	"routing", "controllers", "activation", "transmission",
	"conversation", "panel", "recording", "traffic", "dashboard",
}

// serveOperator answers what an operator or a scraper asks: whether work is
// piling up, what was refused, where one turn went, and whether this console
// is whole. Everything that carries transcripts or facility names sits behind
// the dashboard's credential where there is one.
func (c *console) serveOperator(air *gateway.Server, host *atcruntime.Host) {
	c.web.Operator = &webmodel.Operator{
		Streams: c.streams, Instance: c.cfg.Instance, Started: time.Now(),
		Components: components, Roles: host.Roles, Failing: c.workers.reported,
		AircraftReady: air.Healthy,
	}
}

// listen serves until the console is told to stop, or until the listener
// fails. The listener is the one failure that is still fatal: a port that is
// already taken is a mistake to fix rather than a condition to retry through,
// and a console nobody can reach is not serving anybody.
func (c *console) listen(ctx context.Context, stop context.CancelFunc, air *gateway.Server, host *atcruntime.Host) error {
	server := &http.Server{Addr: c.cfg.Addr, Handler: web.New(c.web, c.log), ReadHeaderTimeout: 5 * time.Second}
	listenErr := make(chan error, 1)
	go func() {
		announce(c.log, c.cfg, c.redis.InMemory(), host.Roles())
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			listenErr <- err
		}
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-listenErr:
		runErr = err
	}
	stop()
	// The aircraft first: an upgraded socket is not the HTTP server's to close,
	// and each one gives its flight up as it goes, so a pilot redialling into
	// the console replacing this one gets their own flight back rather than a
	// "#2" (2 December, ACA252).
	closing, closed := context.WithTimeout(context.Background(), 3*time.Second)
	air.Shutdown(closing)
	closed()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil && runErr == nil {
		runErr = err
	}
	return runErr
}

// loopbackOnly reports whether an address can only be reached from this
// machine.
//
// An empty host is every interface, which is the default and the dangerous
// case: `:8765` is reachable from the network whatever the machine is called.
func loopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		host = strings.TrimSpace(addr)
	}
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	parsed := net.ParseIP(host)
	return parsed != nil && parsed.IsLoopback()
}

// announce says what an operator types to reach this console: the addresses,
// what each leg asks for, and the language it will answer in. One record, so it
// stays together and is read the same way wherever the process's log goes —
// stdout, and the rotating file beside it.
func announce(log *slog.Logger, cfg config, inMemory bool, hosted []contract.Role) {
	names := make([]string, 0, len(hosted))
	for _, role := range hosted {
		names = append(names, string(role))
	}
	dashboard := "http://" + displayAddr(cfg.Addr) + "/dashboard"
	if cfg.DashboardToken == "" {
		dashboard += " (no credential: open)"
	} else {
		dashboard += " (credential required)"
	}
	// A bearer token travels in the clear unless TLS is terminated in front;
	// the console itself serves plaintext.
	auth := "none: anyone who can reach this port can connect"
	if cfg.Token != "" {
		auth = "bearer token required (in the clear unless TLS is terminated in front)"
	}
	language := "none: calls are taken by button"
	switch {
	case !cfg.HasModel():
	case cfg.LLMProvider == llm.ProviderOllama:
		language = "Ollama " + cfg.LLMModel + " at " + cfg.LLMURL
	case cfg.LLMModel == "":
		language = "the " + cfg.LLMProvider + " CLI, on its default model"
	default:
		language = cfg.LLMModel + " through the " + cfg.LLMProvider + " CLI"
	}
	attributes := []any{
		"redis_addr", cfg.RedisAddr, "redis_prefix", cfg.RedisPrefix,
		"in_memory_redis", inMemory, "aircraft_url", "ws://" + displayAddr(cfg.Addr) + gateway.Path,
		"auth", auth, "navdata", cfg.Xplane, "controllers", strings.Join(names, ", "),
		"language", language, "dashboard", dashboard, "transcribe", "in the cockpit: the aircraft sends the words",
		"log_file", cfg.LogFile, "log_max_mb", cfg.LogMaxMB, "log_backups", cfg.LogBackups,
	}
	if cfg.File != "" {
		attributes = append(attributes, "config_file", cfg.File)
	}
	log.Info("console reaches an operator over these", attributes...)
}

// displayAddr turns a bare ":8765" into something clickable.
func displayAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	return addr
}
