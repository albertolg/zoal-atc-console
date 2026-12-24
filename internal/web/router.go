// Package web is the console's HTTP surface: the aircraft's socket, the
// read-only board, the operator's endpoints and the AI fleet's door, all on
// one gin engine. This file is the whole route table.
//
// It is laid out model, view, controller:
//
//	internal/web/dashboard          the board's read model
//	internal/web/model          the operator's read models
//	internal/fleet              the AI fleet, which an operator boards aircraft into
//	internal/web/view           JSON, event streams, Prometheus text, the board's page
//	internal/web/controller     reads a request, asks a model, hands the answer to a view
//	internal/web/middleware     who may ask, and whether a reader is a crawler
//
// The aircraft's socket is accepted here and served by internal/gateway, which
// is the only thing that writes to it.
package web

import (
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/web/controller"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
)

func init() {
	// Release mode: no route table printed at start, no debug warnings. The
	// console's own log says what it serves.
	gin.SetMode(gin.ReleaseMode)
}

// Router is what the surface serves. Every part is optional: a part left
// out has no routes, so a test or a split deployment mounts only its own.
type Router struct {
	// Token is the operator's credential, on the board and on every operator
	// endpoint that carries transcripts or facility names. Empty leaves them
	// open, which the composition root warns about.
	Token string

	// Dashboard is the board's read model, and Throttle what counts a client
	// reading it with no token set (#1183).
	Dashboard *dashboard.Dashboard
	Throttle  *middleware.Throttle

	// Operator answers metrics, dead letters, traces and health.
	Operator *webmodel.Operator

	// Fleet is the AI fleet's door.
	Fleet controller.Fleet

	// Aircraft is the gateway an aircraft's socket is handed to, and
	// AircraftToken the bearer token the shipped client sends on the upgrade.
	Aircraft      *gateway.Server
	AircraftToken string
}

// New builds the engine serving every part cfg names. log is where a refused
// upgrade, a crawler and a panicking handler are reported; nil is the default.
func New(cfg Router, log *slog.Logger) *gin.Engine {
	if log == nil {
		log = slog.Default()
	}
	engine := gin.New()
	// A wrong method is a 405, as it was under the standard library's mux.
	engine.HandleMethodNotAllowed = true
	engine.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		log.Error("http handler panicked", "method", c.Request.Method, "path", c.Request.URL.Path, "panic", recovered)
		c.AbortWithStatus(http.StatusInternalServerError)
	}))

	operator := middleware.Credential(cfg.Token)

	// Public: the pilot's guide moved to the plugin repository, and /docs is
	// still the address pilots were given.
	engine.GET("/docs", controller.Guide)
	engine.GET("/docs/:slug", controller.Guide)

	if cfg.Aircraft != nil {
		aircraft := controller.Aircraft{Gateway: cfg.Aircraft, Log: log}
		engine.GET(gateway.Path, middleware.Aircraft(cfg.AircraftToken, log), aircraft.Connect)
	}

	if cfg.Dashboard != nil {
		board := controller.Dashboard{Board: cfg.Dashboard}
		engine.GET("/", board.Root)
		page := engine.Group("/dashboard", operator)
		page.GET("", board.Page)
		page.GET("/assets/*filepath", board.Asset)

		// Every read is watched for crawling, and only with no token set.
		reads := engine.Group("/v1/dashboard", operator, middleware.Watched(cfg.Throttle, cfg.Token))
		reads.GET("/snapshot", board.Snapshot)
		reads.GET("/events", board.Events)
		reads.GET("/positions", board.Positions)
		reads.GET("/positions/stream", board.PositionsStream)
		reads.GET("/chart", board.Chart)
		reads.GET("/flights/:flight/route", board.Route)
		reads.GET("/flights/:flight/route/stream", board.RouteStream)
	}

	if cfg.Operator != nil {
		ops := controller.Operator{Model: cfg.Operator}
		// A load balancer asks these, and they say nothing about any aircraft.
		engine.GET("/healthz", ops.Health)
		engine.GET("/v1/controllers", ops.Controllers)

		guarded := engine.Group("", operator)
		// Whether work is piling up, what was refused, and one turn's every
		// hop: these carry transcripts and facility names.
		guarded.GET("/metrics", ops.Metrics)
		guarded.GET("/v1/dead-letters", ops.DeadLetters)
		guarded.GET("/v1/trace", ops.Trace)
	}

	if cfg.Fleet != nil {
		traffic := controller.Traffic{Fleet: cfg.Fleet}
		fleet := engine.Group("/v1/traffic/ai/aircraft", operator)
		fleet.GET("", traffic.List)
		fleet.POST("", traffic.Board)
		fleet.DELETE("/:id", traffic.Leave)
	}
	return engine
}
