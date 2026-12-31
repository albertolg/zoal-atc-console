package surveillance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	ConsumerGroup = "surveillance-workers"
	// ChangedStream carries the fact that a facility's picture moved. It is a
	// notification and not the picture: consumers read the canonical projection
	// rather than reassembling it from a stream.
	ChangedStream = "world-track-changed"
)

// Freshness bounds, so that an aircraft that stopped reporting is not shown as
// though it were still seen.
const (
	// DefaultParticipantFreshness is how long an ownship report stands before
	// the flight is shown as a stale participant. The client reports one to five
	// times a second, so silence this long is not a gap.
	DefaultParticipantFreshness = 15 * time.Second
	// DefaultCoast is how long a stale track is kept before it is dropped
	// entirely. Long enough to survive a reconnect, short enough that a
	// controller is not looking at somebody who left.
	DefaultCoast = 2 * time.Minute
	// DefaultRebuild is how often an area's picture is assembled at most. An
	// aircraft reports every one to two seconds, so a picture a second old is
	// one report behind at worst.
	DefaultRebuild = time.Second
)

// Report is one aircraft's contribution to an area's picture: where it is.
type Report struct {
	FacilityID  string
	Participant Participant
}

// Filing is what became of a report in one area.
type Filing struct {
	Area string
	// Revision is the one assigned atomically to the accepted update, and the
	// area's last where the report was not.
	Revision uint64
	// Recorded is false for an out-of-order delivery.
	Recorded bool
}

// Reports holds what each area's aircraft last said. The picture is derived
// from it, never edited directly.
type Reports interface {
	// RecordIn stores one aircraft's report in each of the areas, and is what
	// became of it in each. An area that could not be written is left out, and
	// the error says why.
	RecordIn(ctx context.Context, areas []string, report Report, coast time.Duration) ([]Filing, error)
	// Due claims the next rebuild of an area's picture: true for at most one
	// caller, on any console, in each `every`.
	Due(ctx context.Context, facilityID string, every time.Duration) (bool, error)
	// Participants is every aircraft the area holds that has reported within
	// coast of now.
	Participants(ctx context.Context, facilityID string, now time.Time, coast time.Duration) ([]Participant, error)
}

// WorkerConfig configures one surveillance worker.
type WorkerConfig struct {
	Consumer             string
	ParticipantFreshness time.Duration
	Coast                time.Duration
	// Rebuild is the most often one area's picture is rebuilt. Every report is
	// recorded as it arrives, but assembling the picture reads every aircraft
	// in the area and writes them all back, so doing it on every report falls
	// behind in a busy area. Zero takes DefaultRebuild; negative sets no
	// interval, and rebuilds as soon as something is filed.
	Rebuild time.Duration
	event.Pace
	Now func() time.Time
}

// Worker keeps each facility's canonical picture current.
//
// It decides nothing: each aircraft says where it is, and the picture is
// every aircraft's latest word, current or gone quiet.
type Worker struct {
	reports  Reports
	pictures PictureStore
	stream   event.Stream
	config   WorkerConfig
	log      *slog.Logger
	rebuilds *rebuilds
	late     event.Late
}

func NewWorker(reports Reports, pictures PictureStore, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if reports == nil || pictures == nil || stream == nil {
		return nil, fmt.Errorf("surveillance: state, picture store and event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("surveillance: worker consumer is required")
	}
	if cfg.ParticipantFreshness <= 0 {
		cfg.ParticipantFreshness = DefaultParticipantFreshness
	}
	if cfg.Coast <= 0 {
		cfg.Coast = DefaultCoast
	}
	if cfg.Rebuild == 0 {
		cfg.Rebuild = DefaultRebuild
	}
	cfg.Pace = cfg.Pace.Or(64)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{
		reports: reports, pictures: pictures, stream: stream, config: cfg, log: log,
		rebuilds: newRebuilds(),
	}, nil
}

// reportLanes is how many aircraft's reports are filed at once.
const reportLanes = 16

// Run files reports and keeps the pictures of the areas they are in, until the
// context ends. The two are apart so that neither waits for the other: a busy
// area gets a report every few milliseconds and a picture once a second.
func (w *Worker) Run(ctx context.Context) error {
	working, stop := context.WithCancel(ctx)
	var pictures sync.WaitGroup
	pictures.Go(func() { w.keepPictures(working) })
	defer pictures.Wait()
	defer stop()
	return (&event.Subscription{
		Stream: gateway.TelemetryStream, Group: ConsumerGroup,
		Consumer: w.config.Consumer, Pace: w.config.Pace,
	}).FollowByFlight(ctx, w.stream, reportLanes, gateway.ReportedFlight, w.fileNewest)
}

// fileNewest files the last of one aircraft's waiting reports. Where it was
// before that is on no picture.
func (w *Worker) fileNewest(ctx context.Context, deliveries []event.Delivery) error {
	entries := make([]string, 0, len(deliveries))
	var newest Report
	var cause event.Envelope
	for _, delivery := range deliveries {
		entries = append(entries, delivery.EntryID)
		report, ok, err := w.read(delivery.Event)
		if err != nil {
			w.skipped(delivery.Event, err)
		}
		if ok && (cause.ID == "" || report.Participant.ObservedAt.After(newest.Participant.ObservedAt)) {
			newest, cause = report, delivery.Event
		}
	}
	if cause.ID != "" {
		areas, err := w.file(ctx, cause, newest)
		if err != nil {
			w.skipped(cause, err)
		}
		w.rebuilds.add(areas)
	}
	if err := w.stream.Ack(ctx, gateway.TelemetryStream, ConsumerGroup, entries...); err != nil {
		return err
	}
	now := time.Now()
	w.late.Finished(deliveries, now)
	w.late.Say(now, w.log, "traffic pictures are behind: position reports waited to be filed")
	return nil
}

// skipped says a report was not filed. A world picture is a projection: one
// report that cannot be read must not wedge the queue behind it, and the next
// from the same aircraft re-establishes everything this one would have said.
func (w *Worker) skipped(envelope event.Envelope, err error) {
	w.log.Warn("surveillance skipped a report", "event_id", envelope.ID, "error", err)
}

// Process files one position report and assembles the pictures it is on, where
// they are due.
func (w *Worker) Process(ctx context.Context, envelope event.Envelope) error {
	report, ok, err := w.read(envelope)
	if err != nil || !ok {
		return err
	}
	areas, err := w.file(ctx, envelope, report)
	if err != nil {
		return err
	}
	for area, last := range areas {
		if _, err := w.assemble(ctx, area, last); err != nil {
			return err
		}
	}
	return nil
}

// read is the position report in an envelope, if there is one to file.
func (w *Worker) read(envelope event.Envelope) (Report, bool, error) {
	if envelope.Type != event.TypePluginTelemetry {
		return Report{}, false, nil
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		// Logged as a warning because the aircraft would otherwise be silently
		// missing from a controller's traffic while consoles of two versions
		// run.
		w.log.Warn("position report not fused",
			"event_id", envelope.ID, "flight_id", envelope.FlightID,
			"error", event.UnsupportedSchema("telemetry", envelope.SchemaVersion))
		return Report{}, false, nil
	}
	var telemetry gateway.TelemetryReport
	if err := json.Unmarshal(envelope.Payload, &telemetry); err != nil {
		return Report{}, false, err
	}
	report, ok := reportFrom(telemetry)
	return report, ok, nil
}

// file records one report in every area within reach of it, and is the areas
// whose pictures now lack it.
func (w *Worker) file(ctx context.Context, envelope event.Envelope, report Report) (map[string]filed, error) {
	areas := map[string]filed{}
	cells := cellsNear(report.Participant.LatitudeDeg, report.Participant.LongitudeDeg, cellReachNM)
	filings, err := w.reports.RecordIn(ctx, cells, report, w.config.Coast)
	for _, filing := range filings {
		if !filing.Recorded {
			w.log.Debug("ignored an older reporter update",
				"facility", filing.Area, "flight_id", report.Participant.FlightID)
			continue
		}
		areas[filing.Area] = filed{revision: filing.Revision, cause: envelope}
	}
	return areas, err
}

// Changed says a facility's picture moved, and nothing about how. Consumers
// read the canonical projection: a stream of deltas would be a second version
// of the world, free to drift from it.
type Changed struct {
	FacilityID string    `json:"facility_id"`
	Revision   uint64    `json:"revision"`
	Tracks     int       `json:"tracks"`
	ObservedAt time.Time `json:"observed_at"`
}

// reportFrom turns one position report into a facility contribution.
func reportFrom(telemetry gateway.TelemetryReport) (Report, bool) {
	state := telemetry.State
	if state == nil || telemetry.FlightID == "" {
		return Report{}, false
	}
	point := geo.At(state.LatitudeDeg, state.LongitudeDeg)
	if !point.Usable() {
		return Report{}, false
	}
	// Filed by area, not by the field the simulator says is nearest: the
	// caller decides which cells (area.go).
	report := Report{
		Participant: Participant{
			FlightID:      telemetry.FlightID,
			Callsign:      strings.TrimSpace(state.Callsign),
			AircraftType:  strings.ToUpper(strings.TrimSpace(state.ICAOType)),
			ModeS:         state.ModeS,
			LatitudeDeg:   state.LatitudeDeg,
			LongitudeDeg:  state.LongitudeDeg,
			AltitudeFtMSL: state.AltitudeFtMSL,
			// The sim reports the ownship's heading and no separate track. On
			// the surface they are the same; in the air the store replaces it
			// with the track derived from successive reports.
			GroundTrackDeg:   state.HeadingTrueDeg,
			GroundspeedKts:   state.GroundspeedKts,
			VerticalSpeedFpm: state.VerticalSpeedFPM,
			OnGround:         state.OnGround,
			ObservedAt:       telemetry.ObservedAt,
		},
	}
	// A client's own traffic block, from any plugin old enough to send one,
	// is not read: every aircraft near a pilot reports itself.
	return report, true
}
