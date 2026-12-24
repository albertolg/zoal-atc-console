package ground

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Gates, for an arrival.
//
// In real operations a gate is the airline's or the ramp's to assign, and
// Ground taxis the aircraft to whichever one the pilot says. A pilot in a
// simulator has nobody to ask, so this position does the company's part too:
// a pilot who names a gate is taxied to it, and one who asks for "the gate"
// without naming one is given one, without being asked which. Into CYUL the
// pilot asked twice to "taxi to gate" and had no way to say which, and a pilot
// calling by button has no way to answer "say gate" at all
// (docs/architecture/pilot-menu.md). It used to ask first; on 20 November it
// stopped.
//
// A gate is named only where the aircraft fits it. The field publishes what
// each stand takes (its ICAO width letter, the kinds of aircraft, who uses
// it), the FAA publishes the aircraft's wingspan, and a stand is held for one
// flight in the shared stand authority so two pilots landing a minute apart
// are not sent to the same gate. A stand surveillance shows somebody parked on
// is not offered either.

const (
	// standHoldLife is how long a gate stays held for an aircraft taxiing to
	// it. Long enough to taxi across any field and park; a hold that outlives
	// its use expires on its own.
	standHoldLife = 30 * time.Minute
	// standOccupiedMeters is how close another aircraft on the ground has to
	// be to a stand for the stand to be taken.
	standOccupiedMeters = 40
)

// needs is what an aircraft needs of a stand: the width letter it requires and
// the kind of aircraft a stand's classes call it.
type needs struct {
	letter string
	class  string
	// operation is who would use the stand: an airline callsign wants an
	// airline stand, anybody else a general aviation one.
	operation string
}

func (m *Module) standNeeds(ctx context.Context, input contract.Input) needs {
	var need needs
	designator := strings.TrimSpace(input.World.Ownship.AircraftType)
	engine := ""
	if m.sizes != nil && designator != "" {
		if size, found := m.sizes.AircraftSize(ctx, designator); found {
			need.letter = size.CodeLetter()
			engine = size.Engine
		}
	}
	heavy := false
	if m.wake != nil && designator != "" {
		if category, found := m.wake.WakeCategory(ctx, designator); found {
			heavy = category == contract.WakeHeavy || category == contract.WakeSuper
		}
	}
	switch {
	case heavy:
		need.class = "heavy"
	case engine == "jet":
		need.class = "jets"
	case engine == "turboprop":
		need.class = "turboprops"
	case engine == "piston":
		need.class = "props"
	case engine == "helicopter":
		need.class = "helos"
	}
	need.operation = "general_aviation"
	if m.telephony != nil {
		if prefix := operatorPrefix(input.Flight.Callsign); prefix != "" {
			if _, published := m.telephony.Telephony(prefix); published {
				need.operation = "airline"
			}
		}
	}
	return need
}

// operatorPrefix is the three letters an airline callsign starts with.
func operatorPrefix(callsign string) string {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))
	if len(callsign) < 4 {
		return ""
	}
	for _, char := range callsign[:3] {
		if !unicode.IsLetter(char) {
			return ""
		}
	}
	if !unicode.IsDigit(rune(callsign[3])) {
		return ""
	}
	return callsign[:3]
}

// widthRank orders ICAO code letters; zero is unpublished.
func widthRank(letter string) int {
	letter = strings.ToUpper(strings.TrimSpace(letter))
	if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'F' {
		return 0
	}
	return int(letter[0]-'A') + 1
}

// standUnfit is why a stand does not take this aircraft, or nothing. What the
// field does not publish is not held against a stand: an unpublished width is
// not a small one.
func standUnfit(stand contract.SurfaceNode, need needs) string {
	if have, want := widthRank(stand.Width), widthRank(need.letter); have > 0 && want > 0 && have < want {
		return "too small"
	}
	if len(stand.Classes) > 0 && need.class != "" {
		for _, class := range stand.Classes {
			if strings.EqualFold(class, need.class) {
				return ""
			}
		}
		return "not for your aircraft"
	}
	return ""
}

// standOccupied is another aircraft parked on the stand, as surveillance sees
// it.
func standOccupied(stand contract.SurfaceNode, input contract.Input) bool {
	for _, track := range input.World.Tracks {
		if !track.OnGround {
			continue
		}
		standPosition := stand.Position()
		if standPosition.SurfaceMeters(track.Position()) <= standOccupiedMeters {
			return true
		}
	}
	return false
}

// holdStand takes the stand for this flight. True where it is this flight's,
// or where there is no shared authority to ask.
func (m *Module) holdStand(ctx context.Context, rec *recorder, input contract.Input, stand contract.SurfaceNode) bool {
	if m.stands == nil {
		return true
	}
	_, taken, err := m.stands.Hold(ctx, contract.StandHold{
		Facility: input.Station.Facility, Stand: stand.Name,
		FlightID: input.Flight.ID, Until: input.Since().Add(standHoldLife),
	})
	if err != nil {
		// An authority that cannot be reached is not a gate somebody else has.
		// The aircraft is sent, and the event says the hold was not taken.
		rec.Add(eventStandHeld, standHeld{Stand: stand.Name, Issue: err.Error()})
		return true
	}
	if taken {
		rec.Add(eventStandHeld, standHeld{Stand: stand.Name})
	}
	return taken
}

// standRefusal is why a requested stand cannot be had, or nothing.
func (m *Module) standRefusal(ctx context.Context, rec *recorder, input contract.Input, stand contract.SurfaceNode, need needs) string {
	if why := standUnfit(stand, need); why != "" {
		return why
	}
	if standOccupied(stand, input) {
		return "occupied"
	}
	if !m.holdStand(ctx, rec, input, stand) {
		return "occupied"
	}
	return ""
}

// suggestStand is the gate this position names for an aircraft with none: one
// it fits, used by its kind of operator where the field says so, free in the
// shared authority and on the radar, the smallest that fits and then the
// nearest — and, where reach says how, one the aircraft can be sent to now.
// Only where no gate can be reached now is it the best of those it cannot,
// so the hold for traffic it gets is a wait for the pavement, not for a gate.
func (m *Module) suggestStand(ctx context.Context, rec *recorder, field *diagram, input contract.Input, need needs, except string, reach gateReach) (contract.SurfaceNode, bool) {
	ownship := input.World.Ownship
	type candidate struct {
		node     contract.SurfaceNode
		otherUse bool
		// unknown is a stand that publishes nothing about what it takes. It
		// is not refused, but a stand known to fit comes first.
		unknown   bool
		excess    int
		distanceM float64
	}
	var candidates []candidate
	for _, node := range field.surface.Nodes {
		if node.Kind != contract.SurfaceParking || node.Name == "" {
			continue
		}
		if strings.EqualFold(node.Name, except) || standUnfit(node, need) != "" || standOccupied(node, input) {
			continue
		}
		excess := 0
		if have, want := widthRank(node.Width), widthRank(need.letter); have > 0 && want > 0 {
			excess = have - want
		}
		ownshipPosition := ownship.Position()
		candidates = append(candidates, candidate{
			node:      node,
			unknown:   node.Width == "" && len(node.Classes) == 0,
			otherUse:  node.Operation != "" && node.Operation != need.operation,
			excess:    excess,
			distanceM: ownshipPosition.SurfaceMeters(node.Position()),
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.unknown != b.unknown {
			return !a.unknown
		}
		if a.otherUse != b.otherUse {
			return !a.otherUse
		}
		if a.excess != b.excess {
			return a.excess < b.excess
		}
		return a.distanceM < b.distanceM
	})
	if reach != nil {
		for _, choice := range candidates {
			reachable, taken := reach(choice.node)
			if !reachable {
				continue
			}
			if m.holdStand(ctx, rec, input, choice.node) {
				return choice.node, true
			}
			if len(taken) > 0 && m.zones != nil {
				// The pavement to a gate somebody else holds goes back.
				_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, taken...)
			}
		}
	}
	for _, choice := range candidates {
		if m.holdStand(ctx, rec, input, choice.node) {
			return choice.node, true
		}
	}
	return contract.SurfaceNode{}, false
}

// gateReach is whether a gate this position is choosing can be taxied to now,
// and the pavement it took to find out.
type gateReach func(stand contract.SurfaceNode) (bool, []string)

// reachFrom is gateReach for an aircraft at origin: a route to the gate, no
// traffic on it to hold for, and its pavement not given to anybody else. The
// pavement is taken, as the instruction would take it, because asking whether
// it is free and taking it later is two questions another console can answer
// in between; a flight re-taking pavement it holds is not refused by itself.
//
// Into Ottawa on 29 November ACA252 asked for the gate and was given Gate 28,
// whose lead-in Porter 277 held from a push twelve minutes before: "hold
// position, traffic", naming nowhere, and a minute of the same until the pilot
// named Gate 16 themselves. A gate this position chose is a choice, and it
// chooses one it can send the aircraft to.
func (m *Module) reachFrom(ctx context.Context, field *diagram, input contract.Input, origin contract.SurfaceNode) gateReach {
	return func(stand contract.SurfaceNode) (bool, []string) {
		path, _, routed := field.route(origin.ID, facingOf(input.World.Ownship, origin), []contract.SurfaceNode{stand}, nil)
		if !routed {
			return false, nil
		}
		places := nodeIDs(origin.ID, path)
		if _, traffic := blockingTraffic(field, input, places, input.Since(), m.taxiing(ctx, input)); traffic == trafficHold {
			return false, nil
		}
		if m.zones == nil || len(places) < 2 {
			return true, nil
		}
		// What the aircraft already holds is its own route's, and a trial
		// that is given back must not give that back with it. A flight
		// re-taking its own pavement is granted it as an extension, so
		// "taken" used to name pavement the trial never took, and releasing
		// it released the route the aircraft was taxiing on.
		before := map[string]bool{}
		if held, err := m.zones.Held(ctx, input.Station.Facility, input.Flight.ID); err == nil {
			for _, zone := range held {
				before[zone.Place] = true
			}
		}
		zones := contract.ZonesAlong(input.Station.Facility, input.Flight.ID, "taxi",
			input.Since().Add(routeAuthority), places)
		reservation, err := m.zones.Reserve(ctx, zones)
		if err != nil {
			// Not a refusal: the instruction's own reservation decides.
			return true, nil
		}
		if !reservation.Granted {
			return false, nil
		}
		taken := make([]string, 0, len(zones))
		for _, zone := range zones {
			if !before[zone.Place] {
				taken = append(taken, zone.Place)
			}
		}
		return true, taken
	}
}

// genericParking is a request for a gate, stand or ramp that names none: "taxi
// to the gate", "any gate". One that names somewhere, "the south apron" or
// "gate ninety nine", is not: that is a place, found or asked about.
func genericParking(said string) bool {
	if !inboundDestination(said) {
		return false
	}
	for word := range strings.FieldsSeq(strings.ToLower(said)) {
		word = strings.Trim(word, ".,")
		if parkingFiller[word] || normalizeParking(word) == "" {
			continue
		}
		return false
	}
	return true
}

// parkingFiller is the words a request for a parking place carries without
// naming one.
var parkingFiller = map[string]bool{
	"a": true, "an": true, "any": true, "our": true, "my": true, "to": true, "assigned": true,
	"available": true, "free": true, "open": true, "no": true, "for": true, "us": true,
}

// specificGate is a gate named by its number: "gate 52", "gate B12".
var specificGate = regexp.MustCompile(`\bgate\s+[a-z]?\s*\d`)

// anyGate is the answer to "say gate" from a pilot who has none: Ground is
// waiting for a gate, and the transmission speaks of one without naming it.
func anyGate(state State, input contract.Input) bool {
	pending := state.openTaxiConversation(input.Since())
	if pending == nil || pending.Needed != "gate" || input.Transcript == nil {
		return false
	}
	said := strings.ToLower(input.Transcript.Text)
	return strings.Contains(said, "gate") && !specificGate.MatchString(said)
}
