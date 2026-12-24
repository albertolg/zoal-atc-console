package flightreplay

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

// Settle is how long the replay waits for a turn to finish before moving on.
//
// A transcript that reaches a controller costs a model call, sometimes several,
// and the answering task is allowed to reason for tens of seconds. The replay
// does not guess at that: it watches the record and moves on when nothing has
// been added for a while, which is what "the frequency went quiet" means.
type Settle struct {
	// Quiet is how long the record must stop growing before the flight moves
	// on.
	Quiet time.Duration
	// Longest bounds one turn however busy it is, so a provider that has
	// stopped answering ends the wait rather than the replay.
	Longest time.Duration
	// Poll is how often the record is looked at.
	Poll time.Duration
}

func (s *Settle) withDefaults() Settle {
	out := *s
	if out.Quiet <= 0 {
		out.Quiet = 3 * time.Second
	}
	if out.Longest <= 0 {
		out.Longest = 90 * time.Second
	}
	if out.Poll <= 0 {
		out.Poll = 250 * time.Millisecond
	}
	return out
}

// Line is one thing said on the radio during a replay.
type Line struct {
	At      time.Time
	Speaker string
	Text    string
	// Delivered is whether the aircraft acknowledged it. A line the pilot never
	// received is worth showing as such: "nobody told me" and "they told me and
	// I missed it" are different failures.
	Delivered bool
	IsPilot   bool
	// Where the aeroplane was when it was said, from the nearest telemetry the
	// replay had published by then.
	AltitudeFt float64
	OnGround   bool
	Tuned      float64
	Airport    string
}

// Report is what one replay produced.
type Report struct {
	Lines []Line
	// Spoken and Heard count what the facility said and what reached the
	// aircraft.
	Spoken, Heard int
	// Turns is how many of the pilot's transmissions were put in.
	Turns int
	// Acknowledged is how many transmissions the replay's aircraft took in. It
	// should equal Spoken: a gap means the facility said something the
	// aeroplane never got, which is a finding rather than a detail.
	Acknowledged int
	// Retunes are the recorded frequency changes the replay moved onto the
	// frequency its own controllers named.
	Retunes []Retune
	// Took is wall-clock, which is not the flight's own duration.
	Took time.Duration
	// Cycle is the navdata the replay ran against, so a report says which
	// published data produced it.
	Cycle string
}

// Play puts the whole flight back in and returns what was said.
func (c *Console) Play(ctx context.Context, flight *Flight, settle Settle) (*Report, error) {
	reports, err := c.PlayAll(ctx, []*Flight{flight}, settle)
	if err != nil {
		return nil, err
	}
	return reports[0], nil
}

// PlayAll puts several flights in at once, on one timeline, and returns what
// was said to each, in the order the flights were given.
//
// One console and every aircraft in it at the same time, because that is what
// several pilots connected to one facility are: each its own client, its own
// lease and its own frequency, all of them in the same sky and talking to the
// same controllers.
func (c *Console) PlayAll(ctx context.Context, flights []*Flight, settle Settle) ([]*Report, error) {
	settle = settle.withDefaults()
	if len(flights) == 0 {
		return nil, fmt.Errorf("flightreplay: nothing to play")
	}
	started := time.Now()
	pilots := make([]*pilot, len(flights))
	for i, flight := range flights {
		flightID := flight.FlightID()
		if flightID == "" {
			return nil, fmt.Errorf("flightreplay: %s names no flight", flight.Dir)
		}
		if c.pilotOf(flightID) != nil {
			return nil, fmt.Errorf("flightreplay: flight %s is in the replay twice", flightID)
		}
		// What the pilot filed, as it stood on the day. Delivery asks the
		// flight plan port for the destination and the cruise level; without
		// it the first exchange of the flight becomes "say requested altitude"
		// to a pilot who filed one weeks of simulator time ago.
		pilots[i] = c.board(flightID, flight.Plan)

		// The aircraft's connection, which nothing else here can supply. There
		// is no gateway in a replay, and connectedness is read from the lease
		// rather than stored — so without one the aeroplane is a flight nobody
		// is holding and every transmission is refused on the way out.
		if err := c.hold(ctx, flightID); err != nil {
			return nil, err
		}
		// And the half of the aircraft that listens. Its identity comes out of
		// the capture rather than being made up: the connection and fencing
		// epoch the flight actually carried are what the delivery result has to
		// name.
		if err := c.listen(ctx, flightID, identityOf(flight)); err != nil {
			return nil, err
		}
	}

	reports := make([]*Report, len(flights))
	for i := range flights {
		cycle := c.dataset.Manifest().Cycle
		reports[i] = &Report{Cycle: cycle.Describe()}
	}

	// One timeline, because the order things happened in is the whole point: a
	// transcript answered before the telemetry that placed the aircraft is a
	// controller deciding about an aeroplane it cannot see.
	for _, item := range timeline(flights...) {
		boarded, report := pilots[item.flight], reports[item.flight]
		flightID := boarded.flightID
		if item.stream == turn.CompletedStream {
			// Everything published before the pilot keyed up has to have
			// landed first: the projection of where they are and what they
			// are tuned to is what routing and transmission both read, and a
			// transcript that overtakes its own telemetry is answered about an
			// aeroplane in the wrong place.
			if err := c.idle(ctx, flightID, settle); err != nil {
				return nil, err
			}
		}
		envelope := item.envelope
		switch item.stream {
		case gateway.TelemetryStream:
			if recorded := recordedFrequency(envelope); recorded != 0 && recorded != boarded.radio.current() {
				// The recorded pilot retunes here. Whatever the replay's
				// controllers said before this moment has to have reached
				// the aircraft first, or the retune lands on the day's
				// frequency instead of the one they were just given.
				if err := c.idle(ctx, flightID, settle); err != nil {
					return nil, err
				}
			}
			envelope, _ = boarded.radio.tuneTelemetry(envelope)
		case turn.CompletedStream:
			envelope = boarded.radio.tuneTranscript(envelope)
		}
		c.clock.Advance(item.at)
		if err := c.Publish(ctx, item.stream, envelope); err != nil {
			return nil, err
		}
		if item.stream == gateway.TelemetryStream {
			if err := c.drain(ctx, flightID, settle); err != nil {
				return nil, err
			}
		}
		if item.stream != turn.CompletedStream {
			continue
		}
		report.Turns++
		if err := c.idle(ctx, flightID, settle); err != nil {
			return nil, err
		}
	}

	// The end of the flights, and one more wait: the last thing said may still
	// be waiting on a model.
	last := time.Time{}
	for _, flight := range flights {
		if ended := flight.Ended(); ended.After(last) {
			last = ended
		}
	}
	c.clock.Advance(last)
	for i, flight := range flights {
		flightID := pilots[i].flightID
		if err := c.idle(ctx, flightID, settle); err != nil {
			return nil, err
		}
		said, err := c.Said(ctx, flightID)
		if err != nil {
			return nil, err
		}
		report := reports[i]
		report.Lines = c.render(flight, said)
		for _, line := range report.Lines {
			if line.IsPilot {
				continue
			}
			report.Spoken++
			if line.Delivered {
				report.Heard++
			}
		}
		report.Acknowledged = pilots[i].heard()
		report.Retunes = pilots[i].radio.retunes()
		report.Took = time.Since(started)
	}
	return reports, nil
}

// hold claims the flight the way a gateway holding its socket would, and keeps
// the lease alive for as long as the replay runs.
func (c *Console) hold(ctx context.Context, flightID string) error {
	lease, err := c.ownership.Claim(ctx, flightID)
	if err != nil {
		return fmt.Errorf("flightreplay: hold the flight: %w", err)
	}
	go func() {
		every := c.ownership.TTL() / 3
		if every <= 0 {
			every = time.Second
		}
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// Renew reports the leases it has *lost*, not the ones it
				// kept. Reading an empty result as failure stopped this
				// goroutine on its first successful tick; the lease then
				// expired, the flight stopped being connected, and every
				// transmission for the rest of the replay was correctly
				// declined as bound for an aeroplane nobody was holding. The
				// transcript still filled up, because the conversation record
				// is written from committed outcomes rather than from what
				// reached the radio.
				lost, err := c.ownership.Renew(ctx, lease)
				if err != nil {
					// Transient: Redis hiccuped, or a script cache was
					// flushed. Losing the lease is a different thing and says
					// so below.
					continue
				}
				for _, gone := range lost {
					if gone.FlightID == lease.FlightID {
						c.log.Error("replay lost the flight lease",
							"flight_id", lease.FlightID)
						return
					}
				}
			}
		}
	}()
	return nil
}

// idle waits until every stage of the facility has finished with everything it
// has been given, and the record has stopped growing.
//
// Watching the record alone was the first version and it was wrong in a way
// that looked like a console bug: the record is written from committed
// outcomes, so it goes quiet the moment a controller has decided, while the
// transmission of that decision is still queued. The replay then published the
// next minute of telemetry, the aircraft retuned, and the reply was declined as
// bound for a frequency the pilot had already left — which is correct behaviour
// for a transmission worker, and a harness manufacturing the delay it caught.
//
// So idle is every consumer group on every stream the flight crosses reporting
// nothing unread and nothing unacknowledged, for a whole Quiet period.
func (c *Console) idle(ctx context.Context, flightID string, settle Settle) error {
	streams := c.flightStreams(flightID)
	deadline := time.Now().Add(settle.Longest)
	calmSince := time.Time{}
	previous := -1
	for {
		said, err := c.Said(ctx, flightID)
		if err != nil {
			return err
		}
		busy := len(said) != previous
		previous = len(said)
		working, err := c.working(ctx, streams)
		if err != nil {
			return err
		}
		busy = busy || working
		switch {
		case busy:
			calmSince = time.Time{}
		case calmSince.IsZero():
			calmSince = time.Now()
		case time.Since(calmSince) >= settle.Quiet:
			return nil
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(settle.Poll):
		}
	}
}

// drain waits for what one telemetry tick set off to be done with: the flight
// projected, a controller's world change decided, and anything it said carried.
//
// Without it the replay's clock ran ahead of its own consumers. Telemetry is
// published back to back, the flight projection falls behind it, and a
// transmission a world change produced was checked for freshness against a
// clock tens of seconds past the last position anybody had projected. Center's
// handoff to Montreal was declined that way with the pilot on the right channel.
//
// It does not wait for the frequency to go quiet, which is idle's question and
// would make every tick cost seconds, and it gives up after a bounded while so
// a model call still in flight does not hold the aeroplane in the air.
func (c *Console) drain(ctx context.Context, flightID string, settle Settle) error {
	streams := c.flightStreams(flightID)
	deadline := time.Now().Add(drainLongest)
	for {
		working, err := c.working(ctx, streams)
		if err != nil || !working || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(settle.Poll / 5):
		}
	}
}

// drainLongest bounds one telemetry tick's wait.
const drainLongest = 10 * time.Second

// flightStreams is every stream the flight's work crosses.
func (c *Console) flightStreams(flightID string) []string {
	streams := []string{
		gateway.PresenceStream, gateway.TelemetryStream, gateway.WeatherStream,
		gateway.DeliveryStream, gateway.EgressStream(flightID), turn.CompletedStream,
		transmission.AiredStream,
	}
	for _, role := range contract.Roles {
		streams = append(streams,
			atcruntime.ControllerInputStream(role), atcruntime.ControllerPilotStream(role),
			atcruntime.ControllerOutcomeStream(role))
	}
	return streams
}

// working reports that some consumer group has unread or unacknowledged work.
func (c *Console) working(ctx context.Context, streams []string) (bool, error) {
	stats, err := c.streams.Stats(ctx, streams...)
	if err != nil {
		return false, err
	}
	for _, stream := range stats {
		for _, group := range stream.Groups {
			if group.Lag > 0 || group.Pending > 0 {
				return true, nil
			}
		}
	}
	return false, nil
}

type item struct {
	at       time.Time
	stream   string
	envelope event.Envelope
	// flight is which of the played flights it belongs to.
	flight int
}

// timeline is every record the replay publishes, in the order it happened,
// across every flight being played.
func timeline(flights ...*Flight) []item {
	var out []item
	for index, flight := range flights {
		out = append(out, flightTimeline(index, flight)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	for _, next := range out {
		if next.stream != gateway.WeatherStream {
			continue
		}
		if seeded, ok := seedWeather(next, out[0].at); ok {
			out = append([]item{seeded}, out...)
		}
		break
	}
	return out
}

func flightTimeline(index int, flight *Flight) []item {
	var out []item
	add := func(stream string, envelopes []event.Envelope) {
		for _, envelope := range envelopes {
			out = append(out, item{at: envelope.OccurredAt, stream: stream, envelope: envelope, flight: index})
		}
	}
	// Presence belongs on the timeline with everything else, and putting it
	// anywhere else is a mistake worth naming: published up front, the
	// projection sees the aircraft connect and disconnect before the flight has
	// begun, marks it gone, and `transmission` then refuses every reply as
	// bound for an aeroplane nobody is holding. The first run of this harness
	// produced ninety-seven egress frames, all of them chat-window updates and
	// not one of them a radio transmission, for exactly that reason.
	add(gateway.PresenceStream, flight.Presence)
	add(gateway.TelemetryStream, flight.Telemetry)
	add(gateway.WeatherStream, flight.Weather)
	add(turn.CompletedStream, flight.Transcripts)
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

// render turns the record into a transcript, with where the aeroplane was when
// each line was said.
func (c *Console) render(flight *Flight, said []conversation.Entry) []Line {
	lines := make([]Line, 0, len(said))
	for _, entry := range said {
		if entry.Overheard {
			// Another aircraft's exchange heard on the frequency. The replay
			// report is what was said to this one; the other aircraft's own
			// record has its side.
			continue
		}
		line := Line{
			At: entry.At, Text: entry.Text,
			Delivered: entry.Delivered,
			IsPilot:   entry.Kind == conversation.SpeakerPilot,
			Speaker:   "PILOT",
		}
		if !line.IsPilot {
			line.Speaker = string(entry.SpokenBy)
			if line.Speaker == "" {
				line.Speaker = "ATC"
			}
		}
		if state, found := nearest(flight, entry.At); found {
			line.AltitudeFt, _ = state["altitude_ft_msl"].(float64)
			line.OnGround, _ = state["on_ground"].(bool)
			line.Tuned, _ = state["com1_freq_mhz"].(float64)
			line.Airport, _ = state["airport_id"].(string)
		}
		lines = append(lines, line)
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At.Before(lines[j].At) })
	return lines
}

// nearest is the aeroplane's state at a moment, from the last telemetry before
// it.
func nearest(flight *Flight, at time.Time) (map[string]any, bool) {
	var state map[string]any
	found := false
	for _, envelope := range flight.Telemetry {
		if envelope.OccurredAt.After(at) {
			break
		}
		if reported, ok := Reported(envelope); ok {
			state, found = reported.State, true
		}
	}
	return state, found
}

// identityOf is the connection the flight was actually flown on, read out of
// the first telemetry frame in the capture.
//
// Not invented. A delivery result names the connection and the fencing epoch it
// belongs to, and a replay that made those up would be acknowledging on behalf
// of a socket that never existed.
func identityOf(flight *Flight) gateway.Identity {
	for _, envelope := range flight.Telemetry {
		var payload gateway.Identity
		if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
			continue
		}
		if payload.FlightID != "" {
			return payload
		}
	}
	return gateway.Identity{FlightID: flight.FlightID(), Console: "replay"}
}
