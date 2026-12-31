package aipilot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Listeners is every flight by ID (flight.Flights).
type Listeners interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

// Claims is a name held by the first to claim it (redis.ClaimStore).
type Claims interface {
	Claim(ctx context.Context, name, holder string) (bool, error)
	Unclaim(ctx context.Context, name string) error
}

// FlightList is every flight on record (flight.Flights).
type FlightList interface {
	List(ctx context.Context) ([]flight.Record, error)
}

// CockpitConfig tunes the cockpit.
type CockpitConfig struct {
	// Consumer names this console in consumer groups and events.
	Consumer string
	// TelemetryEvery is how often an AI flight reports where it is. Two seconds
	// by default: controllers throttle world changes per flight anyway, and
	// drawing does not go through this stream.
	TelemetryEvery time.Duration
	// LeaseRenew is how often every lease this cockpit holds is renewed.
	LeaseRenew time.Duration
	// Heard is told each transmission an aircraft heard, after the time it
	// takes to say it. Optional.
	Heard func(Heard)
	// Menu is told each menu a position offers an aircraft, as the cockpit's
	// pilot_menu frame carries it. Optional.
	Menu func(flightID string, menu panel.PilotMenu)
	Now  func() time.Time
	// Ends is who ends the session of a flight first, so one end is published
	// for each, whichever console notices. Optional: without it every Leave
	// publishes and nothing is swept.
	Ends Claims
	// Flights is every flight the console knows, read to find the AI flights
	// whose console died holding them. Optional, with Ends.
	Flights FlightList
	// SweepEvery is how often Flights is read for them.
	SweepEvery time.Duration
	// AbandonedAfter is how long an AI flight with no lease must also have been
	// silent before its session is ended. Requiring both means one failed lease
	// read ends nobody.
	AbandonedAfter time.Duration
	// Kept is whether an AI flight's state is kept for the fleet to fly on;
	// the sweep leaves such a flight to it. Optional.
	Kept func(ctx context.Context, flightID string) (bool, error)
	// KeepOnStop leaves every aircraft aboard when Run's context ends: the
	// fleet hands them over itself (Drop), after saving where they are.
	// Without it they leave, and their sessions end.
	KeepOnStop bool
	// Ended is told every session this cockpit ended, and why. Optional.
	Ended func(ctx context.Context, flightID, reason string)
	// Sleep waits out the saying of a transmission; tests replace it.
	Sleep func(context.Context, time.Duration) error
	// Announce says a call to the real pilots on the aircraft's channel before
	// it is made (transmission.Calls.Announce), so no controller answers a call
	// the pilots listening have not heard. Optional: without it a call is made
	// the moment it is pressed.
	Announce func(ctx context.Context, flightID, id string, channel contract.FrequencyHz, said string) (Announcement, error)
	// Hearings is who on the channel still owes something said there
	// (frequency.Hearings). With it, the aircraft acts on what it was told,
	// and makes a call it announced, only once every real pilot listening
	// has heard it. Optional.
	Hearings frequency.Hearings
	// Listeners answers whether a real pilot a hearing waits on is still
	// there to hear it: one who disconnects or retunes is waited on no
	// longer. Optional: without it only the hearing's lapse ends the wait.
	Listeners Listeners
}

// Cockpit hosts the AI flights this console holds the leases of.
type Cockpit struct {
	own    gateway.Ownership
	stream event.Stream
	cfg    CockpitConfig
	log    *slog.Logger
	// answered is told that the menu just taken off the radio is the
	// position's answer to the aircraft having heard a generation, and left
	// that an aircraft's session has ended. Both are the pilots' (NewPilots).
	answered func(ctx context.Context, flightID string, generation uint64)
	left     func(ctx context.Context, flightID string)

	mu       sync.Mutex
	flights  map[string]*boarded
	boarding map[string]bool
	// lost is each aircraft whose lease lapsed or was taken, until whoever
	// flies it has seen what it was left as (Still) and drops it.
	lost map[string]*boarded
}

// NewCockpit is a cockpit with no aircraft yet.
func NewCockpit(own gateway.Ownership, stream event.Stream, cfg CockpitConfig, log *slog.Logger) (*Cockpit, error) {
	if own == nil || stream == nil {
		return nil, errors.New("aipilot: a cockpit needs ownership and a stream")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, errors.New("aipilot: a cockpit needs a consumer name")
	}
	if cfg.TelemetryEvery <= 0 {
		cfg.TelemetryEvery = 2 * time.Second
	}
	if cfg.LeaseRenew <= 0 {
		cfg.LeaseRenew = 5 * time.Second
	}
	if cfg.SweepEvery <= 0 {
		cfg.SweepEvery = 15 * time.Second
	}
	if cfg.AbandonedAfter <= 0 {
		cfg.AbandonedAfter = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Cockpit{own: own, stream: stream, cfg: cfg, log: log,
		flights: map[string]*boarded{}, boarding: map[string]bool{}, lost: map[string]*boarded{}}, nil
}

// Run renews every lease the cockpit holds until the context ends, and lets a
// flight go whose lease another console has taken, so two consoles never fly
// one aircraft.
//
// The sweep for abandoned flights runs beside the renewals, never between
// them. It reads every flight and asks Redis about each one that has ended,
// and on 30 December 2026, with 467 aircraft aboard and the machine slowed
// for twenty seconds, every lease lapsed at once without one renewal failing:
// none had been tried (docs/architecture/traffic.md, "The fleet moves between
// consoles").
func (c *Cockpit) Run(ctx context.Context) error {
	swept := make(chan struct{})
	go func() {
		defer close(swept)
		c.sweepUntil(ctx)
	}()
	ticker := time.NewTicker(c.cfg.LeaseRenew)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			<-swept
			if !c.cfg.KeepOnStop {
				c.landAll(context.WithoutCancel(ctx))
			}
			return nil
		case <-ticker.C:
			c.renew(ctx)
		}
	}
}

// sweepUntil sweeps every SweepEvery until the context ends. A sweep that has
// not finished by the next one is given up: what it did not reach is found
// again.
func (c *Cockpit) sweepUntil(ctx context.Context) {
	ticker := time.NewTicker(c.cfg.SweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweeping, cancel := context.WithTimeout(ctx, c.cfg.SweepEvery)
			c.sweep(sweeping)
			cancel()
		}
	}
}

// Aircraft is what an AI flight is.
type Aircraft struct {
	// FlightID is the flight the console works; IDPrefix marks it as flown here.
	FlightID string
	Callsign string
	ICAOType string
	ModeS    uint32
	// Unattended is an aircraft parked with no crew aboard. It reports where it
	// stands, for the ones around it, and nothing else: its radio is off, no pilot
	// works it, and it is reported less often.
	Unattended bool `json:",omitempty"`
}

// unattendedEvery is how many times rarer an unattended aircraft's reports are.
// Six seconds at the usual two: surveillance and the cockpits that draw it wait
// fifteen before they take an aircraft for gone, so one report may be lost.
const unattendedEvery = 3

// IDPrefix begins the flight ID of every aircraft this console flies.
const IDPrefix = flight.SimulatedPrefix

// Simulated is whether a flight ID is one this console flies.
func Simulated(flightID string) bool { return flight.Simulated(flightID) }

// Position is where the aircraft is at a moment, as its telemetry reports it.
// The cockpit fills identity (callsign, type, Mode S); the source fills the
// rest, radios and transponder included.
type Position func(now time.Time) wire.TelemetrySnapshot

// ReasonConsoleStopping is why every flight a stopping console flies leaves.
const ReasonConsoleStopping = "console_stopping"

type boarded struct {
	aircraft Aircraft
	position Position
	// tuned is the radio, which the pilot sets; it starts where the
	// position source put it.
	tuned   atomic.Uint64
	request atomic.Uint64
	// squawk is the transponder code, which the pilot sets; zero leaves the
	// position source's.
	squawk atomic.Int64
	// calls names each call this aircraft announces.
	calls atomic.Uint64
	lease gateway.Lease
	// regained is the lease claimed back after lease lapsed (Still), zero
	// where none was. The cockpit's mu guards it.
	regained gateway.Lease
	identity gateway.Identity
	session  string
	// opened is when the flight connected, which names its session's end.
	opened time.Time
	stop   context.CancelFunc
	done   chan struct{}
	// flying is the aircraft's own context, which ends when it leaves: a
	// call still waiting for the frequency is never made after that.
	flying context.Context
}

// Board takes an aircraft on: its lease, its hello, and from then on its
// telemetry and its radio, until Leave or the context ends.
func (c *Cockpit) Board(ctx context.Context, aircraft Aircraft, position Position) error {
	return c.board(ctx, aircraft, position, nil)
}

// Resume takes on an aircraft another console was flying, with its radios where
// that console's pilot had set them. They are set before the first report,
// because one frame on the starting channel would look to every frequency gate
// like a pilot who had retuned.
//
// left reads what that console left, and answers its radios. It is called once
// the lease is held, because the last console saves the aircraft and only then
// lets the lease go: anything read earlier may be older. Its error leaves the
// aircraft unboarded.
func (c *Cockpit) Resume(ctx context.Context, aircraft Aircraft, position Position, left func(context.Context) (Radio, error)) error {
	return c.board(ctx, aircraft, position, left)
}

func (c *Cockpit) board(ctx context.Context, aircraft Aircraft, position Position, left func(context.Context) (Radio, error)) error {
	if !Simulated(aircraft.FlightID) {
		return fmt.Errorf("aipilot: %q is not a flight this console flies (want prefix %q)", aircraft.FlightID, IDPrefix)
	}
	if position == nil {
		return errors.New("aipilot: an aircraft needs a position")
	}
	c.mu.Lock()
	_, already := c.flights[aircraft.FlightID]
	if already || c.boarding[aircraft.FlightID] {
		c.mu.Unlock()
		return nil
	}
	c.boarding[aircraft.FlightID] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.boarding, aircraft.FlightID)
		c.mu.Unlock()
	}()
	lease, err := c.own.Claim(ctx, aircraft.FlightID)
	if err != nil {
		return err
	}
	var radio Radio
	if left != nil {
		if radio, err = left(ctx); err != nil {
			_ = c.own.Release(ctx, lease)
			return err
		}
	}
	now := c.cfg.Now()
	identity := gateway.Identity{
		FlightID: aircraft.FlightID, ConnectionID: aircraft.FlightID + "#" + strconv.FormatUint(lease.Epoch, 10),
		Epoch: lease.Epoch, Console: lease.Console,
	}
	b := &boarded{aircraft: aircraft, position: position, lease: lease, identity: identity, opened: now,
		session: aircraft.FlightID + "@" + strconv.FormatInt(now.UnixMilli(), 10), done: make(chan struct{})}
	b.tuned.Store(uint64(math.Round(position(now).COM1FreqMHz * 1e6)))
	if radio.Tuned != 0 {
		b.tuned.Store(uint64(radio.Tuned))
	}
	b.squawk.Store(int64(radio.Squawk))
	connected := gateway.Connected{Identity: identity, Language: string(contract.LanguageEnglish), At: now}
	if !aircraft.Unattended {
		// It takes a clearance by datalink where a field gives one.
		connected.Capabilities = []string{wire.CapabilityDatalink}
	}
	if err := c.publish(ctx, gateway.PresenceStream, event.TypePluginConnected,
		identity.ConnectionID+":connected", now, aircraft.FlightID, connected); err != nil {
		_ = c.own.Release(ctx, lease)
		return err
	}
	if !aircraft.Unattended {
		if err := c.stream.EnsureGroup(ctx, gateway.EgressStream(aircraft.FlightID), gateway.EgressGroup); err != nil {
			_ = c.own.Release(ctx, lease)
			return err
		}
	}
	flying, stop := context.WithCancel(context.WithoutCancel(ctx))
	b.stop, b.flying = stop, flying
	c.mu.Lock()
	c.flights[aircraft.FlightID] = b
	delete(c.lost, aircraft.FlightID)
	c.mu.Unlock()
	go c.fly(flying, b)
	c.log.Info("ai aircraft boarded", "flight_id", aircraft.FlightID, "callsign", aircraft.Callsign, "epoch", lease.Epoch)
	return nil
}

// Leave ends a flight: the session ends for every position, and the lease goes
// back.
//
// The session ends first. A disconnect alone looks like a real pilot's redial,
// which every position keeps a pilot through, so clearances and reserved taxi
// routes would stay held for an aircraft that is not coming back.
func (c *Cockpit) Leave(ctx context.Context, flightID, reason string) error {
	return c.leave(ctx, flightID, reason, true)
}

// Drop lets an aircraft go without ending its flight: the fleet is handing it
// to another console, which flies it on under the same flight ID, and every
// position keeps working it through the disconnect as it would a real
// pilot's redial. The lease goes back at once so the next console need not
// wait for it to lapse.
func (c *Cockpit) Drop(ctx context.Context, flightID, reason string) error {
	return c.leave(ctx, flightID, reason, false)
}

// Still stops the radio and the reports of the aircraft named, all at once,
// and waits until each has stopped: from then on nothing more is heard or said
// aboard, and what its pilot knows is final. It answers the ones no other
// console has flown since this one held their leases, whose state here is
// therefore the newest there is. They stay aboard, or lost, until Drop.
//
// A lease that lapsed proves nothing by itself: usually this console was too
// slow to renew it and nobody took it. Every claim counts the flight's epoch
// up, so claiming it again and getting the very next epoch shows that nobody
// held it in between. The lease is then held until Drop.
func (c *Cockpit) Still(ctx context.Context, flightIDs []string) map[string]bool {
	still := map[string]*boarded{}
	c.mu.Lock()
	for _, id := range flightIDs {
		b := c.flights[id]
		if b == nil {
			b = c.lost[id]
		}
		if b != nil {
			still[id] = b
			b.stop()
		}
	}
	c.mu.Unlock()
	newest := map[string]bool{}
	if len(still) == 0 {
		return newest
	}
	leases := make([]gateway.Lease, 0, len(still))
	for id, b := range still {
		<-b.done
		newest[id] = true
		leases = append(leases, b.lease)
	}
	lapsed, err := c.own.Renew(ctx, leases...)
	if err != nil {
		c.log.Warn("ai leases not confirmed", "flights", len(leases), "error", err)
		return map[string]bool{}
	}
	for _, old := range lapsed {
		delete(newest, old.FlightID)
		lease, err := c.own.Claim(ctx, old.FlightID)
		if err != nil {
			if !errors.Is(err, gateway.ErrFlightOwned) {
				c.log.Warn("ai lease not claimed back", "flight_id", old.FlightID, "error", err)
			}
			continue
		}
		c.mu.Lock()
		still[old.FlightID].regained = lease
		c.mu.Unlock()
		if lease.Epoch == old.Epoch+1 {
			newest[old.FlightID] = true
		}
	}
	return newest
}

func (c *Cockpit) leave(ctx context.Context, flightID, reason string, end bool) error {
	c.mu.Lock()
	b, found := c.flights[flightID]
	gone, wasLost := c.lost[flightID]
	delete(c.flights, flightID)
	delete(c.lost, flightID)
	c.mu.Unlock()
	if !found {
		if wasLost {
			return c.release(ctx, gone)
		}
		return nil
	}
	b.stop()
	<-b.done
	var err error
	if end {
		if c.left != nil {
			c.left(ctx, flightID)
		}
		err = c.endSession(ctx, flightID, b.opened, reason)
	}
	now := c.cfg.Now()
	if gone := c.publish(ctx, gateway.PresenceStream, event.TypePluginDisconnected,
		b.identity.ConnectionID+":disconnected", now, flightID, gateway.Disconnected{
			Identity: b.identity, Reason: reason, At: now,
		}); err == nil {
		err = gone
	}
	if released := c.release(ctx, b); err == nil {
		err = released
	}
	c.log.Info("ai aircraft left", "flight_id", flightID, "reason", reason, "ended", end)
	return err
}

// release gives back the lease an aircraft is held by now. One another console
// took is not this one's to release, and stays.
func (c *Cockpit) release(ctx context.Context, b *boarded) error {
	c.mu.Lock()
	lease := b.lease
	if b.regained.Epoch != 0 {
		lease = b.regained
	}
	c.mu.Unlock()
	return c.own.Release(ctx, lease)
}

// endSession publishes the end of one flight session, once.
//
// The session is named by when the flight connected, so the cockpit that left
// and a console sweeping up after one that died name the same end, and a
// flight ID flown again later the same day ends again. A claim makes it once
// rather than once per console noticing; one whose publication fails is given
// back, so the sweep tries again.
func (c *Cockpit) endSession(ctx context.Context, flightID string, opened time.Time, reason string) error {
	id := flightID + ":session-ended:" + strconv.FormatInt(opened.UnixMilli(), 10)
	if c.cfg.Ends != nil {
		won, err := c.cfg.Ends.Claim(ctx, id, c.cfg.Consumer)
		if err != nil {
			return err
		}
		if !won {
			return nil
		}
	}
	at := c.cfg.Now()
	envelope, err := event.New(id, event.TypeFlightSessionEnded, at, flight.SessionEnded{
		FlightID: flightID, Reason: "ai_" + reason, At: at,
	})
	if err == nil {
		envelope.FlightID, envelope.CorrelationID = flightID, id
		_, err = c.stream.Publish(ctx, flight.SessionEndedStream, envelope)
	}
	if err != nil {
		if c.cfg.Ends != nil {
			_ = c.cfg.Ends.Unclaim(context.WithoutCancel(ctx), id)
		}
		return err
	}
	if c.cfg.Ended != nil {
		c.cfg.Ended(ctx, flightID, reason)
	}
	return nil
}

// Aboard is the flights this cockpit holds now.
func (c *Cockpit) Aboard() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.flights))
	for id := range c.flights {
		out = append(out, id)
	}
	return out
}

// attended is the ones of them with a crew.
func (c *Cockpit) attended() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.flights))
	for id, b := range c.flights {
		if !b.aircraft.Unattended {
			out = append(out, id)
		}
	}
	return out
}

func (c *Cockpit) renew(ctx context.Context) {
	c.mu.Lock()
	leases := make([]gateway.Lease, 0, len(c.flights))
	for _, b := range c.flights {
		leases = append(leases, b.lease)
	}
	c.mu.Unlock()
	if len(leases) == 0 {
		return
	}
	renewCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	lost, err := c.own.Renew(renewCtx, leases...)
	if err != nil {
		c.log.Warn("ai lease renewal failed", "flights", len(leases), "error", err)
		return
	}
	for _, lease := range lost {
		c.mu.Lock()
		b, found := c.flights[lease.FlightID]
		if found && b.lease.Epoch == lease.Epoch {
			delete(c.flights, lease.FlightID)
			c.lost[lease.FlightID] = b
		} else {
			found = false
		}
		c.mu.Unlock()
		if found {
			// Not waited for: the aircraft's loop takes a moment to finish, and
			// waiting for each of many in turn could hold the other leases'
			// renewal past their expiry.
			b.stop()
			c.log.Warn("ai lease lost", "flight_id", lease.FlightID)
		}
	}
}

func (c *Cockpit) landAll(ctx context.Context) {
	for _, id := range c.Aboard() {
		if err := c.Leave(ctx, id, ReasonConsoleStopping); err != nil {
			c.log.Warn("ai aircraft could not leave", "flight_id", id, "error", err)
		}
	}
}

// fly is one aircraft's loop: its telemetry on the cadence, and its radio.
func (c *Cockpit) fly(ctx context.Context, b *boarded) {
	defer close(b.done)
	var radio sync.WaitGroup
	every := c.cfg.TelemetryEvery
	if b.aircraft.Unattended {
		every *= unattendedEvery
	} else {
		radio.Go(func() { c.listen(ctx, b) })
	}
	c.report(ctx, b)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			radio.Wait()
			return
		case <-ticker.C:
			c.report(ctx, b)
		}
	}
}

func (c *Cockpit) report(ctx context.Context, b *boarded) {
	now := c.cfg.Now()
	state := b.position(now)
	state.Callsign, state.ICAOType, state.ModeS = b.aircraft.Callsign, b.aircraft.ICAOType, int(b.aircraft.ModeS)
	if tuned := b.tuned.Load(); tuned != 0 {
		state.COM1FreqMHz, state.ActiveCOM = float64(tuned)/1e6, 1
	}
	if code := b.squawk.Load(); code != 0 {
		state.TransponderCode = int(code)
	}
	err := c.publish(ctx, gateway.TelemetryStream, event.TypePluginTelemetry,
		b.identity.ConnectionID+":telemetry-"+strconv.FormatInt(now.UnixMilli(), 10), now, b.aircraft.FlightID,
		gateway.TelemetryReport{Identity: b.identity, SessionID: b.session, ObservedAt: now, State: &state})
	if err != nil && ctx.Err() == nil {
		c.log.Warn("ai telemetry not published", "flight_id", b.aircraft.FlightID, "error", err)
	}
}

// stoppedKts is the groundspeed under which an aircraft is standing still.
const stoppedKts = 1.0

// Stopped is whether an aircraft is standing still on the ground, as its
// telemetry reports it now.
func (c *Cockpit) Stopped(flightID string, now time.Time) bool {
	b, found := c.aboard(flightID)
	if !found || b.position == nil {
		return false
	}
	s := b.position(now)
	return s.OnGround && s.GroundspeedKts < stoppedKts
}

// airborne is whether an aircraft is flying, as its telemetry reports it now.
func (c *Cockpit) airborne(flightID string, now time.Time) bool {
	b, found := c.aboard(flightID)
	if !found || b.position == nil {
		return false
	}
	snapshot := b.position(now)
	return !snapshot.OnGround
}

func (c *Cockpit) aboard(flightID string) (*boarded, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, found := c.flights[flightID]
	return b, found
}

// aboardOrLost is aboard, and an aircraft whose lease was lost too, until it is
// dropped: its radios are still set and read, so what is saved of it is what
// its pilot last did.
func (c *Cockpit) aboardOrLost(flightID string) (*boarded, bool) {
	if b, found := c.aboard(flightID); found {
		return b, true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, found := c.lost[flightID]
	return b, found
}

func (c *Cockpit) publish(ctx context.Context, stream string, eventType event.Type, id string, at time.Time, flightID string, payload any) error {
	envelope, err := event.New(id, eventType, at, payload)
	if err != nil {
		return err
	}
	envelope.FlightID = flightID
	_, err = c.stream.Publish(ctx, stream, envelope)
	return err
}
