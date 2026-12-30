package aipilot

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// PilotsConfig tunes the pilots.
type PilotsConfig struct {
	// Every is how often each pilot looks at whether something is due.
	Every time.Duration
	// Fly is told the elements of every instruction a pilot heard, once it has
	// taken them in: what the aircraft now flies. Optional.
	Fly func(flightID string, elements []contract.Element)
	// Occupancy is who is on each channel. A pilot presses only on a quiet
	// one, and says it is on the air while it speaks
	// (docs/architecture/traffic.md, "The frequency"). Optional: nil presses
	// whenever a call is due.
	Occupancy frequency.Occupancy
	// Hearings is what the cockpits on each channel still owe. With it, a pilot
	// keys up only once everything said on its channel has finished playing for
	// every real pilot tuned there. Optional.
	Hearings frequency.Hearings
	// Listeners answers whether a real pilot owing a hearing can still hear
	// it, so one who disconnects or retunes holds nobody up, and where each
	// pilot's own aircraft is, so a voice out of range holds it up neither.
	// Optional.
	Listeners Listeners
	// Audible reads who is flying now, and answers from that whether a real
	// pilot can hear a flight on a channel (flight.Audible). It is read once
	// for all the pilots with a call due: once each, a busy field's pilots
	// spent the time they should have been speaking reading the same list.
	// Where no real pilot can hear, a pilot keys up as soon as it has decided
	// to: the gap it waits for is for a person listening. Optional: nil is
	// always somebody.
	Audible func(ctx context.Context, now time.Time) func(flightID string, channel contract.FrequencyHz) bool
	// StallAfter is how long a pilot standing still with nothing to do waits
	// before reporting it. Zero is the package's StallAfter.
	StallAfter time.Duration
	// Arrived answers whether a flight has landed and taxied in to its stand.
	// Its pilot then reads back and retunes as told and asks for nothing more:
	// a position may offer pushback to an aircraft on a stand without knowing
	// it has just arrived, and pressing it would fly the flight again.
	// Optional: nil is never.
	Arrived           func(flightID string) bool
	StoppedForTraffic func(flightID string) bool
	// UnableApproach answers whether a flight was last cleared for an approach it
	// cannot fly from where it is. Its pilot says so in place of reading it back.
	// Optional: nil is never.
	UnableApproach func(flightID string) bool
	// Standing is what an aircraft on the ground is doing and what it waits for,
	// false for one in the air or not known. It goes in the warning about an
	// aircraft cleared for takeoff that stands still. Optional: without it there
	// is no such warning.
	Standing func(flightID string) (motion.Standing, bool)
	Now      func() time.Time
}

// Pilots flies the radio of every AI aircraft aboard one cockpit: it keeps
// each pilot's Mind from what the cockpit heard and the menus it was shown,
// asks Decide what to do, and does it once its delay is due. It decides
// nothing itself.
type Pilots struct {
	cockpit *Cockpit
	cfg     PilotsConfig
	log     *slog.Logger

	// acting is held for a whole tick, so that Hold can wait one out. It is
	// always taken before mu.
	acting sync.Mutex
	mu     sync.Mutex
	minds  map[string]*pilotMind
}

// NewPilots is a cockpit and the pilots aboard it. They are built together
// because each calls the other: the pilots press and tune through the cockpit,
// and the cockpit's Heard and Menu hooks, which this sets, are the pilots'.
func NewPilots(own gateway.Ownership, stream event.Stream, aboard CockpitConfig, cfg PilotsConfig,
	log *slog.Logger) (*Pilots, *Cockpit, error) {
	if cfg.Every <= 0 {
		cfg.Every = 250 * time.Millisecond
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.StallAfter <= 0 {
		cfg.StallAfter = StallAfter
	}
	if log == nil {
		log = slog.Default()
	}
	pilots := &Pilots{cfg: cfg, log: log, minds: map[string]*pilotMind{}}
	aboard.Heard, aboard.Menu = pilots.Heard, pilots.Menu
	cockpit, err := NewCockpit(own, stream, aboard, log)
	if err != nil {
		return nil, nil, err
	}
	pilots.cockpit = cockpit
	cockpit.answered, cockpit.left = pilots.answered, pilots.left
	return pilots, cockpit, nil
}

// Run looks at every pilot on the cadence until the context ends.
func (p *Pilots) Run(ctx context.Context) error {
	ticker := time.NewTicker(p.cfg.Every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			p.tick(ctx)
		}
	}
}

type pilotMind struct {
	mind Mind
	// heard is when the last instruction arrived, which a readback's delay
	// runs from; shown when the last menu did, which a call's runs from.
	heard, shown time.Time
	heardID      string
	// window is the channel that may be held for its readback of what it last
	// heard, zero once it has given that back (readback_window.go).
	window contract.FrequencyHz
	// owed is the elements heard and not yet acted on.
	owed []contract.Element
	// due is when the action decided last becomes due; zero for none.
	due    time.Time
	action Action
	// waiting is when the action due first found its channel busy.
	waiting time.Time
	// wanted is when it first did, kept through giving up, so the pilot who
	// has tried longest calls first; gaveUp is that it has given up once;
	// from and airborne are where the aircraft was when it last looked.
	wanted   time.Time
	gaveUp   bool
	from     frequency.Site
	airborne bool
	// readyAt is the first moment the pilot makes a call of its own: a
	// departure's time to call for its clearance
	// (docs/architecture/traffic-flow.md, 2). Zero is at once. Readbacks are
	// never held.
	readyAt time.Time
	// unanswered is the readback last held back for silence, so the warning
	// is logged once rather than every tick.
	unanswered string
	// echoed is the call last held back because the position answered it and
	// asked for it again, so that warning too is logged once.
	echoed string
	// stall is the stall the pilot is in (its reason, position and channel) and
	// stalled since when; reported is the stall last reported, so each is
	// reported once.
	stall    string
	stalled  time.Time
	reported string
	// takeoff is a takeoff clearance heard and not used yet.
	takeoff takeoffClearance
	// asked is when the pilot last asked for the menu of the channel it is
	// on, having none.
	asked time.Time
	// seats is every position's latest menu, by the channel it is on and the
	// seat that offered it: the pilot hears all of them and decides on the one
	// it is tuned to. Two seats can offer menus on one channel, such as a
	// terminal still holding an aircraft and the centre it has flown into.
	// Keeping only the latest would swap them on every position report and
	// restart the pilot's clock each time.
	seats map[contract.FrequencyHz]map[string]SeatMenu
}

// askEvery is how often a pilot with no menu for its channel asks again.
const askEvery = 10 * time.Second

func (p *Pilots) mindOf(flightID string) *pilotMind {
	m, found := p.minds[flightID]
	if !found {
		m = &pilotMind{}
		p.minds[flightID] = m
	}
	return m
}

// ReadyAt holds a pilot's own calls until a moment: a departure calls for its
// clearance against its schedule, not the moment it is aboard.
func (p *Pilots) ReadyAt(flightID string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mindOf(flightID).readyAt = at
}

// heardID names one transmission a pilot heard.
func heardID(flightID string, generation uint64) string {
	return flightID + ":" + strconv.FormatUint(generation, 10)
}

// Heard is the cockpit's Heard hook: a transmission the pilot heard play.
func (p *Pilots) Heard(h Heard) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.mindOf(h.FlightID)
	m.heard, m.heardID = h.At, heardID(h.FlightID, h.Generation)
	m.window = h.FrequencyHz
	m.mind.Heard++
	m.owed = append(m.owed, h.Elements...)
	m.takeoff.hear(h.Elements, h.At)
	for _, element := range h.Elements {
		if element.Kind == contract.ElementContact && element.Frequency != 0 {
			m.mind.Contact = element.Frequency
		}
	}
}

// Menu is the cockpit's Menu hook: a position's menu for the flight.
func (p *Pilots) Menu(flightID string, menu panel.PilotMenu) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.mindOf(flightID)
	if m.seats == nil {
		m.seats = map[contract.FrequencyHz]map[string]SeatMenu{}
	}
	if m.seats[menu.FrequencyHz] == nil {
		m.seats[menu.FrequencyHz] = map[string]SeatMenu{}
	}
	seat := seatOf(menu)
	current, held := m.seats[menu.FrequencyHz][seat]
	if held && current.Menu.Role == menu.Role && current.Menu.Revision > menu.Revision {
		return // an older menu arriving late
	}
	// A position publishes its menu after every turn, a position report
	// included, so most menus repeat the last one. Only one that offers
	// something new restarts the pilot's clock.
	shownAt := current.ShownAt
	if !held || !sameCalls(current.Menu, menu) {
		shownAt = p.cfg.Now()
	}
	m.seats[menu.FrequencyHz][seat] = SeatMenu{Menu: menu, ShownAt: shownAt, Seen: p.cfg.Now()}
}

// Forget drops a flight that left.
func (p *Pilots) Forget(flightID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.minds, flightID)
}

// Hold waits until every pilot has finished what it is doing, and keeps them
// all from doing more until release is called. What a snapshot and the aircraft
// say then agree: no pilot is halfway between deciding to tune or fly something
// and having done it.
func (p *Pilots) Hold() (release func()) {
	p.acting.Lock()
	return p.acting.Unlock
}

func (p *Pilots) tick(ctx context.Context) {
	p.acting.Lock()
	defer p.acting.Unlock()
	aboard := map[string]bool{}
	for _, id := range p.cockpit.attended() {
		aboard[id] = true
	}
	now := p.cfg.Now()
	// Asked before taking p.mu: the position comes from whoever flies the
	// aircraft, under a lock of its own.
	stopped, arrived := map[string]bool{}, map[string]bool{}
	blocked, standing := map[string]bool{}, map[string]motion.Standing{}
	unable := map[string]bool{}
	for id := range aboard {
		blocked[id] = p.cfg.StoppedForTraffic != nil && p.cfg.StoppedForTraffic(id)
		unable[id] = p.cfg.UnableApproach != nil && p.cfg.UnableApproach(id)
		stopped[id] = p.cockpit.Stopped(id, now)
		arrived[id] = p.cfg.Arrived != nil && p.cfg.Arrived(id)
		if p.cfg.Standing != nil {
			if s, onGround := p.cfg.Standing(id); onGround {
				standing[id] = s
			}
		}
	}
	var todo, ready []work
	type flying struct {
		flightID string
		elements []contract.Element
	}
	var flown []flying
	var asking []string
	p.mu.Lock()
	for id := range aboard {
		p.mindOf(id)
	}
	for id, m := range p.minds {
		if !aboard[id] {
			continue
		}
		// What it heard it does once it has taken it in, whether or not the
		// words want a readback.
		weighing := p.cfg.UnableApproach != nil && clearsApproach(m.owed)
		if len(m.owed) > 0 && !now.Before(m.heard.Add(Reaction(m.heardID))) {
			flown = append(flown, flying{flightID: id, elements: m.owed})
			m.owed = nil
		}
		if tuned := p.cockpit.Tuned(id); tuned != m.mind.Tuned {
			m.mind, m.echoed = m.mind.Tuning(tuned), ""
		}
		if seat, held := m.onChannel(m.mind.Tuned); held {
			menu := seat.Menu
			m.mind.Menu, m.shown = &menu, seat.ShownAt
		} else {
			m.mind.Menu = nil
		}
		m.mind.StoppedForTraffic, m.mind.UnableApproach = blocked[id], unable[id]
		if s, onGround := standing[id]; onGround {
			p.watchTakeoff(id, m, now, s, stopped[id])
		} else if p.cfg.Standing != nil {
			m.takeoff = takeoffClearance{}
		}
		// A stand-by answer may outlast the original traffic picture.
		stillWaiting := m.mind.PressedKey == trafficReport && m.mind.Heard > m.mind.PressedHeard &&
			now.Sub(m.mind.PressedAt) >= RepeatMax
		if !blocked[id] || stillWaiting {
			m.mind.TrafficReported = false
		}
		// A pilot restored with a menu from an older console can ask for the new call.
		missingReport := blocked[id] && m.mind.Menu != nil && m.mind.Menu.Role == contract.RoleGround &&
			!slices.ContainsFunc(m.mind.Menu.Items, func(i panel.PilotMenuItem) bool { return i.Key == trafficReport })
		if (m.mind.Menu == nil || m.mind.Menu.FrequencyHz != m.mind.Tuned || missingReport) && now.Sub(m.asked) >= askEvery {
			m.asked = now
			asking = append(asking, id)
		}
		if item, held := Unanswered(m.mind); held {
			if mark := item.Key + ":" + strconv.FormatUint(m.mind.Heard, 10); mark != m.unanswered {
				m.unanswered = mark
				p.log.Warn("ai pilot will not read back into silence: the position still offers a readback it was given",
					"flight_id", id, "key", item.Key, "role", m.mind.Menu.Role, "revision", m.mind.Menu.Revision)
			}
		}
		if item, held := Echoing(m.mind); held {
			if mark := item.Key + ":" + string(m.mind.Menu.Role) + ":" + m.mind.Menu.Station; mark != m.echoed {
				m.echoed = mark
				p.log.Warn("ai pilot will not make a call again: the position answered it and still asks for it",
					"flight_id", id, "key", item.Key, "role", m.mind.Menu.Role, "station", m.mind.Menu.Station,
					"times", m.mind.EchoedBy[seatOf(*m.mind.Menu)]+1, "revision", m.mind.Menu.Revision)
			}
		}
		if again, repeat := Repeat(m.mind, now); repeat {
			m.mind = again
			p.log.Info("ai pilot calls again: nobody answered", "flight_id", id, "key", again.PressedKey,
				"role", again.Menu.Role, "station", again.Menu.Station, "repeat", again.Repeats,
				"waited", now.Sub(again.PressedAt).Round(time.Second))
		}
		action, ok := Decide(m.mind)
		if ok && action.Readback && weighing {
			ok = false // whether it can be flown is known once it has been taken in
		}
		if ok && action.Kind == Press && !action.Readback && now.Before(m.readyAt) {
			ok = false // not yet its time to call
		}
		if ok && action.Kind == Press && !action.Readback && arrived[id] {
			ok = false // its flight is over
		}
		if !ok {
			m.due = time.Time{}
			p.watchStall(id, m, now, stopped[id] && !arrived[id] && !now.Before(m.readyAt))
			continue
		}
		m.stall, m.stalled = "", time.Time{}
		if action.identity() != m.action.identity() {
			m.leaveLine()
		}
		if m.due.IsZero() || action.identity() != m.action.identity() {
			m.action, m.due = action, now.Add(p.delay(id, m, action))
			p.log.Debug("ai pilot decided", "flight_id", id, "action", action.identity(), "due_in", m.due.Sub(now))
		}
		if now.Before(m.due) {
			continue
		}
		w := work{flightID: id, action: action}
		if action.Kind == Press && p.cfg.Occupancy != nil && !action.Item.Datalink {
			// Whether the channel is quiet is asked outside the lock.
			ready = append(ready, w)
			continue
		}
		switch action.Kind {
		case Press:
			m.mind = m.mind.Pressing(action)
			m.mind.PressedAt = now
		case Tune:
			m.mind, m.echoed = m.mind.Tuning(action.Frequency), ""
			m.mind.Contact = 0
		}
		m.due = time.Time{}
		todo = append(todo, w)
	}
	p.mu.Unlock()
	todo = append(todo, p.onAQuietChannel(ctx, now, ready)...)
	for _, f := range flown {
		p.fly(f.flightID, f.elements)
	}
	for _, id := range asking {
		if err := p.cockpit.AskMenu(ctx, id); err != nil {
			p.log.Debug("ai pilot could not ask for a menu", "flight_id", id, "error", err)
		}
	}
	for _, w := range todo {
		p.act(ctx, w.flightID, w.action)
	}
}

// clearsApproach is an instruction with an approach clearance in it.
func clearsApproach(elements []contract.Element) bool {
	return slices.ContainsFunc(elements, func(e contract.Element) bool {
		return e.Kind == contract.ElementClearedApproach || e.Kind == contract.ElementClearedVisual
	})
}

// work is one action due for one pilot.
type work struct {
	flightID string
	action   Action
}

// delay is how long after the situation the action answers the pilot takes.
func (p *Pilots) delay(flightID string, m *pilotMind, action Action) time.Duration {
	now := p.cfg.Now()
	since := func(t time.Time, d time.Duration) time.Duration {
		if t.IsZero() {
			return d
		}
		return max(0, t.Add(d).Sub(now))
	}
	switch {
	case action.Kind == Tune:
		return Retune(flightID + ":" + strconv.FormatUint(uint64(action.Frequency), 10))
	case action.Readback:
		return since(m.heard, Reaction(m.heardID+":"+action.Item.Key))
	}
	revision := uint64(0)
	if m.mind.Menu != nil {
		revision = m.mind.Menu.Revision
	}
	// Timed from the menu that offered the call or the last thing the pilot
	// heard, whichever is later. A position that answers and offers the same
	// calls again does not restart the menu's clock, so timing from the menu
	// alone would repeat the call on the next tick.
	from := m.shown
	if m.heard.After(from) {
		from = m.heard
	}
	return since(from, Dwell(flightID+":"+action.Item.Key+":"+strconv.FormatUint(revision, 10)))
}

func (p *Pilots) act(ctx context.Context, flightID string, action Action) {
	switch action.Kind {
	case Tune:
		p.cockpit.Tune(flightID, action.Frequency)
		p.log.Info("ai pilot tuned", "flight_id", flightID, "frequency_hz", action.Frequency)
	case Press:
		if err := p.cockpit.Press(ctx, flightID, action.Item, action.Role); err != nil {
			p.log.Warn("ai pilot could not press", "flight_id", flightID, "key", action.Item.Key, "error", err)
			return
		}
		p.log.Info("ai pilot pressed", "flight_id", flightID, "key", action.Item.Key, "readback", action.Readback)
	}
}

// identity is what makes two decisions the same one.
func (a *Action) identity() string {
	return string(a.Kind) + "|" + a.Item.Key + "|" + strconv.FormatUint(uint64(a.Frequency), 10)
}

// fly is the aircraft doing what it heard: the code dialled, and the rest
// handed to whatever flies it.
func (p *Pilots) fly(flightID string, elements []contract.Element) {
	for _, element := range elements {
		if element.Squawk != "" {
			p.cockpit.Squawk(flightID, element.Squawk)
		}
	}
	if p.cfg.Fly != nil {
		p.cfg.Fly(flightID, elements)
	}
}

// watchStall reports, once, a pilot standing still on the ground that has had
// nothing to do for PilotsConfig.StallAfter on one position's menu. It presses
// nothing: what the position should have offered is the role's to fix, and a
// guess here would hide the fault. Standing is false for an aircraft that is
// moving, airborne, or not yet due to call, which restarts the clock.
func (p *Pilots) watchStall(id string, m *pilotMind, now time.Time, standing bool) {
	stall, stalled := Stalled(m.mind)
	if !standing || !stalled {
		m.stall, m.stalled = "", time.Time{}
		return
	}
	menu := m.mind.Menu
	// A position republishes its menu after every turn, so the revision is
	// not what restarts the clock: a different stall or another position is.
	key := string(stall) + ":" + string(menu.Role) + ":" + strconv.FormatUint(uint64(menu.FrequencyHz), 10)
	if key != m.stall {
		m.stall, m.stalled = key, now
		return
	}
	mark := key + ":" + strconv.FormatInt(m.stalled.UnixNano(), 10)
	if now.Sub(m.stalled) < p.cfg.StallAfter || mark == m.reported {
		return
	}
	m.reported = mark
	offered := make([]string, 0, len(menu.Items))
	for _, item := range menu.Items {
		offered = append(offered, item.Key)
	}
	p.log.Warn("ai pilot has had nothing to do: the position's menu expects no call, or never answered the last",
		"flight_id", id, "stall", string(stall), "role", menu.Role, "station", menu.Station,
		"frequency_hz", menu.FrequencyHz, "revision", menu.Revision, "offered", offered,
		"for", now.Sub(m.stalled).Round(time.Second))
}
