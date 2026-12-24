package flightreplay

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// A captured flight flown again by somebody else, later.
//
// One recording of one aeroplane is one controllable aircraft on the frequency,
// and everything a console does about a second one — whether Ground taxis two
// aircraft to one runway, whether Tower holds the second until the first is
// gone, whether Departure and Center do anything about two aircraft on one
// route minutes apart — needs a second participant: another client, connected,
// talking, and flying. A copy is that. Same path, same words, the same
// recorded pilot, shifted later by an offset and wearing its own callsign,
// flight, Mode S and connection, so the console sees two aircraft rather than
// one aircraft reported twice.
//
// It is still a recording. The copy flies where the original flew and says
// what the original said, whatever it is told; what it measures is what the
// console says to several aircraft at once, not whether they would have done
// it.

// CopyAs is who a copy is.
type CopyAs struct {
	// Callsign is said in its transcripts and reported in its telemetry.
	Callsign string
	// FlightID is its flight, installation and session.
	FlightID string
	// ModeS is its transponder address. Two aircraft sharing one would be
	// merged by surveillance, correctly.
	ModeS int
	// Offset is how long after the original it does everything.
	Offset time.Duration
	// Speed is how much faster than the original it flies once airborne: 1.12
	// is twelve percent. It flies the same path in less time, so a faster copy
	// behind the original gains on it. Zero or one is the original's speed.
	// On the ground it is the original's speed whatever this says: taxiing is
	// not where an aeroplane is faster.
	Speed float64
	// TaxiSpeed is how much faster it taxis: from first moving on the ground
	// to takeoff, the hold at the runway included. 1.3 is thirty percent
	// faster and 0.75 a quarter slower; zero or one is the original's. A copy
	// that taxis faster than the aircraft in front of it catches it on the
	// taxiway.
	TaxiSpeed float64
}

// Until is the flight up to a moment, and nothing after it: the part of a
// recording worth flying again.
func (f *Flight) Until(cut time.Time) *Flight {
	keep := func(in []event.Envelope) []event.Envelope {
		var out []event.Envelope
		for _, envelope := range in {
			if !envelope.OccurredAt.After(cut) {
				out = append(out, envelope)
			}
		}
		return out
	}
	trimmed := *f
	trimmed.Presence = keep(f.Presence)
	trimmed.Telemetry = keep(f.Telemetry)
	trimmed.Weather = keep(f.Weather)
	trimmed.Transcripts = keep(f.Transcripts)
	trimmed.Deliveries = keep(f.Deliveries)
	trimmed.AsFlown = nil
	for _, said := range f.AsFlown {
		if !said.At.After(cut) {
			trimmed.AsFlown = append(trimmed.AsFlown, said)
		}
	}
	return &trimmed
}

// Copy is this flight flown by another aircraft.
//
// The weather is left out: it is the simulator's real-weather file and belongs
// to the sky rather than to an aeroplane, and the original already carries it.
// So is what was said on the day, which is evidence about the original only.
func (f *Flight) Copy(as CopyAs) (*Flight, error) {
	from := f.FlightID()
	if from == "" {
		return nil, fmt.Errorf("flightreplay: the capture names no flight to copy")
	}
	if as.FlightID == "" || as.FlightID == from || strings.TrimSpace(as.Callsign) == "" {
		return nil, fmt.Errorf("flightreplay: a copy needs its own flight and callsign")
	}
	original := ""
	if f.Plan != nil {
		original = f.Plan.Callsign
	}
	speed, taxi := as.Speed, as.TaxiSpeed
	if speed <= 0 {
		speed = 1
	}
	if taxi <= 0 {
		taxi = 1
	}
	taxiing, airborne := phases(f)
	r := rewrite{
		from: from, to: as.FlightID, offset: as.Offset,
		speed: speed, taxi: taxi, taxiing: taxiing, airborne: airborne, rate: 1,
		tag: "~" + strings.ToLower(as.Callsign), callsign: as.Callsign, modeS: as.ModeS,
		said: callsignPattern(original),
	}
	copied := &Flight{Dir: f.Dir}
	var err error
	if copied.Presence, err = r.envelopes(f.Presence); err != nil {
		return nil, err
	}
	if copied.Telemetry, err = r.envelopes(f.Telemetry); err != nil {
		return nil, err
	}
	if copied.Transcripts, err = r.envelopes(f.Transcripts); err != nil {
		return nil, err
	}
	if copied.Deliveries, err = r.envelopes(f.Deliveries); err != nil {
		return nil, err
	}
	if f.Plan != nil {
		plan := *f.Plan
		plan.Callsign = as.Callsign
		copied.Plan = &plan
	}
	return copied, nil
}

// callsignPattern matches a callsign the way the transcriber writes it: "AC21",
// "AC 21", "AC-21". Nothing for a flight that filed none.
func callsignPattern(callsign string) *regexp.Regexp {
	callsign = strings.TrimSpace(callsign)
	split := regexp.MustCompile(`^([A-Za-z]+)(\d+)$`).FindStringSubmatch(callsign)
	if split == nil {
		return nil
	}
	return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(split[1]) + `[\s-]?` + regexp.QuoteMeta(split[2]) + `\b`)
}

// rewrite is one copy's identity applied to an envelope.
type rewrite struct {
	from, to string
	offset   time.Duration
	// speed compresses everything after airborne, the moment the original
	// first left the ground, and taxi everything from taxiing, when it first
	// moved on the ground, to then.
	speed, taxi       float64
	taxiing, airborne time.Time
	// rate is the factor the speeds in the envelope being rewritten scale by:
	// the taxi factor on the ground, the airborne one in the air.
	rate float64
	// tag makes every event and turn identifier the copy's own: the console
	// deduplicates on them, and a copy reusing the original's would be
	// discarded as a redelivery of something already handled.
	tag      string
	callsign string
	modeS    int
	said     *regexp.Regexp
}

// identifiers are the payload fields that name one event, turn or connection.
var identifiers = map[string]bool{
	"id": true, "turn_id": true, "connection_id": true,
	"correlation_id": true, "causation_id": true,
}

func (r *rewrite) envelopes(in []event.Envelope) ([]event.Envelope, error) {
	out := make([]event.Envelope, 0, len(in))
	for _, envelope := range in {
		copied, err := r.envelope(envelope)
		if err != nil {
			return nil, err
		}
		out = append(out, copied)
	}
	return out, nil
}

func (r *rewrite) envelope(in event.Envelope) (event.Envelope, error) {
	r.rate = r.rateAt(in.OccurredAt)
	out := in
	out.ID = r.identifier(in.ID)
	out.CorrelationID = r.identifier(in.CorrelationID)
	out.CausationID = r.identifier(in.CausationID)
	out.OccurredAt = r.when(in.OccurredAt)
	if in.FlightID == r.from {
		out.FlightID = r.to
	}
	if len(in.Payload) == 0 {
		return out, nil
	}
	var payload any
	if err := json.Unmarshal(in.Payload, &payload); err != nil {
		return event.Envelope{}, fmt.Errorf("flightreplay: copy %s: %w", in.ID, err)
	}
	body, err := json.Marshal(r.value("", payload))
	if err != nil {
		return event.Envelope{}, fmt.Errorf("flightreplay: copy %s: %w", in.ID, err)
	}
	out.Payload = body
	return out, nil
}

func (r *rewrite) identifier(id string) string {
	if id == "" {
		return ""
	}
	return id + r.tag
}

// value rewrites one decoded JSON value, knowing the key it sits under.
func (r *rewrite) value(key string, in any) any {
	switch typed := in.(type) {
	case map[string]any:
		for k, v := range typed {
			typed[k] = r.value(k, v)
		}
		return typed
	case []any:
		for i, v := range typed {
			typed[i] = r.value(key, v)
		}
		return typed
	case string:
		switch {
		case typed == r.from:
			return r.to
		case identifiers[key]:
			return r.identifier(typed)
		case key == "callsign":
			return r.callsign
		case key == "text" && r.said != nil:
			return r.said.ReplaceAllString(typed, r.callsign)
		}
		if at, err := time.Parse(time.RFC3339Nano, typed); err == nil {
			return r.when(at).Format(time.RFC3339Nano)
		}
		return typed
	case float64:
		if key == "mode_s" && r.modeS != 0 {
			return float64(r.modeS)
		}
		if r.rate != 1 && speeds[key] {
			// Faster along the same path is faster in every rate it reports.
			return typed * r.rate
		}
		return typed
	default:
		return in
	}
}

// speeds are the reported rates a faster copy reports faster.
var speeds = map[string]bool{
	"groundspeed_kts": true, "indicated_airspeed_kts": true, "true_airspeed_kts": true,
	"vertical_speed_fpm": true,
}

// when is the copy's moment for the original's: later by the offset, the taxi
// compressed by the taxi speed and everything after takeoff by the airborne one.
func (r *rewrite) when(at time.Time) time.Time {
	if r.taxiing.IsZero() || !at.After(r.taxiing) {
		return at.Add(r.offset)
	}
	if r.airborne.IsZero() || !at.After(r.airborne) {
		return r.taxiing.Add(time.Duration(float64(at.Sub(r.taxiing)) / r.taxi)).Add(r.offset)
	}
	takeoff := r.taxiing.Add(time.Duration(float64(r.airborne.Sub(r.taxiing)) / r.taxi))
	return takeoff.Add(time.Duration(float64(at.Sub(r.airborne)) / r.speed)).Add(r.offset)
}

// rateAt is how much faster the copy is going at one of the original's moments.
func (r *rewrite) rateAt(at time.Time) float64 {
	switch {
	case !r.airborne.IsZero() && at.After(r.airborne):
		return r.speed
	case !r.taxiing.IsZero() && at.After(r.taxiing):
		return r.taxi
	}
	return 1
}

// taxiMovingKts is a groundspeed that is taxiing rather than standing.
const taxiMovingKts = 3

// phases is when the original taxied out of the gate area, and when it first
// left the ground.
//
// The taxi is what a taxi speed changes, and pushback is not taxi. Scaling from
// the first movement stretched the engine start of a slow copy and shrank a
// fast one's, so a copy behind overtook the one ahead before either had left the
// apron they share, and the queue a faster taxi was meant to close never formed.
func phases(f *Flight) (taxiing, airborne time.Time) {
	track := fixes(f)
	apron := gateArea(track)
	for _, fix := range track {
		if !fix.OnGround {
			airborne = fix.At
			break
		}
		if taxiing.IsZero() && fix.GroundspeedKts > taxiMovingKts && !apron(fix) {
			taxiing = fix.At
		}
	}
	if taxiing.IsZero() {
		// It never taxied before leaving the ground, or never left it: the
		// whole flight before takeoff stays as it was.
		taxiing = airborne
	}
	return taxiing, airborne
}
