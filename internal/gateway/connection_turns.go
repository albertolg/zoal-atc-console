package gateway

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// beginTurn opens a turn the aircraft will close with its transcript, freezing
// the radio the pilot keyed.
func (c *connection) beginTurn(v *wire.AudioStart, now time.Time) {
	s := c.server
	turnID := c.turnID(v.Sequence)
	radio, keyed := keyedRadio(v, now)
	if !keyed {
		radio = radioAt(c.state, c.stateAt, now)
	}
	err := s.turns.Begin(turn.Started{
		TurnID: turnID, FlightID: c.identity.FlightID, SessionID: v.SessionID,
		Sequence: v.Sequence, Radio: radio, CapturedAt: now,
	})
	if err != nil {
		s.log.Warn("turn not started", "flight_id", c.identity.FlightID, "sequence", v.Sequence, "error", err)
		return
	}
	c.turns[v.Sequence] = turnID
	c.keyed(radio.FrequencyHz, now)
}

// longestTurn bounds how long one push-to-talk holds a channel: a transcript
// that never comes does not silence it.
const longestTurn = 30 * time.Second

// keyed and unkeyed tell the channel record the pilot's button went down and
// came up.
func (c *connection) keyed(channel contract.FrequencyHz, now time.Time) {
	if c.server.cfg.Occupancy == nil || channel == 0 {
		return
	}
	c.keyedOn = channel
	if err := c.server.cfg.Occupancy.Occupy(context.Background(), channel, c.site(),
		frequency.PilotHolder(c.identity.FlightID), now.Add(longestTurn)); err != nil {
		c.server.log.Debug("channel not marked in use", "flight_id", c.identity.FlightID, "error", err)
	}
	// Keyed up: the window kept for this pilot's readback is used (#1143).
	_ = c.server.cfg.Occupancy.Release(context.Background(), channel, frequency.ReadbackHolder(c.identity.FlightID))
}

// site is where the aircraft last said it is; before it has, a place not known.
func (c *connection) site() frequency.Site {
	if c.state == nil {
		return frequency.Site{}
	}
	return frequency.SiteOf(contract.AircraftState{
		LatitudeDeg: c.state.LatitudeDeg, LongitudeDeg: c.state.LongitudeDeg,
		AltitudeFtMSL: c.state.AltitudeFtMSL, OnGround: c.state.OnGround,
	})
}

func (c *connection) unkeyed() {
	if c.server.cfg.Occupancy == nil || c.keyedOn == 0 {
		return
	}
	if err := c.server.cfg.Occupancy.Release(context.Background(), c.keyedOn,
		frequency.PilotHolder(c.identity.FlightID)); err != nil {
		c.server.log.Debug("channel not released", "flight_id", c.identity.FlightID, "error", err)
	}
	c.keyedOn = 0
}

// refuseAudio closes a turn an older client recorded and uploaded instead of
// transcribing. Nothing in the console transcribes, so the turn is cancelled —
// it never takes an ordinal, and the pilot's next transmission is not held
// behind it — and refused where an operator looks, saying why it went
// unanswered.
func (c *connection) refuseAudio(ctx context.Context, v *wire.AudioEnd, now time.Time) {
	s := c.server
	turnID, ok := c.turns[v.Sequence]
	if !ok {
		return
	}
	delete(c.turns, v.Sequence)
	s.turns.Cancel(turnID)
	c.unkeyed()
	refused, err := event.New(turnID+":dead-letter", event.TypeDeadLetter, now, turn.DeadLetter{
		EventID: turnID, FlightID: c.identity.FlightID,
		Reason: "the aircraft sent audio, and this console does not transcribe: update the plugin",
	})
	if err != nil {
		s.log.Error("audio turn refusal not built", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	refused.FlightID = c.identity.FlightID
	refused.CorrelationID = turnID
	if _, err := s.stream.Publish(ctx, turn.DeadLetterStream, refused); err != nil {
		s.log.Error("audio turn refusal not published", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	s.log.Warn("an audio turn arrived and was not transcribed: the plugin predates cockpit transcription",
		"flight_id", c.identity.FlightID, "turn_id", turnID)
}

// transcribedTurn closes a turn the aircraft transcribed itself.
//
// It enters where every transcript enters, as one stt.completed carrying the
// per-flight ordinal and the radio frozen when the button went down, so routing,
// the frequency gate and every controller see one shape of transcript. The
// gateway decides nothing about them: it carries what the aircraft heard.
func (c *connection) transcribedTurn(ctx context.Context, v *wire.Transcript, now time.Time) {
	s := c.server
	turnID, ok := c.turns[v.Sequence]
	if !ok {
		s.log.Warn("transcript for unknown turn", "flight_id", c.identity.FlightID, "sequence", v.Sequence)
		return
	}
	c.unkeyed()
	start, ordinal, err := s.turns.Claim(ctx, turnID)
	if err != nil {
		s.log.Error("transcribed turn not ordered", "flight_id", c.identity.FlightID,
			"sequence", v.Sequence, "error", err)
		return
	}
	delete(c.turns, v.Sequence)

	words := make([]turn.Word, 0, len(v.Words))
	for _, word := range v.Words {
		words = append(words, turn.Word{
			Text: word.Text, StartMS: word.StartMS, EndMS: word.EndMS, Confidence: word.Confidence,
		})
	}
	text := strings.TrimSpace(v.Text)
	completed := turn.Completed{
		TurnID: turnID, Source: turn.SourceAircraft, FlightID: start.FlightID,
		SessionID: start.SessionID, Sequence: start.Sequence, Ordinal: ordinal,
		Radio: start.Radio, CompletedAt: now,
		Transcript: turn.Transcript{
			Text: text, Confidence: v.Confidence, Words: words,
			Provider: AircraftTranscriber, Model: strings.TrimSpace(v.Model),
			NoSpeech: v.NoSpeech || text == "",
		},
	}
	if completed.Transcript.NoSpeech {
		completed.Transcript.Text, completed.Transcript.Words = "", nil
	}
	if completed.Transcript.Model == "" {
		completed.Transcript.Model = "unspecified"
	}
	if err := completed.Validate(); err != nil {
		s.log.Warn("aircraft transcript refused", "flight_id", c.identity.FlightID,
			"sequence", v.Sequence, "error", err)
		return
	}
	envelope, err := turn.NewCompletedEnvelope(completed)
	if err != nil {
		s.log.Error("aircraft transcript not built", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	if _, err := s.stream.Publish(ctx, turn.CompletedStream, envelope); err != nil {
		s.log.Error("aircraft transcript not published", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	s.log.Info("aircraft transcribed a turn", "flight_id", start.FlightID, "turn_id", turnID,
		"ordinal", ordinal, "duration_ms", v.DurationMS, "frequency_hz", start.Radio.FrequencyHz,
		"certain", start.Radio.Certain)
}

// AircraftTranscriber is the provider a transcript the aircraft made carries.
const AircraftTranscriber = "aircraft"

// turnID names one push-to-talk turn uniquely across every flight and every
// reconnect. The client's own sequence resets on reconnect, so it cannot.
func (c *connection) turnID(sequence uint64) string {
	return c.connectionID + "-" + strconv.FormatUint(sequence, 10)
}
