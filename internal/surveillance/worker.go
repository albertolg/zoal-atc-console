package surveillance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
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

// Reports holds what each area's aircraft last said. The picture is derived
// from it, never edited directly.
type Reports interface {
	// Record stores one aircraft's report and returns the revision assigned
	// atomically to that accepted update. recorded is false for an
	// out-of-order delivery.
	Record(ctx context.Context, report Report, coast time.Duration) (revision uint64, recorded bool, err error)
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
	// behind in a busy area. Zero takes DefaultRebuild; negative rebuilds on
	// every report.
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
	return &Worker{reports: reports, pictures: pictures, stream: stream, config: cfg, log: log}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.TelemetryStream, Group: ConsumerGroup,
		Consumer: w.config.Consumer, Pace: w.config.Pace,
	}).Follow(ctx, w.stream, w.processAll)
}

func (w *Worker) processAll(ctx context.Context, deliveries []event.Delivery) error {
	for _, delivery := range deliveries {
		if err := w.Process(ctx, delivery.Event); err != nil {
			// A world picture is a projection. One report that cannot be read
			// must not wedge the queue behind it; the next report from the same
			// aircraft re-establishes everything this one would have said.
			w.log.Warn("surveillance skipped a report",
				"event_id", delivery.Event.ID, "error", err)
		}
		if err := w.stream.Ack(ctx, gateway.TelemetryStream, ConsumerGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

// Process folds one position report into its facility's picture.
func (w *Worker) Process(ctx context.Context, envelope event.Envelope) error {
	if envelope.Type != event.TypePluginTelemetry {
		return nil
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		// Logged as a warning because the aircraft would otherwise be silently
		// missing from a controller's traffic while consoles of two versions
		// run.
		w.log.Warn("position report not fused",
			"event_id", envelope.ID, "flight_id", envelope.FlightID,
			"error", event.UnsupportedSchema("telemetry", envelope.SchemaVersion))
		return nil
	}
	var telemetry gateway.TelemetryReport
	if err := json.Unmarshal(envelope.Payload, &telemetry); err != nil {
		return err
	}
	report, ok := reportFrom(telemetry)
	if !ok {
		return nil
	}
	for _, cell := range cellsNear(report.Participant.LatitudeDeg, report.Participant.LongitudeDeg, cellReachNM) {
		report.FacilityID = cell
		if err := w.file(ctx, envelope, report); err != nil {
			return err
		}
	}
	return nil
}

// file folds one report into one area's picture.
func (w *Worker) file(ctx context.Context, envelope event.Envelope, report Report) error {
	now := w.config.Now()
	revision, recorded, err := w.reports.Record(ctx, report, w.config.Coast)
	if err != nil {
		return err
	}
	if !recorded {
		w.log.Debug("ignored an older reporter update",
			"facility", report.FacilityID, "flight_id", report.Participant.FlightID)
		return nil
	}
	if w.config.Rebuild > 0 {
		due, err := w.reports.Due(ctx, report.FacilityID, w.config.Rebuild)
		if err != nil {
			return err
		}
		if !due {
			// Recorded; the next rebuild, a moment from now, will show it.
			return nil
		}
	}
	participants, err := w.reports.Participants(ctx, report.FacilityID, now, w.config.Coast)
	if err != nil {
		return err
	}
	for i := range participants {
		participants[i].Stale = now.Sub(participants[i].ObservedAt) > w.config.ParticipantFreshness
	}
	tracks := Tracks(participants)
	picture := Picture{
		FacilityID: report.FacilityID, Revision: revision,
		ObservedAt: now, Tracks: tracks,
	}
	saved, err := w.pictures.SavePicture(ctx, picture)
	if err != nil {
		return err
	}
	if !saved {
		w.log.Debug("ignored an older facility picture",
			"facility", report.FacilityID, "revision", revision)
		return nil
	}

	changed, err := event.New(
		fmt.Sprintf("%s:%d:tracks", report.FacilityID, revision),
		event.TypeWorldTrackChanged, now, Changed{
			FacilityID: report.FacilityID, Revision: revision,
			Tracks: len(tracks), ObservedAt: now,
		})
	if err != nil {
		return err
	}
	changed.Trace(envelope)
	_, err = w.stream.Publish(ctx, ChangedStream, changed)
	return err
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
