package flightreplay

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Flight is one captured journey, ready to be put back in.
type Flight struct {
	// Dir is where it was loaded from, for messages that have to say which.
	Dir string
	// Presence is the aircraft connecting and disconnecting.
	Presence []event.Envelope
	// Telemetry is where the aeroplane was and what it was tuned to,
	// downsampled to the ticks where something a controller reacts to changed.
	//
	// Whole envelopes, exactly as they were published. The fencing epoch, the
	// connection and the console that held it are in there and are not this
	// package's to invent: a replay that rebuilt a telemetry frame from chosen
	// fields would be publishing something the aircraft never sent.
	Telemetry []event.Envelope
	// Weather is the simulator's own real-weather file at departure, enroute
	// and arrival.
	Weather []event.Envelope
	// Transcripts is every stt.completed: the words, the per-word confidence
	// and the radio fact captured when the pilot keyed up.
	Transcripts []event.Envelope
	// Deliveries is the aircraft acknowledging what was transmitted to it.
	Deliveries []event.Envelope
	// AsFlown is what was actually said that day. Evidence, never an
	// expectation: asserting it would enshrine whatever went wrong that day.
	AsFlown []Said
	// Plan is the route the pilot filed, as it stood on the day.
	//
	// It is in the capture rather than fetched. SimBrief is the one outbound
	// call this console makes, and a replay reaching for a plan would be asking
	// a live service about a flight that is over — and getting, at best, a
	// different answer than the one the controllers actually worked from.
	Plan *contract.FlightPlan
}

// Ownship is the aeroplane's own state out of a telemetry envelope, for the
// replay's own reporting rather than for anything it publishes.
type Ownship struct {
	State   map[string]any   `json:"state"`
	Traffic []map[string]any `json:"traffic"`
}

// Reported decodes one telemetry envelope's ownship state.
func Reported(envelope event.Envelope) (Ownship, bool) {
	var payload struct {
		State map[string]any `json:"state"`
	}
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil || payload.State == nil {
		return Ownship{}, false
	}
	ownship := Ownship{State: payload.State}
	if traffic, ok := payload.State["traffic"].([]any); ok {
		for _, entry := range traffic {
			if seen, ok := entry.(map[string]any); ok {
				ownship.Traffic = append(ownship.Traffic, seen)
			}
		}
	}
	return ownship, true
}

// Said is one line of the radio record as it happened.
type Said struct {
	At      time.Time `json:"at"`
	Speaker string    `json:"speaker,omitempty"`
	Text    string    `json:"text"`
}

// FlightID is the flight every record in this capture belongs to.
func (f *Flight) FlightID() string {
	for _, envelope := range f.Presence {
		if envelope.FlightID != "" {
			return envelope.FlightID
		}
	}
	for _, envelope := range f.Transcripts {
		if envelope.FlightID != "" {
			return envelope.FlightID
		}
	}
	for _, envelope := range f.Telemetry {
		if envelope.FlightID != "" {
			return envelope.FlightID
		}
	}
	return ""
}

// Started is the first moment anything was recorded, which the replay's
// simulated clock begins at.
func (f *Flight) Started() time.Time {
	first := time.Time{}
	consider := func(at time.Time) {
		if at.IsZero() {
			return
		}
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	for _, e := range f.Presence {
		consider(e.OccurredAt)
	}
	for _, e := range f.Telemetry {
		consider(e.OccurredAt)
	}
	for _, e := range f.Transcripts {
		consider(e.OccurredAt)
	}
	return first
}

// Ended is the last.
func (f *Flight) Ended() time.Time {
	last := time.Time{}
	consider := func(at time.Time) {
		if at.After(last) {
			last = at
		}
	}
	for _, e := range f.Presence {
		consider(e.OccurredAt)
	}
	for _, e := range f.Telemetry {
		consider(e.OccurredAt)
	}
	for _, e := range f.Transcripts {
		consider(e.OccurredAt)
	}
	return last
}

// Load reads a captured flight out of a fixture directory that holds one.
func Load(dir string) (*Flight, error) {
	flights, err := LoadAll(dir)
	if err != nil {
		return nil, err
	}
	if len(flights) > 1 {
		ids := make([]string, len(flights))
		for i, flight := range flights {
			ids[i] = flight.FlightID()
		}
		return nil, fmt.Errorf("flightreplay: %s holds %d flights, not one: %s", dir, len(flights), strings.Join(ids, ", "))
	}
	return flights[0], nil
}

// LoadAll reads every flight in a fixture directory, the first to appear
// first.
//
// Usually one. A session's directory is named for the second it began and the
// first six characters of its flight, and those are "ai:tt:" for every aircraft
// the console flies, so the ones that started in one second were recorded
// together: six into and out of Toronto on 26 November. Read as one flight,
// ACA112 on final was given another's plan and called Envoy thirty-six ten.
func LoadAll(dir string) ([]*Flight, error) {
	whole, err := load(dir)
	if err != nil {
		return nil, err
	}
	plans, err := filedPlans(dir)
	if err != nil {
		return nil, err
	}
	flights := whole.split()
	for _, flight := range flights {
		flight.Plan = plans[flight.FlightID()]
		if flight.Plan == nil && len(flights) == 1 {
			// A plan written before it named its flight.
			flight.Plan = plans[""]
		}
	}
	if len(flights) == 0 {
		return nil, fmt.Errorf("flightreplay: %s holds no flight to replay", dir)
	}
	return flights, nil
}

func load(dir string) (*Flight, error) {
	flight := &Flight{Dir: dir}
	var err error
	if flight.Presence, err = envelopes(dir, "presence.jsonl.gz"); err != nil {
		return nil, err
	}
	if flight.Weather, err = envelopes(dir, "weather.jsonl.gz"); err != nil {
		return nil, err
	}
	if flight.Transcripts, err = envelopes(dir, "transcripts.jsonl.gz"); err != nil {
		return nil, err
	}
	if flight.Deliveries, err = envelopes(dir, "delivery-results.jsonl.gz"); err != nil {
		return nil, err
	}
	if flight.Telemetry, err = envelopes(dir, "telemetry.jsonl.gz"); err != nil {
		return nil, err
	}
	if err = records(dir, "as-flown.jsonl.gz", &flight.AsFlown); err != nil {
		return nil, err
	}
	reported, err := fieldWeather(dir, flight.Started())
	if err != nil {
		return nil, err
	}
	flight.Weather = append(flight.Weather, reported...)
	if len(flight.Transcripts) == 0 || len(flight.Telemetry) == 0 {
		return nil, fmt.Errorf("flightreplay: %s holds no flight to replay", dir)
	}
	// Whatever order the files are in, the replay needs time order.
	byTime(flight.Telemetry)
	byTime(flight.Presence)
	byTime(flight.Weather)
	byTime(flight.Transcripts)
	byTime(flight.Deliveries)
	sort.SliceStable(flight.AsFlown, func(i, j int) bool {
		return flight.AsFlown[i].At.Before(flight.AsFlown[j].At)
	})
	return flight, nil
}

// split is the flights in a recording, each with its own telemetry, words and
// presence. The weather belongs to the sky, and goes with the first.
func (f *Flight) split() []*Flight {
	var out []*Flight
	byID := map[string]*Flight{}
	each := func(envelopes []event.Envelope, add func(*Flight, event.Envelope)) {
		for _, envelope := range envelopes {
			owner := byID[envelope.FlightID]
			if owner == nil {
				owner = &Flight{Dir: f.Dir}
				byID[envelope.FlightID] = owner
				out = append(out, owner)
			}
			add(owner, envelope)
		}
	}
	each(f.Telemetry, func(to *Flight, e event.Envelope) { to.Telemetry = append(to.Telemetry, e) })
	each(f.Presence, func(to *Flight, e event.Envelope) { to.Presence = append(to.Presence, e) })
	each(f.Transcripts, func(to *Flight, e event.Envelope) { to.Transcripts = append(to.Transcripts, e) })
	each(f.Deliveries, func(to *Flight, e event.Envelope) { to.Deliveries = append(to.Deliveries, e) })
	flown := out[:0]
	for _, flight := range out {
		if len(flight.Telemetry) == 0 {
			continue
		}
		// A console recording keeps every tick the aircraft sent; a replay
		// needs only the ones a controller would react to.
		flight.Telemetry = thin(flight.Telemetry)
		flown = append(flown, flight)
	}
	if len(flown) > 0 {
		flown[0].Weather, flown[0].AsFlown = f.Weather, f.AsFlown
	}
	return flown
}

// filedPlans reads the plans out of the capture, by the flight that filed each.
// A recording writes one; a directory several flights share may be given the
// others by hand, as flight-plan.<anything>.json.
func filedPlans(dir string) (map[string]*contract.FlightPlan, error) {
	plans := map[string]*contract.FlightPlan{}
	for _, pattern := range []string{"flight-plan.json.gz", "flight-plan.json", "flight-plan.*.json"} {
		paths, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			flightID, plan, err := filedPlan(path)
			if err != nil {
				return nil, err
			}
			if plans[flightID] == nil {
				plans[flightID] = plan
			}
		}
	}
	return plans, nil
}

// filedPlan reads one plan, in the shape a controller sees, and the flight it
// names.
//
// The stored record carries the fixes' coordinates as well; those are dropped
// here for the same reason `contract.FlightPlan` does not carry them. A
// controller is given where the flight is going and how high, not a navigation
// database it has no business holding.
func filedPlan(path string) (string, *contract.FlightPlan, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", nil, fmt.Errorf("flightreplay: open %s: %w", path, err)
	}
	defer file.Close()
	var unzip io.Reader = file
	if strings.HasSuffix(path, ".gz") {
		zipped, err := gzip.NewReader(file)
		if err != nil {
			return "", nil, fmt.Errorf("flightreplay: read %s: %w", path, err)
		}
		defer zipped.Close()
		unzip = zipped
	}

	var stored struct {
		FlightID     string  `json:"flight_id"`
		Callsign     string  `json:"callsign"`
		Origin       string  `json:"origin"`
		Destination  string  `json:"destination"`
		CruiseAltFt  float64 `json:"cruise_alt_ft"`
		AircraftICAO string  `json:"aircraft_icao"`
		Route        string  `json:"route"`
		Fixes        []struct {
			Ident  string  `json:"ident"`
			LatDeg float64 `json:"lat_deg"`
			LonDeg float64 `json:"lon_deg"`
		} `json:"fixes"`
		DepartureRunway string `json:"departure_runway"`
		ArrivalRunway   string `json:"arrival_runway"`
	}
	if err := json.NewDecoder(unzip).Decode(&stored); err != nil {
		return "", nil, fmt.Errorf("flightreplay: decode %s: %w", path, err)
	}
	plan := &contract.FlightPlan{
		Callsign: stored.Callsign, Origin: stored.Origin,
		Destination: stored.Destination, CruiseAltitudeFt: stored.CruiseAltFt,
		AircraftICAO: stored.AircraftICAO, Route: stored.Route,
		DepartureRunway: stored.DepartureRunway, ArrivalRunway: stored.ArrivalRunway,
	}
	for _, fix := range stored.Fixes {
		plan.Fixes = append(plan.Fixes, contract.Fix{Ident: fix.Ident, LatitudeDeg: fix.LatDeg, LongitudeDeg: fix.LonDeg})
	}
	return stored.FlightID, plan, nil
}

func byTime(envelopes []event.Envelope) {
	sort.SliceStable(envelopes, func(i, j int) bool {
		return envelopes[i].OccurredAt.Before(envelopes[j].OccurredAt)
	})
}

// envelopes reads one stream of a capture: the single gzipped file the capture
// script writes, or the one file per console a recording writes. Two consoles
// can both write an entry one of them failed to acknowledge, so an envelope
// seen twice is kept once.
func envelopes(dir, name string) ([]event.Envelope, error) {
	base := strings.TrimSuffix(name, ".jsonl.gz")
	var paths []string
	for _, pattern := range []string{base + ".jsonl.gz", base + ".jsonl", base + ".*.jsonl", base + ".*.jsonl.gz"} {
		matched, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, err
		}
		paths = append(paths, matched...)
	}
	var out []event.Envelope
	seen := map[string]bool{}
	for _, path := range paths {
		var read []event.Envelope
		if err := records(filepath.Dir(path), filepath.Base(path), &read); err != nil {
			return nil, err
		}
		for _, envelope := range read {
			if envelope.ID != "" && seen[envelope.ID] {
				continue
			}
			seen[envelope.ID] = true
			out = append(out, envelope)
		}
	}
	return out, nil
}

// thin keeps the telemetry a controller reacts to: a tick where the radio, the
// transponder, the airport or on-ground changed, one every twenty metres the
// aircraft moved — a runway crossing takes seconds and has to be seen — and
// never more than five seconds apart. A recording keeps every tick, several a
// second, and replaying all of them spends the replay on world changes nobody
// acts on.
func thin(ticks []event.Envelope) []event.Envelope {
	byTime(ticks)
	var kept []event.Envelope
	var lastKey string
	var lastAt time.Time
	var lastLat, lastLon float64
	for _, tick := range ticks {
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.Unmarshal(tick.Payload, &body)
		var key strings.Builder
		for _, field := range []string{"com1_freq_mhz", "com2_freq_mhz", "active_com",
			"on_ground", "airport_id", "squawk_code", "traffic_status"} {
			key.WriteString(fmt.Sprint(body.State[field]) + "|")
		}
		lat, _ := body.State["latitude_deg"].(float64)
		lon, _ := body.State["longitude_deg"].(float64)
		// Distance matters on the ground, where a runway crossing takes a few
		// seconds. In the air twenty metres is a tenth of a second, and keeping
		// a tick for it kept nearly all nine thousand of a recorded flight: a
		// replay that spent forty minutes draining world changes nobody acted
		// on. Aloft the five-second floor and the state changes are enough.
		moved := 0.0
		if onGround, _ := body.State["on_ground"].(bool); onGround && len(kept) > 0 {
			moved = math.Hypot((lat-lastLat)*111320, (lon-lastLon)*111320*math.Cos(lat*math.Pi/180))
		}
		if len(kept) == 0 || key.String() != lastKey || moved >= 20 || tick.OccurredAt.Sub(lastAt) >= 5*time.Second {
			kept = append(kept, tick)
			lastKey, lastAt, lastLat, lastLon = key.String(), tick.OccurredAt, lat, lon
		}
	}
	return kept
}

// records decodes a JSONL file, gzipped or not, into a slice.
//
// A missing file is not an error: a capture may hold no weather, or no
// acknowledgements, and a replay of what it does hold is still a replay.
func records[T any](dir, name string, into *[]T) error {
	path := filepath.Join(dir, name)
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("flightreplay: open %s: %w", path, err)
	}
	defer file.Close()

	var source io.Reader = file
	if strings.HasSuffix(path, ".gz") {
		unzip, err := gzip.NewReader(file)
		if err != nil {
			return fmt.Errorf("flightreplay: read %s: %w", path, err)
		}
		defer unzip.Close()
		source = unzip
	}

	decoder := json.NewDecoder(source)
	for {
		var record T
		switch err := decoder.Decode(&record); {
		case err == io.EOF:
			return nil
		case errors.Is(err, io.ErrUnexpectedEOF):
			// The last line of a recording a console was stopped in the middle
			// of writing. Everything before it is whole.
			return nil
		case err != nil:
			return fmt.Errorf("flightreplay: decode %s: %w", path, err)
		}
		*into = append(*into, record)
	}
}
