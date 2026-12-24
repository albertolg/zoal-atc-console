package terrain

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Reports is the newest of what every aircraft has said about itself, read
// without taking it from anybody.
type Reports interface {
	Tail(ctx context.Context, stream string, count int64) ([]event.Delivery, error)
}

// Assignments is the level each aircraft has been given.
type Assignments interface {
	Assigned(ctx context.Context, flightID string) (contract.LevelAssignment, bool, error)
}

// WatchConfig is how often, and how far round each aircraft, the watch looks.
type WatchConfig struct {
	// Every is how often, and zero ten seconds.
	Every time.Duration
	// RadiusNM is how far round an aircraft tiles are read ahead of need, and
	// zero sixty miles: further than three minutes' flying and the distance a
	// minimum looks, at any speed.
	RadiusNM float64
}

// Watch keeps the ground near every aircraft read, so a controller deciding
// something does not wait for a tile, and writes down two things nobody would
// otherwise see: an aircraft assigned a level below the minimum where it is,
// and a simulator whose ground is not this one.
//
// It reads the tail of the telemetry rather than consuming it. Every console
// needs the tiles, and a consumer group would share the aircraft out between
// them.
type Watch struct {
	terrain *Ground
	levels  Assignments
	reports Reports
	config  WatchConfig
	log     *slog.Logger
	// low is the level each flight was last reported low at, and differs the
	// flights whose ground has been reported as not this one: each is said
	// once.
	low     map[string]int
	differs map[string]bool
}

const (
	// watchedReports is enough of the stream's tail to hold every aircraft in a
	// busy sky: each reports once to five times a second.
	watchedReports = 600
	// differentGroundFt is how far a simulator's own ground may be from this
	// one before it is another scenery. Along ANZ115's flight into Queenstown
	// the two differed by 43 feet in the middle and 492 at the most.
	differentGroundFt = 500.0
)

// NewWatch watches the aircraft reporting on the telemetry stream.
func NewWatch(terrain *Ground, levels Assignments, reports Reports, cfg WatchConfig, log *slog.Logger) (*Watch, error) {
	if terrain == nil || levels == nil || reports == nil {
		return nil, fmt.Errorf("terrain: the ground, the levels assigned and the aircraft's reports are required")
	}
	if cfg.Every <= 0 {
		cfg.Every = 10 * time.Second
	}
	if cfg.RadiusNM <= 0 {
		cfg.RadiusNM = 60
	}
	if log == nil {
		log = slog.Default()
	}
	return &Watch{terrain: terrain, levels: levels, reports: reports, config: cfg, log: log,
		low: map[string]int{}, differs: map[string]bool{}}, nil
}

// Run looks until the context ends.
func (w *Watch) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.config.Every)
	defer ticker.Stop()
	for {
		if err := w.Look(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Look is one pass over every aircraft that has reported lately.
func (w *Watch) Look(ctx context.Context) error {
	deliveries, err := w.reports.Tail(ctx, gateway.TelemetryStream, watchedReports)
	if err != nil {
		return err
	}
	newest := map[string]gateway.TelemetryReport{}
	for _, delivery := range deliveries {
		var report gateway.TelemetryReport
		if delivery.Event.Type != event.TypePluginTelemetry ||
			json.Unmarshal(delivery.Event.Payload, &report) != nil || report.State == nil {
			continue
		}
		newest[report.FlightID] = report
	}
	w.forget(newest)
	// The pilots' first: with nothing kept yet, a sky of the console's own
	// aircraft takes a while to read.
	for _, simulated := range []bool{false, true} {
		for flightID, report := range newest {
			if flight.Simulated(flightID) != simulated {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			at := geo.At(report.State.LatitudeDeg, report.State.LongitudeDeg)
			if !at.Usable() {
				continue
			}
			if err := w.terrain.Load(ctx, at, w.config.RadiusNM); err != nil {
				w.log.Debug("terrain near an aircraft was not read", "flight_id", flightID, "error", err)
			}
			w.lowLevel(ctx, flightID, at)
			if !simulated {
				w.otherGround(ctx, flightID, at, report)
			}
		}
	}
	return nil
}

// forget drops what was said about aircraft that have gone.
func (w *Watch) forget(reporting map[string]gateway.TelemetryReport) {
	for flightID := range w.low {
		if _, here := reporting[flightID]; !here {
			delete(w.low, flightID)
		}
	}
	for flightID := range w.differs {
		if _, here := reporting[flightID]; !here {
			delete(w.differs, flightID)
		}
	}
}

// lowLevel writes down a level assigned below the minimum over the aircraft.
// It is not always wrong, which is why it is a line in a log and not an alert:
// a published arrival or approach has altitudes of its own, lower than these.
// The position's country is not known here, so the widest distances are used.
func (w *Watch) lowLevel(ctx context.Context, flightID string, at geo.Point) {
	assigned, found, err := w.levels.Assigned(ctx, flightID)
	if err != nil || !found {
		return
	}
	minimum, err := w.terrain.Minimum(ctx, contract.TerrainQuery{Path: []geo.Point{at}})
	if err != nil || !minimum.Known() || assigned.AltitudeFt >= minimum.AltitudeFt {
		return
	}
	if w.low[flightID] == assigned.AltitudeFt {
		return
	}
	w.low[flightID] = assigned.AltitudeFt
	w.log.Info("assigned level is below the terrain minimum here", "flight_id", flightID,
		"assigned_ft", assigned.AltitudeFt, "minimum_ft", minimum.AltitudeFt, "basis", minimum.Basis,
		"role", assigned.Role, "station", assigned.Station,
		"latitude_deg", at.LatitudeDeg, "longitude_deg", at.LongitudeDeg,
		"detail", "correct on a published route or approach, whose own altitudes apply")
}

// otherGround writes down a simulator whose ground is well away from this
// one: a pilot flying other scenery, whose mountains the minima here were not
// worked out from (docs/architecture/terrain.md).
func (w *Watch) otherGround(ctx context.Context, flightID string, at geo.Point, report gateway.TelemetryReport) {
	if w.differs[flightID] {
		return
	}
	theirs := report.State.AltitudeFtMSL - report.State.HeightAGLFt
	lowest, highest, found, err := w.terrain.between(ctx, at)
	if err != nil || !found {
		return
	}
	if off := math.Max(theirs-highest, lowest-theirs); math.IsNaN(off) || off <= differentGroundFt {
		return
	}
	w.differs[flightID] = true
	w.log.Warn("the pilot's ground is not the console's: they may fly other scenery", "flight_id", flightID,
		"their_ground_ft", math.Round(theirs), "console_lowest_ft", math.Round(lowest), "console_highest_ft", math.Round(highest),
		"latitude_deg", at.LatitudeDeg, "longitude_deg", at.LongitudeDeg)
}
