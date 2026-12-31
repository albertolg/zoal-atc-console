package exploration

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// key is a state's identity: everything that decides what happens next, with
// clock times measured from the state's own clock and input identities
// numbered in the order they appear.
func (e *explorer) key(n *node) string {
	type timerKey struct {
		Station, Kind, ID string
		Due               string
		Armed             uint64
	}
	type roleKey struct {
		Body   any
		Behind uint64
	}
	roles := map[string]roleKey{}
	for station, memory := range n.roles {
		var body any
		_ = json.Unmarshal(memory.Body, &body)
		behind := uint64(0)
		if n.turns > memory.Worked {
			behind = min(n.turns-memory.Worked, 3)
		}
		roles[station] = roleKey{Body: e.forget(ordinals(relative(body, n.clock), n.turns)), Behind: behind}
	}
	var timers []timerKey
	for _, t := range n.timers {
		armed := uint64(0)
		if n.turns > t.Change.ArmedAtTurn {
			armed = min(n.turns-t.Change.ArmedAtTurn, 3)
		}
		timers = append(timers, timerKey{
			Station: t.Station, Kind: t.Change.Kind, ID: t.Change.ID,
			Due: span(t.Change.Deadline.Sub(n.clock)), Armed: armed,
		})
	}
	sort.Slice(timers, func(i, j int) bool {
		if timers[i].Due != timers[j].Due {
			return timers[i].Due < timers[j].Due
		}
		return timers[i].Station+timers[i].Kind < timers[j].Station+timers[j].Kind
	})
	var awaitingKeys []string
	for _, a := range n.awaiting {
		awaitingKeys = append(awaitingKeys, a.From+">"+a.Effect.Kind+">"+a.Effect.Offer)
	}
	// Of the conversation, what a role can act on is the last thing each
	// position said, which is what "say again" repeats.
	var record sharedData
	_ = json.Unmarshal(n.shared, &record)
	lastSaid := map[contract.Role]string{}
	for _, exchange := range record.Exchanges {
		if strings.TrimSpace(exchange.Controller) != "" {
			lastSaid[exchange.By] = exchange.Controller
		}
	}
	record.Exchanges = nil
	reduced, _ := json.Marshal(record)
	var shared any
	_ = json.Unmarshal(reduced, &shared)
	shared = map[string]any{"store": shared, "lastSaid": lastSaid}
	body, _ := json.Marshal(struct {
		Roles      map[string]roleKey
		Shared     any
		Place      string
		Tuned      string
		Timers     []timerKey
		Deliveries []delivery
		Awaiting   []string
		Flags      []string
		Interested []string
		Idle       int
	}{roles, relative(shared, n.clock), n.place, n.tuned, timers, n.deliveries,
		awaitingKeys, sortedKeys(n.flags), sortedKeys(n.interested), n.idle})
	numbered := map[string]string{}
	return inputID.ReplaceAllStringFunc(string(body), func(id string) string {
		if renamed, ok := numbered[id]; ok {
			return renamed
		}
		renamed := "id" + strconv.Itoa(len(numbered))
		numbered[id] = renamed
		return renamed
	})
}

// relative rewrites every timestamp in a decoded JSON value as its distance
// from now.
func relative(value any, now time.Time) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if since, ok := item.(string); ok && fineWindows[key] != 0 {
				if at, err := time.Parse(time.RFC3339Nano, since); err == nil && at.Year() >= 2000 {
					out[key] = "@due " + strconv.FormatBool(now.Sub(at) >= fineWindows[key])
					continue
				}
			}
			out[key] = relative(item, now)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = relative(item, now)
		}
		return out
	case string:
		if !timestamp.MatchString(v) {
			return v
		}
		at, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return v
		}
		if at.IsZero() || at.Year() < 2000 {
			return "@zero"
		}
		return "@" + span(at.Sub(now))
	default:
		return v
	}
}

// windows are the spans a policy here compares a time with: the readback
// windows, the handoff and release answers, the reminders and holds, the void
// time and the longest horizons. Two states whose clocks differ by less than
// the gap between two of them, on the same side of every one, behave alike.
var windows = []time.Duration{
	20 * time.Second, 30 * time.Second, 45 * time.Second, 90 * time.Second,
	2 * time.Minute, 3 * time.Minute, 5 * time.Minute, 8 * time.Minute,
	10 * time.Minute, 15 * time.Minute,
}

// fineWindows are times only one policy compares, with one window of its own. Kept out of
// windows, they do not divide every other time a state holds.
var fineWindows = map[string]time.Duration{
	"wayRefusedAt": time.Minute, "wayAskedAt": 15 * time.Second, // tower/way_beyond.go
	"wayWantedSince":     90 * time.Second,                                 // tower: wayAwaited
	"approachReadBackAt": time.Minute,                                      // approach: unableAfter
	"triedAt":            time.Minute, "alertUnplayedAt": 30 * time.Second, // approach: triedAgainAfter, alertedAgainAfter
	"standHeldAt": 10 * time.Minute, "standLostAt": 15 * time.Second, // ground/gate_kept.go: standRenewal, gateLookAgain
}

// span is a duration as a state tells it apart: which of the policy windows it
// falls inside, and "beyond" past the longest.
//
// This is the exploration's abstraction of time, and it is what makes the
// space finite. A policy that compared at a grain finer than these windows,
// or waited longer than the last of them, would be merged across its
// threshold, and adding the window here is how to stop that.
func span(d time.Duration) string {
	sign := "+"
	if d < 0 {
		sign, d = "-", -d
	}
	for _, window := range windows {
		if d < window {
			return sign + "<" + window.String()
		}
	}
	return sign + "beyond"
}

// turnFields are the state fields that hold one of the pilot's turn
// ordinals. What a role decides from one is how far behind the current turn
// it is, so it is kept as that, and "three or more" is as far back as any
// policy here looks.
var turnFields = map[string]bool{
	"issuedAtTurn": true, "ordinal": true, "armed_at_turn": true, "turns_captured": true,
	"turns": true, // tower.Standing
}

func ordinals(value any, turns uint64) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if number, ok := item.(float64); ok && turnFields[key] {
				behind := float64(turns) - number
				if behind > 3 {
					behind = 3
				}
				v[key] = "turn-" + strconv.FormatFloat(behind, 'f', 0, 64)
				continue
			}
			v[key] = ordinals(item, turns)
		}
		return v
	case []any:
		for i, item := range v {
			v[i] = ordinals(item, turns)
		}
		return v
	default:
		return v
	}
}

// forget removes the fields that only count history.
func (e *explorer) forget(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if key == "pilotTurns" || contains(e.console.Forget, key) {
				delete(v, key)
				continue
			}
			if number, ok := item.(float64); ok && contains(e.console.Counts, key) {
				v[key] = min(number, 2)
				continue
			}
			v[key] = e.forget(item)
		}
		return v
	case []any:
		for i, item := range v {
			v[i] = e.forget(item)
		}
		return v
	default:
		return v
	}
}
