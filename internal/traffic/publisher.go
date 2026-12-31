package traffic

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// PublisherGroup is the publisher's consumer group on the telemetry stream.
const PublisherGroup = "traffic-publishers"

// Flights is the part of the flight projection the publisher reads: whether a
// flight's client asked for traffic.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

// Ledger is what each cockpit has been sent, shared by every console that
// publishes traffic. Telemetry is split between the consoles reading it, so a
// pilot's reports land on any of them in turn. A ledger kept by each console
// would send every sample and frame once per console.
type Ledger interface {
	// Frame claims pilot's next frame of the aircraft near them, unless one
	// was claimed less than interval before now. near is every target in
	// range with the version it would be sent at; the plan names those the
	// cockpit does not already hold at that version, and those it holds that
	// are no longer near, and records near as what it holds.
	Frame(ctx context.Context, pilot string, now time.Time, interval time.Duration, near []Version) (Plan, bool, error)
	// Relayed records that target went to each of pilots on its own, as a
	// relay, and returns the sequence of the frame carrying it to each, in
	// their order. One that could not be recorded has none (zero), the answer
	// is empty where none could, and the first failure is the error.
	Relayed(ctx context.Context, pilots []string, target string) ([]uint64, error)
	// RelayDue claims the relay of pilot's report observed at observed: at
	// most one each interval, whichever console reads it.
	RelayDue(ctx context.Context, pilot string, observed time.Time, interval time.Duration) (bool, error)
}

// Stream is what the publisher reads telemetry from and writes frames to. One
// report is relayed to every cockpit near it, so those frames go out together.
type Stream interface {
	event.Stream
	PublishEach(ctx context.Context, outgoing []event.Addressed) error
}

// Version is a target as a cockpit holds it: an AI aircraft by the time of
// its sample, so a new sample is news; a pilot by nothing (At zero), because
// each of their reports is relayed as it arrives and a frame only introduces
// one the cockpit has never had.
type Version struct {
	ID string
	At int64
}

// Plan is one frame's worth of news for a cockpit.
type Plan struct {
	Seq     uint64
	Send    []string
	Removed []string
}

// PublisherConfig tunes the publisher. Zero values take the defaults.
type PublisherConfig struct {
	Consumer string
	// Interval is the fastest a flight is sent a frame of the AI aircraft
	// near it.
	Interval time.Duration
	// RangeNM and MaxTargets bound what a pilot is sent: nearest first, at
	// most this many.
	RangeNM    float64
	MaxTargets int
	// FarRangeNM is RangeNM for a client that declared
	// wire.CapabilityTrafficFar: it draws only what is near and keeps the
	// rest on TCAS, so it is sent the aircraft it hears as well.
	FarRangeNM float64
	// ParticipantMaxAge drops a pilot whose aircraft has gone quiet.
	ParticipantMaxAge time.Duration
	// RelayInterval is the fastest one pilot's reports are relayed to the
	// others. Telemetry is 5 Hz on the ground, which ATC needs and drawing
	// does not: about 2 Hz draws as well (docs/architecture/traffic.md, "How
	// often: measured"), and relays grow with the square of the pilots. Just
	// under half a second, so a 2 Hz feed passes untouched.
	RelayInterval time.Duration
	// PictureFor is how long one read of every aircraft's state serves this
	// console's reports. An AI aircraft's samples are two seconds ahead of the
	// clock, so a picture this old still shows it on time. Below zero reads it
	// for every report.
	PictureFor time.Duration
	// Destination is where a real pilot filed to, for the tag others see;
	// nil, or "", draws them without one.
	Destination func(ctx context.Context, flightID string) string
	event.Pace
	Now func() time.Time
}

// How far behind its own clock a cockpit draws each kind of target
// (docs/architecture/traffic.md, "Drawing"). An AI aircraft's samples arrive
// ahead of the time they are for, so it is drawn at the present; a real
// pilot's arrive late, so it is drawn in the recent past and smoothed.
const (
	AIRenderDelay          = 0 * time.Millisecond
	ParticipantRenderDelay = 1500 * time.Millisecond
)

const (
	// reportLanes is how many flights' reports are carried at once. Nearly all
	// of the work is waiting on Redis.
	reportLanes = 16
	// reachFor is how long what a flight's client asked for is remembered. A
	// client asks once, when it connects.
	reachFor = 5 * time.Second
)

// Publisher turns telemetry into traffic. A real pilot's report is stored and
// relayed at once to every pilot near them who draws traffic; it is also that
// pilot's cue to be sent a frame of the AI aircraft near them. AI aircraft
// are stored by whoever flies them (PutParticipant under a simulated flight
// ID, at a sample time ahead of the clock), never from their telemetry. It
// decides nothing: it says where everybody is.
type Publisher struct {
	store   Store
	sent    Ledger
	flights Flights
	stream  Stream
	config  PublisherConfig
	log     *slog.Logger
	late    event.Late
	picture picture
	asked   asked
}

// picture is every aircraft's state as this console last read it.
type picture struct {
	mu       sync.Mutex
	at       time.Time
	aircraft []Participant
}

// asked is how far each flight that draws traffic is sent it, as this console
// last read it.
type asked struct {
	mu       sync.Mutex
	byFlight map[string]sentWithin
}

type sentWithin struct {
	rangeNM float64
	at      time.Time
}

func NewPublisher(store Store, sent Ledger, flights Flights, stream Stream, cfg PublisherConfig, log *slog.Logger) (*Publisher, error) {
	if store == nil || sent == nil || flights == nil || stream == nil {
		return nil, fmt.Errorf("traffic: store, ledger, flights and stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("traffic: publisher consumer is required")
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 500 * time.Millisecond
	}
	if cfg.RangeNM <= 0 {
		cfg.RangeNM = 30
	}
	if cfg.FarRangeNM <= 0 {
		// Where a flight on a pilot's channel is let go (hearDespawnNM in
		// internal/fleet): everything flown around a pilot is inside it.
		cfg.FarRangeNM = 85
	}
	if cfg.FarRangeNM < cfg.RangeNM {
		cfg.FarRangeNM = cfg.RangeNM
	}
	if cfg.MaxTargets <= 0 {
		cfg.MaxTargets = 120
	}
	if cfg.ParticipantMaxAge <= 0 {
		cfg.ParticipantMaxAge = 15 * time.Second
	}
	if cfg.RelayInterval <= 0 {
		cfg.RelayInterval = 450 * time.Millisecond
	}
	if cfg.PictureFor == 0 {
		cfg.PictureFor = 250 * time.Millisecond
	}
	cfg.Pace = cfg.Pace.Or(64)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Publisher{store: store, sent: sent, flights: flights, stream: stream, config: cfg, log: log,
		asked: asked{byFlight: map[string]sentWithin{}}}, nil
}

func (p *Publisher) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.TelemetryStream, Group: PublisherGroup,
		Consumer: p.config.Consumer, Pace: p.config.Pace,
	}).FollowByFlight(ctx, p.stream, reportLanes, gateway.ReportedFlight, p.Process)
}

// Process carries the last of one flight's waiting reports. Where the aircraft
// was before that is in no frame. A failure to publish is logged, not returned:
// the next frame supersedes this one, and holding the stream for it would only
// make every pilot's traffic late.
func (p *Publisher) Process(ctx context.Context, deliveries []event.Delivery) error {
	entries := make([]string, 0, len(deliveries))
	var newest gateway.TelemetryReport
	for _, delivery := range deliveries {
		entries = append(entries, delivery.EntryID)
		report, ok := event.Read[gateway.TelemetryReport](delivery.Event, event.TypePluginTelemetry)
		if !ok || report.FlightID == "" || report.State == nil {
			continue
		}
		if newest.FlightID == "" || report.ObservedAt.After(newest.ObservedAt) {
			newest = report
		}
	}
	// An aircraft the console flies is drawn from its trajectory, ahead of the
	// clock, not from its telemetry.
	if newest.FlightID != "" && !flight.Simulated(newest.FlightID) {
		p.carry(ctx, newest)
	}
	if err := p.stream.Ack(ctx, gateway.TelemetryStream, PublisherGroup, entries...); err != nil {
		return err
	}
	now := time.Now()
	p.late.Finished(deliveries, now)
	p.late.Say(now, p.log, "drawn traffic is behind: position reports waited to be sent on")
	return nil
}

// carry stores one pilot's report, relays it to the pilots near them, and sends
// them the frame it is the cue for.
func (p *Publisher) carry(ctx context.Context, report gateway.TelemetryReport) {
	observed := report.ObservedAt
	if observed.IsZero() {
		observed = p.config.Now()
	}
	me := participantFrom(report.FlightID, report.State, observed)
	me.SampledAt = report.SampledAt
	if p.config.Destination != nil {
		me.Destination = p.config.Destination(ctx, report.FlightID)
	}
	if _, err := p.store.PutParticipant(ctx, me); err != nil {
		p.log.Warn("traffic participant not stored", "flight_id", report.FlightID, "error", err)
	}
	pilots, err := p.everyone(ctx)
	if err != nil {
		p.log.Warn("traffic participants not read", "error", err)
	}
	if p.relayDue(ctx, report.FlightID, observed) {
		p.relay(ctx, me, pilots)
	}
	if rangeNM, draws := p.reach(ctx, report.FlightID); draws {
		p.send(ctx, me, pilots, rangeNM)
	}
}

// everyone is every aircraft's state, at most PictureFor old. The picture holds
// the whole fleet, and a pilot on the ground reports five times a second, so a
// read for each report grew with the pilots times the aircraft
// (docs/architecture/traffic.md, "Keeping up").
//
// The lock is held across the read, so that reports arriving together wait for
// one read rather than each making its own.
func (p *Publisher) everyone(ctx context.Context) ([]Participant, error) {
	p.picture.mu.Lock()
	defer p.picture.mu.Unlock()
	now := p.config.Now()
	if age := now.Sub(p.picture.at); age >= 0 && age < p.config.PictureFor {
		return p.picture.aircraft, nil
	}
	aircraft, err := p.store.Participants(ctx, now, p.config.ParticipantMaxAge)
	if err != nil {
		return nil, err
	}
	p.picture.at, p.picture.aircraft = now, aircraft
	return aircraft, nil
}

// reach is whether a flight's client asked for traffic, and how far from it
// the aircraft it is sent may be: farther for a client that draws only the
// near ones itself. Only a client that asked is remembered, so one that has just
// connected is not kept waiting.
func (p *Publisher) reach(ctx context.Context, flightID string) (rangeNM float64, draws bool) {
	now := p.config.Now()
	if known, ok := p.asked.of(flightID, now); ok {
		return known, true
	}
	record, found, err := p.flights.Get(ctx, flightID)
	if err != nil || !found || !record.Can(wire.CapabilityTraffic) {
		return 0, false
	}
	rangeNM = p.config.RangeNM
	if record.Can(wire.CapabilityTrafficFar) {
		rangeNM = p.config.FarRangeNM
	}
	p.asked.keep(flightID, sentWithin{rangeNM: rangeNM, at: now})
	return rangeNM, true
}

func (a *asked) of(flightID string, now time.Time) (float64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	known, ok := a.byFlight[flightID]
	return known.rangeNM, ok && known.current(now)
}

// keep remembers one flight's answer, and lets go of those too old to use.
func (a *asked) keep(flightID string, answer sentWithin) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, known := range a.byFlight {
		if !known.current(answer.at) {
			delete(a.byFlight, id)
		}
	}
	a.byFlight[flightID] = answer
}

func (r *sentWithin) current(now time.Time) bool {
	age := now.Sub(r.at)
	return age >= 0 && age < reachFor
}

// relay sends one real pilot's report, the moment it arrives, to every other
// real pilot within range who draws traffic: a partial frame holding that
// one target.
func (p *Publisher) relay(ctx context.Context, me Participant, pilots []Participant) {
	target := participantTarget(me)
	var cockpits []string
	for _, other := range pilots {
		if other.FlightID == me.FlightID || flight.Simulated(other.FlightID) {
			continue
		}
		d := motion.DistanceNM(me.State.position(), other.State.position())
		if d > p.config.FarRangeNM {
			continue
		}
		if rangeNM, draws := p.reach(ctx, other.FlightID); !draws || d > rangeNM {
			continue
		}
		cockpits = append(cockpits, other.FlightID)
	}
	if len(cockpits) == 0 {
		return
	}
	seqs, err := p.sent.Relayed(ctx, cockpits, target.ID)
	if err != nil {
		// Sent all the same: a frame the next one repeats is better than a
		// pilot left out of the picture.
		p.log.Warn("traffic relay not recorded", "flight_id", me.FlightID, "error", err)
	}
	frames := make([]event.Addressed, 0, len(cockpits))
	for i, cockpit := range cockpits {
		var seq uint64
		if i < len(seqs) {
			seq = seqs[i]
		}
		if frame, ok := p.frame(cockpit, seq, []wire.TrafficAircraft{target}, nil); ok {
			frames = append(frames, frame)
		}
	}
	p.publish(ctx, frames...)
}

// relayDue is whether a pilot's report at observed is relayed: at most one
// each RelayInterval, across every console. A ledger that cannot be read
// relays it: a repeat is better than a pilot frozen in the others' cockpits.
func (p *Publisher) relayDue(ctx context.Context, flightID string, observed time.Time) bool {
	due, err := p.sent.RelayDue(ctx, flightID, observed, p.config.RelayInterval)
	if err != nil {
		p.log.Warn("traffic relay not claimed", "flight_id", flightID, "error", err)
		return true
	}
	return due
}

// send builds and publishes the frame of the AI aircraft near me, and says
// which targets, of either kind, have gone: out of range, or silent. The
// real pilots in range are not in it, because each was relayed as it
// reported, and a repeat would only be an older sample.
func (p *Publisher) send(ctx context.Context, me Participant, pilots []Participant, rangeNM float64) {
	near := p.near(me, pilots, rangeNM)
	versions := make([]Version, 0, len(near))
	byID := make(map[string]wire.TrafficAircraft, len(near))
	for _, t := range near {
		v := Version{ID: t.ID}
		if t.Kind == wire.TrafficKindAI {
			v.At = t.TMs
		}
		versions = append(versions, v)
		byID[t.ID] = t
	}
	plan, due, err := p.sent.Frame(ctx, me.FlightID, p.config.Now(), p.config.Interval, versions)
	if err != nil {
		// The next report, a fifth of a second away, asks again.
		p.log.Warn("traffic frame not claimed", "flight_id", me.FlightID, "error", err)
		return
	}
	if !due {
		return
	}
	targets := make([]wire.TrafficAircraft, 0, len(plan.Send))
	for _, id := range plan.Send {
		targets = append(targets, byID[id])
	}
	removed := append([]string(nil), plan.Removed...)
	sort.Strings(removed)
	if frame, ok := p.frame(me.FlightID, plan.Seq, targets, removed); ok {
		p.publish(ctx, frame)
	}
}

// frame is one frame of traffic on its way to one cockpit.
func (p *Publisher) frame(flightID string, seq uint64, targets []wire.TrafficAircraft, removed []string) (event.Addressed, bool) {
	now := p.config.Now()
	frame := wire.NewTraffic(seq, now.UnixMilli(), targets, removed)
	envelope, err := gateway.NewEgressEnvelope(
		fmt.Sprintf("traffic:%s:%d:%d", flightID, now.UnixMilli(), seq),
		now, flightID, 0, frame)
	if err != nil {
		p.log.Warn("traffic frame not built", "flight_id", flightID, "error", err)
		return event.Addressed{}, false
	}
	return event.Addressed{Stream: gateway.EgressStream(flightID), Event: envelope}, true
}

func (p *Publisher) publish(ctx context.Context, frames ...event.Addressed) {
	if err := p.stream.PublishEach(ctx, frames); err != nil {
		p.log.Warn("traffic frame not sent", "frames", len(frames), "error", err)
	}
}

// near is every aircraft within rangeNM of me, nearest first, at most
// MaxTargets: the other pilots and the AI aircraft. Never me.
func (p *Publisher) near(me Participant, everyone []Participant, rangeNM float64) []wire.TrafficAircraft {
	type candidate struct {
		target wire.TrafficAircraft
		range_ float64
	}
	var candidates []candidate
	for _, other := range everyone {
		if other.FlightID == me.FlightID {
			continue
		}
		d := motion.DistanceNM(me.State.position(), other.State.position())
		if d > rangeNM {
			continue
		}
		t := participantTarget(other)
		if flight.Simulated(other.FlightID) {
			t = aiTarget(other)
		}
		candidates = append(candidates, candidate{t, d})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].range_ != candidates[j].range_ {
			return candidates[i].range_ < candidates[j].range_
		}
		return candidates[i].target.ID < candidates[j].target.ID
	})
	if len(candidates) > p.config.MaxTargets {
		candidates = candidates[:p.config.MaxTargets]
	}
	out := make([]wire.TrafficAircraft, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.target)
	}
	return out
}

// participantFrom is a pilot's drawable state from their own telemetry.
func participantFrom(flightID string, s *wire.TelemetrySnapshot, observed time.Time) Participant {
	or := func(v *float64, fallback float64) float64 {
		if v == nil {
			return fallback
		}
		return *v
	}
	state := State{
		LatDeg: s.LatitudeDeg, LonDeg: s.LongitudeDeg, AltFtMSL: s.AltitudeFtMSL,
		HeadingDeg: s.HeadingTrueDeg, TrackDeg: or(s.TrackDeg, s.HeadingTrueDeg),
		PitchDeg: or(s.PitchDeg, 0), RollDeg: or(s.RollDeg, 0),
		GroundspeedKts: s.GroundspeedKts, VerticalSpeedFPM: s.VerticalSpeedFPM,
		OnGround: s.OnGround,
		Gear:     or(s.Gear, boolRatio(s.OnGround)), Flaps: or(s.Flaps, 0),
		Speedbrake: or(s.Speedbrake, 0), Thrust: or(s.Thrust, 0),
		Lights: wire.LightNav | wire.LightBeacon,
	}
	if s.Lights != nil {
		state.Lights = *s.Lights
	}
	return Participant{
		FlightID: flightID, ModeS: uint32(s.ModeS) & 0xFFFFFF,
		Callsign: s.Callsign, ICAOType: s.ICAOType, Livery: s.Livery,
		State: state, ObservedAt: observed,
	}
}

func boolRatio(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func participantTarget(p Participant) wire.TrafficAircraft {
	t := stateTarget("participant:"+p.FlightID, wire.TrafficKindParticipant, p.DrawnAt(), p.State)
	t.ModeS, t.ICAOType, t.Livery, t.Callsign = p.ModeS, p.ICAOType, p.Livery, p.Callsign
	t.Destination = p.Destination
	t.RenderDelayMs = ParticipantRenderDelay.Milliseconds()
	return t
}

// aiTarget is an AI aircraft as drawn: its newest sample, ahead of the clock.
func aiTarget(p Participant) wire.TrafficAircraft {
	t := stateTarget(p.FlightID, wire.TrafficKindAI, p.ObservedAt, p.State)
	t.ModeS, t.ICAOType, t.Livery, t.Callsign = p.ModeS, p.ICAOType, p.Livery, p.Callsign
	t.Airline = Airline(p.Callsign)
	t.Destination = p.Destination
	t.RenderDelayMs = AIRenderDelay.Milliseconds()
	return t
}

// Airline is the operator designator a callsign starts with, for the model
// a cockpit draws: "JZA" of "JZA450", nothing for a registration.
func Airline(callsign string) string {
	if len(callsign) < 4 {
		return ""
	}
	for i := range 3 {
		if callsign[i] < 'A' || callsign[i] > 'Z' {
			return ""
		}
	}
	if callsign[3] < '0' || callsign[3] > '9' {
		return ""
	}
	return callsign[:3]
}

func stateTarget(id, kind string, at time.Time, s State) wire.TrafficAircraft {
	return wire.TrafficAircraft{
		ID: id, Kind: kind, TMs: at.UnixMilli(),
		LatDeg: s.LatDeg, LonDeg: s.LonDeg, AltFtMSL: s.AltFtMSL,
		HeadingDeg: s.HeadingDeg, PitchDeg: s.PitchDeg, RollDeg: s.RollDeg,
		GroundspeedKts: s.GroundspeedKts, VerticalSpeedFPM: s.VerticalSpeedFPM, TrackDeg: s.TrackDeg,
		OnGround: s.OnGround, Gear: s.Gear, Flaps: s.Flaps, Speedbrake: s.Speedbrake, Thrust: s.Thrust,
		Lights: s.Lights,
	}
}
