// Package exploration finds every state one flight can reach by button, and the
// dead ends among them.
//
// With no language model a controller is a deterministic machine over a finite
// alphabet: the calls its menu offers, its own timers, the cockpit's delivery
// results, the coordination other positions send it, the aircraft moving and
// the pilot tuning the next frequency. Run drives the production modules and
// the production runner over every one of those inputs from every state it
// reaches, merging states that differ only in clock time and input identity,
// until no new state appears.
//
// Then it asks the question a scripted scenario cannot: from every state the
// flight can be in, can it still finish? A state that cannot is a dead end, and
// each comes back with the shortest sequence of presses, deadlines and moves
// that reaches it, so it can be written down as a scenario and fixed.
//
// What this proves is bounded by what the console is given. One airport, the
// places the aircraft is moved through, and what an unmodelled position answers
// are the test's; everything the roles decide is theirs.
package exploration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Console is the configuration under exploration.
type Console struct {
	// Modules are the console's roles, for a search on one worker.
	Modules []contract.Module
	// Build makes a set of the console's roles over a set of shared
	// authorities, which lets the search run one per core: every worker gets
	// its own, because a role's ports hold the shared state a step changes.
	// It is used in place of Modules and Shared when it is set.
	Build func(*Shared) []contract.Module
	// Positions are the staffed stations, at most one per role.
	Positions []contract.StationView
	Shared    *Shared
	Telephony contract.Telephony
	Flight    contract.FlightView
	// Tuned is the station the pilot starts on, by ID.
	Tuned string
	// Start is the place the aircraft starts at.
	Start  string
	Places map[string]Place
	// Flags are facts the flight learns from what it is told, which gate where
	// the aircraft may go next: nobody taxis before they are told to.
	Flags []Flag
	// Seed is coordination delivered before the pilot does anything: a flight
	// that arrives at the console from a position outside it.
	Seed []Seeded
	// Prefix is a path flown before the search begins, one event label at a
	// time as a trace prints them (a label matches an event it begins), so
	// the search covers one leg of a flight from the moment the leg before
	// it handed the aircraft on. Each leg is then complete in itself; what
	// it does not cover is every way the leg before could have arrived there.
	Prefix []string
	// Answer is what a position outside the console says to coordination
	// addressed to it. Each reply is a separate branch; the position saying
	// nothing is always one. Handoff offers are answered accepted and refused
	// when this is nil.
	Answer func(contract.CoordinationEffect) []Reply
	// Goal is a state the flight is finished in.
	Goal func(View) bool
	// Prefer picks, among the finished states, the way a leg is flown when
	// nothing goes wrong, so Report.Finish is a shortest path that way: the
	// instruction read back, the aircraft where it was told to be. It changes
	// nothing about what counts as finished or as a dead end.
	Prefer func(View) bool
	// Questions includes the menu's questions among the presses. They are
	// answered on the spot and change little, so leaving them out keeps the
	// space to the procedural calls.
	Questions bool
	// Normal is the console's own pilot (docs/architecture/traffic.md, "The
	// AI pilot"): it presses only the readback and the call the position
	// marks expected, a choice's first option, and tunes any frequency it
	// heard it was to contact. A normal flight that cannot finish is a dead
	// end an AI pilot would stall in.
	Normal bool
	// Failures includes a transmission the pilot did not hear (ok:false) as a
	// branch beside every one they did.
	Failures bool
	// Options is how many of a choice's options are pressed: the role's
	// likeliest ones and its last. Zero presses them all. Which of eight levels
	// a pilot picks changes the level and not whether the flight can finish,
	// and every one of them multiplies everything after it.
	Options int
	// Skip names menu keys the pilot is never explored pressing: calls
	// answered on the spot that change nothing a later state depends on, such
	// as a radio check. Each one is a self-loop that only ages the clock, and
	// left in it multiplies the space by every second it can age.
	Skip []string
	// Squawks has the pilot set the code they were assigned once a position
	// has said "squawk", which is what a transponder check watches for.
	Squawks bool
	// Forget names state fields that only count history, such as how many
	// times the pilot has spoken, and are left out of a state's identity so
	// a flight that has pressed one more button than another is not a new
	// state for that alone. pilotTurns is always forgotten.
	Forget []string
	// Counts names state fields that count something of which only none, one
	// or several decides anything, such as position reports received. They are
	// kept in a state's identity as at most two.
	Counts []string
	// Ending ends the flight's session from every state the search expands,
	// the way an AI flight leaves when the real pilots fly away from it or a
	// pilot presses "new flight", and runs out everything still pending for
	// it: every deadline however far off, every transmission's delivery
	// result (not heard: nobody is there), every outside position's answer.
	// Whatever is said after the end, still pending when the run-out stops,
	// or still holding a runway, a stand, a surface zone, a code or a strip
	// is a Leftover: a controller left waiting on an aircraft that will not
	// call again, or keeping what other aircraft need.
	Ending bool
	// MaxStates bounds the search. Reaching it is a failure: the space was not
	// covered.
	MaxStates int
}

// Place is one position of the aircraft.
type Place struct {
	World contract.WorldView
	Next  []Move
}

// Move is the aircraft going from one place to the next, once every flag it
// needs has been set.
type Move struct {
	To    string
	Needs []string
}

// Flag is a fact the pilot learns from what a position instructed: an
// element of a transmission they heard play (contract/uplink.go), never the
// English it was said in. A flag with no Heard and no ReadBack is learnt from
// anything the position says.
type Flag struct {
	Name    string
	Station string
	// Heard learns it from an element of a transmission from Station.
	Heard func(contract.Element) bool
	// ReadBack learns it when the pilot reads an instruction from Station
	// back, which by its fingerprint is a readback the position accepts.
	ReadBack bool
	// Cancelled is what takes it back once heard, from any position: a go
	// around ends a landing clearance.
	Cancelled func(contract.Element) bool
	// CancelledBy are the calls (menu keys) that take it back when the pilot
	// makes them, whether or not the answer plays: their own "going around"
	// ends their landing.
	CancelledBy []string
}

// carries is whether any of a transmission's elements matches.
func carries(elements []contract.Element, match func(contract.Element) bool) bool {
	for _, element := range elements {
		if match(element) {
			return true
		}
	}
	return false
}

// Seeded is one coordination delivered to a position at the start.
type Seeded struct {
	Station string
	Event   contract.CoordinationEvent
}

// Reply is an unmodelled position's answer to one coordination.
type Reply struct {
	Label string
	Event contract.CoordinationEvent
}

// View is what a goal predicate may read of a state.
type View struct {
	Place  string
	Tuned  string
	Flags  map[string]bool
	Menu   contract.Menu
	States map[string]json.RawMessage
}

type edge struct{ from, to int32 }

// bench is one worker's console: its own roles over its own shared stores.
type bench struct {
	shared  *Shared
	modules map[contract.Role]contract.Module
}

type explorer struct {
	console  Console
	benches  []*bench
	stations map[string]contract.StationView
	byFreq   map[contract.FrequencyHz]string
	byRole   map[contract.Role]string
	report   Report
	// spill holds the search's records; prefix is the path flown to its root.
	spill   *spill
	prefix  []Step
	mu      sync.Mutex
	reached map[string]bool
}

// Run searches every state the console can reach.
func Run(ctx context.Context, console Console) (Report, error) {
	e := &explorer{
		console:  console,
		stations: map[string]contract.StationView{}, byFreq: map[contract.FrequencyHz]string{},
		byRole: map[contract.Role]string{}, reached: map[string]bool{},
	}
	workers := 1
	if console.Build != nil {
		workers = runtime.GOMAXPROCS(0)
		if count, err := strconv.Atoi(os.Getenv("ZOAL_ATC_EXPLORE_WORKERS")); err == nil && count > 0 {
			workers = count
		}
	}
	for i := 0; i < workers; i++ {
		b := &bench{shared: console.Shared, modules: map[contract.Role]contract.Module{}}
		modules := console.Modules
		if console.Build != nil {
			b.shared = NewShared()
			modules = console.Build(b.shared)
		}
		if b.shared == nil {
			b.shared = NewShared()
		}
		for _, module := range modules {
			b.modules[module.Definition().Role] = module
		}
		e.benches = append(e.benches, b)
	}
	if e.console.MaxStates == 0 {
		e.console.MaxStates = 20000
	}
	if os.Getenv("ZOAL_ATC_EXPLORE_EVERY_PRESS") != "" {
		// Every option of every choice and every call the menu offers,
		// radio checks included: the check that leaving them out changed
		// nothing.
		e.console.Options, e.console.Skip = 0, nil
	}
	if os.Getenv("ZOAL_ATC_EXPLORE_ALWAYS_PLAYS") != "" {
		// Every transmission plays: the flight with the cockpit's radio
		// working, which the legs cover with it failing as well.
		e.console.Failures = false
	}
	if bound, err := strconv.Atoi(os.Getenv("ZOAL_ATC_EXPLORE_MAX")); err == nil && bound > 0 {
		// A shorter look, for working out why a space will not close.
		e.console.MaxStates = bound
	}
	for _, station := range console.Positions {
		if _, ok := e.benches[0].modules[station.Role]; !ok {
			return Report{}, fmt.Errorf("exploration: position %s has no %s module", station.ID, station.Role)
		}
		e.stations[station.ID] = station
		e.byFreq[station.FrequencyHz] = station.ID
		e.byRole[station.Role] = station.ID
	}
	if _, ok := console.Places[console.Start]; !ok {
		return Report{}, fmt.Errorf("exploration: start place %q is not a place", console.Start)
	}
	first := e.benches[0]
	first.shared.reset()
	root := &node{
		roles: map[string]memory{}, shared: first.shared.snapshot(),
		place: console.Start, tuned: console.Tuned, flags: map[string]bool{},
		clock:      time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		interested: map[string]bool{},
	}
	for _, seed := range console.Seed {
		next, failure := e.apply(ctx, first, root, Step{Event: "seed " + seed.Event.Kind}, func(n *node, run runFunc) error {
			event := seed.Event
			return run(seed.Station, contract.InputCoordination, func(input *contract.Input) {
				input.Coordination = &event
			})
		})
		if failure != nil {
			return Report{}, fmt.Errorf("exploration: seed: %s", failure.Error)
		}
		next.parent, next.step = nil, Step{}
		root = next
	}
	for _, label := range console.Prefix {
		successors, failures := e.successors(ctx, first, root)
		if len(failures) > 0 {
			return Report{}, fmt.Errorf("exploration: prefix %q: %s", label, failures[0].Error)
		}
		var taken *node
		var offered []string
		for _, next := range successors {
			offered = append(offered, next.step.Event)
			if taken == nil && strings.HasPrefix(next.step.Event, label) {
				taken = next
			}
		}
		if taken == nil {
			return Report{}, fmt.Errorf("exploration: prefix %q is not an event here; the events are %q", label, offered)
		}
		taken.depth = root.depth + 1
		root.release()
		root = taken
	}
	return e.search(ctx, root)
}

func (e *explorer) search(ctx context.Context, root *node) (Report, error) {
	store, err := newSpill()
	if err != nil {
		return Report{}, err
	}
	defer store.close()
	// Before the search, a state's steps are its parents'; from here they are
	// the spill's, after the prefix flown to reach the root.
	e.prefix = trace(root)
	e.spill = store

	// A state is known by a digest of its identity rather than the identity
	// itself, which runs to kilobytes. The digest, its edges and whether it
	// finished are all that is held in memory for each one.
	seen := map[[32]byte]int32{}
	var edges []edge
	var finished []bool
	var dump *os.File
	if path := os.Getenv("ZOAL_ATC_EXPLORE_DUMP"); path != "" {
		dump, _ = os.Create(path)
		defer dump.Close()
	}
	add := func(n *node, parent int) (int, bool) {
		if id, ok := seen[n.digest]; ok {
			return int(id), false
		}
		n.id = store.add(record{
			Parent: int32(parent), Depth: int32(n.depth), Place: n.place, Tuned: n.tuned, Step: n.step,
		})
		seen[n.digest] = int32(n.id)
		finished = append(finished, false)
		if dump != nil && n.id%10 == 0 {
			n.unpack()
			fmt.Fprintf(dump, "%d depth=%d via %q\n%s\n\n", n.id, n.depth, n.step.Event, e.key(n))
			n.pack()
		}
		return n.id, true
	}
	e.identify(root)
	add(root, -1)
	current, err := store.newLevel(root.depth)
	if err != nil {
		return Report{}, err
	}
	current.put(waitingFrom(root))

	// Breadth first, one depth at a time, so the first path to every state
	// is a shortest one. A depth is read back from its file a chunk at a
	// time, each chunk expanded across the workers and merged in order, so
	// the search is the same whatever the number of workers.
	type expansion struct {
		goal          bool
		preferred     bool
		menu, pending []string
		next          []*node
		failures      []Failure
		leftovers     []string
		ended         []Step
	}
	const chunk = 20000
	finishPreferred := false
	// The first state each leftover was found from, breadth first, is a
	// shortest path to it.
	type leftover struct {
		id    int
		ended []Step
		count int
	}
	leftAt := map[string]*leftover{}
	var leftOrder []string
	for depth := root.depth; current.count > 0; depth++ {
		if store.count() > e.console.MaxStates {
			e.report.States = store.count()
			e.report.Crowded = crowdedOn(store)
			return e.report, nil
		}
		if os.Getenv("ZOAL_ATC_EXPLORE_PROGRESS") != "" {
			fmt.Fprintf(os.Stderr, "explore: depth %d, %d states, %d to expand\n", depth, store.count(), current.count)
		}
		store.flush()
		decoder, done, err := current.reader()
		if err != nil {
			return Report{}, err
		}
		deeper, err := store.newLevel(depth + 1)
		if err != nil {
			done()
			return Report{}, err
		}
		for remaining := current.count; remaining > 0; {
			batch := make([]*node, 0, min(chunk, remaining))
			for len(batch) < cap(batch) {
				var w waiting
				if err := decoder.Decode(&w); err != nil {
					done()
					return Report{}, fmt.Errorf("exploration: read waiting state: %w", err)
				}
				batch = append(batch, w.node())
			}
			remaining -= len(batch)

			results := make([]expansion, len(batch))
			var work sync.WaitGroup
			next := make(chan int)
			for _, b := range e.benches {
				work.Add(1)
				go func(b *bench) {
					defer work.Done()
					for i := range next {
						n := batch[i]
						n.unpack()
						var leftovers []string
						var ended []Step
						if e.console.Ending {
							leftovers, ended = e.ending(ctx, b, n)
						}
						if e.console.Goal != nil {
							if view := e.view(ctx, b, n); e.console.Goal(view) {
								preferred := e.console.Prefer == nil || e.console.Prefer(view)
								results[i] = expansion{goal: true, preferred: preferred, leftovers: leftovers, ended: ended}
								continue
							}
						}
						menu, pending := e.describe(ctx, b, n)
						successors, failures := e.successors(ctx, b, n)
						for _, successor := range successors {
							e.identify(successor)
						}
						results[i] = expansion{menu: menu, pending: pending, next: successors, failures: failures,
							leftovers: leftovers, ended: ended}
					}
				}(b)
			}
			for i := range batch {
				next <- i
			}
			close(next)
			work.Wait()

			for i, n := range batch {
				result := results[i]
				for _, what := range result.leftovers {
					if found, ok := leftAt[what]; ok {
						found.count++
						continue
					}
					leftAt[what] = &leftover{id: n.id, ended: result.ended, count: 1}
					leftOrder = append(leftOrder, what)
				}
				if result.goal {
					finished[n.id] = true
					if result.preferred && !finishPreferred {
						// The first to finish the preferred way, breadth first,
						// is a shortest path there.
						store.flush()
						e.report.Finish, finishPreferred = e.traceOf(n.id), true
					}
					continue
				}
				store.summarise(stateSummary{
					ID: int32(n.id), Place: n.place, Tuned: n.tuned,
					Menu: strings.Join(result.menu, ","), Pending: strings.Join(result.pending, ","),
				})
				e.report.Failures = append(e.report.Failures, result.failures...)
				for _, successor := range result.next {
					successor.depth = n.depth + 1
					id, fresh := add(successor, n.id)
					if fresh {
						deeper.put(waitingFrom(successor))
					}
					if id != n.id {
						edges = append(edges, edge{int32(n.id), int32(id)})
					}
				}
			}
		}
		done()
		current = deeper
	}
	store.flush()
	for _, what := range leftOrder {
		found := leftAt[what]
		trace := append(e.traceOf(found.id), found.ended...)
		e.report.Leftovers = append(e.report.Leftovers, Leftover{What: what, Trace: trace, Count: found.count})
	}
	states := store.count()
	e.report.States, e.report.Edges = states, len(edges)
	for _, done := range finished {
		if done {
			e.report.Goals++
		}
	}
	e.report.Complete = true

	// Every state that can still reach a goal, walking the edges backwards.
	// The edges into each state are laid out together, by counting them
	// first, because a map of slices for tens of millions of states is most
	// of a machine's memory.
	start := make([]int32, states+1)
	for _, edge := range edges {
		start[edge.to+1]++
	}
	for i := 1; i <= states; i++ {
		start[i] += start[i-1]
	}
	from := make([]int32, len(edges))
	fill := append([]int32(nil), start[:states]...)
	for _, edge := range edges {
		from[fill[edge.to]] = edge.from
		fill[edge.to]++
	}
	edges, fill = nil, nil
	live := make([]bool, states)
	queue := make([]int32, 0, 1024)
	for id, done := range finished {
		if done {
			live[id] = true
			queue = append(queue, int32(id))
		}
	}
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, parent := range from[start[id]:start[id+1]] {
			if !live[parent] {
				live[parent] = true
				queue = append(queue, parent)
			}
		}
	}
	groups := map[string]*DeadEnd{}
	firstOf := map[string]int{}
	var order []string
	if err := store.eachSummary(func(summary stateSummary) {
		if live[summary.ID] {
			return
		}
		signature := summary.Tuned + " @" + summary.Place + " menu=" + summary.Menu + " pending=" + summary.Pending
		if group, ok := groups[signature]; ok {
			group.Count++
			if int(summary.ID) < firstOf[signature] {
				firstOf[signature] = int(summary.ID)
			}
			return
		}
		groups[signature] = &DeadEnd{
			Signature: signature, Menu: splitList(summary.Menu), Pending: splitList(summary.Pending), Count: 1,
		}
		firstOf[signature] = int(summary.ID)
		order = append(order, signature)
	}); err != nil {
		return Report{}, err
	}
	// The lowest id in a group was found first, breadth first, and its path
	// is a shortest one to that dead end.
	for _, signature := range order {
		groups[signature].Trace = e.traceOf(firstOf[signature])
	}
	sort.SliceStable(order, func(i, j int) bool {
		return len(groups[order[i]].Trace) < len(groups[order[j]].Trace)
	})
	for _, signature := range order {
		e.report.DeadEnds = append(e.report.DeadEnds, *groups[signature])
	}
	for _, station := range e.console.Positions {
		if !e.reached[station.ID] {
			e.report.Unreached = append(e.report.Unreached, station.ID)
		}
	}
	return e.report, nil
}

// traceOf is the path to a recorded state, the prefix flown before the search
// included.
func (e *explorer) traceOf(id int) []Step {
	return append(append([]Step(nil), e.prefix...), e.spill.trace(id)...)
}

// failureTrace is the path to a state being expanded and the step that failed
// from it.
func (e *explorer) failureTrace(n *node, step Step) []Step {
	if e.spill == nil {
		return append(trace(n), step)
	}
	return append(e.traceOf(n.id), step)
}

// crowdedOn is where an incomplete search spent its states, read from its
// records.
func crowdedOn(store *spill) []string {
	count := map[string]int{}
	deepest := map[string]int{}
	_ = store.eachRecord(func(_ int, r record) {
		where := r.Place + " on " + r.Tuned
		count[where]++
		if int(r.Depth) > deepest[where] {
			deepest[where] = int(r.Depth)
		}
	})
	var out []string
	for where, total := range count {
		out = append(out, fmt.Sprintf("%7d states, depth to %3d: %s", total, deepest[where], where))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

func trace(n *node) []Step {
	var steps []Step
	for ; n != nil && n.parent != nil; n = n.parent {
		steps = append(steps, n.step)
	}
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}
	return steps
}

// describe is what the pilot sees and what the console is waiting for.
func (e *explorer) describe(ctx context.Context, b *bench, n *node) ([]string, []string) {
	var menu []string
	if m, ok := e.menu(ctx, b, n); ok {
		for _, item := range presses(m, true, 0) {
			menu = append(menu, item.Key)
		}
	}
	var pending []string
	for _, t := range n.timers {
		pending = append(pending, "timer:"+t.Station+":"+t.Change.Kind)
	}
	for _, a := range n.awaiting {
		pending = append(pending, "awaiting:"+a.Effect.Kind)
	}
	for _, d := range n.deliveries {
		pending = append(pending, "delivery:"+d.Station)
	}
	return menu, pending
}

func (e *explorer) view(ctx context.Context, b *bench, n *node) View {
	menu, _ := e.menu(ctx, b, n)
	states := map[string]json.RawMessage{}
	for station, memory := range n.roles {
		states[station] = memory.Body
	}
	return View{Place: n.place, Tuned: n.tuned, Flags: n.flags, Menu: menu, States: states}
}

var (
	inputID   = regexp.MustCompile(`EV\.[0-9]+`)
	timestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)
)
