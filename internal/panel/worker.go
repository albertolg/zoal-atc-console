package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

const ConsumerGroup = "panel-workers"

// Plans holds the plan filed for each flight.
type Plans interface {
	Save(ctx context.Context, plan flightplan.Plan) error
	Get(ctx context.Context, flightID string) (flightplan.Plan, bool, error)
}

// Filed retrieves a plan from wherever the pilot filed it. It is an interface
// because the network is not something a test should need, and because
// SimBrief is one answer to the question rather than the question itself.
type Filed interface {
	Fetch(ctx context.Context, pilotID string) (flightplan.Plan, error)
}

type WorkerConfig struct {
	Consumer string
	event.Pace
	// Occupancy is who is on each channel. A real pilot's pressed or typed
	// call is a transmission like a spoken one, and holds the channel while
	// the cockpit says it (#1143). Optional.
	Occupancy frequency.Occupancy
	Now       func() time.Time

	// What the panel reads from the rest of the console. Each is optional,
	// and a request that needs one that is absent is refused with that as
	// the reason rather than answered emptily.

	// Conversation is the record of what was said, which is the chat window.
	Conversation conversation.Log
	// Plans is the filed plan, read for the panel and written by a refresh.
	Plans Plans
	// Filed fetches a plan from wherever the pilot filed it.
	Filed Filed
	// Flights says where the aircraft is. A different plan fetched while it
	// is on the ground is a new flight; without this, or without a recent
	// position, a new plan is only ever saved.
	Flights Flights
}

// Worker answers one panel request at a time.
type Worker struct {
	turns  turn.Order
	stream event.Stream
	config WorkerConfig
	log    *slog.Logger
}

func NewWorker(turns turn.Order, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if stream == nil || turns == nil {
		return nil, fmt.Errorf("panel: an event stream and a turn order are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("panel: worker consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(8)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{turns: turns, stream: stream, config: cfg, log: log}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.PanelStream, Group: ConsumerGroup,
		Consumer: w.config.Consumer, Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Process))
}

// Process answers one request.
//
// Every path here ends in an answer, including every failure. A panel promise
// is settled by a response carrying the request's own id and by nothing else,
// so an action this console cannot serve produces a refusal rather than
// silence: a pilot who typed something and saw nothing happen has no way to
// tell a refusal from a console that is gone.
func (w *Worker) Process(ctx context.Context, delivery event.Delivery) error {
	envelope := delivery.Event
	if envelope.Type != event.TypePanelRequest || envelope.SchemaVersion != event.SchemaVersionV1 {
		return w.stream.Ack(ctx, gateway.PanelStream, ConsumerGroup, delivery.EntryID)
	}
	var request gateway.PanelRequest
	if err := json.Unmarshal(envelope.Payload, &request); err != nil || request.FlightID == "" {
		return w.stream.Ack(ctx, gateway.PanelStream, ConsumerGroup, delivery.EntryID)
	}

	payload, answerErr := w.answer(ctx, request)
	reply := wire.NewGUIResponse(request.RequestID, payload)
	if answerErr != nil {
		w.log.Info("panel request refused", "flight_id", request.FlightID,
			"action", request.Action, "error", answerErr)
		reply = wire.NewGUIRefusal(request.RequestID, answerErr.Error())
	}

	// Back through the egress stream like everything else bound for a pilot,
	// including when this instance is the one holding the socket. The epoch
	// travelled with the request so an answer cannot be written to a connection
	// that has since been replaced by a newer one.
	out, err := gateway.NewEgressEnvelope(
		envelope.ID+":answered", w.config.Now(), request.FlightID, request.Epoch, reply)
	if err != nil {
		w.log.Error("panel answer could not be encoded",
			"flight_id", request.FlightID, "action", request.Action, "error", err)
		return w.stream.Ack(ctx, gateway.PanelStream, ConsumerGroup, delivery.EntryID)
	}
	out.Trace(envelope)
	if _, err := w.stream.Publish(ctx, gateway.EgressStream(request.FlightID), out); err != nil {
		// Unacknowledged: the panel is still waiting, and another instance
		// answering late is better than a promise nothing ever settles.
		return err
	}
	return w.stream.Ack(ctx, gateway.PanelStream, ConsumerGroup, delivery.EntryID)
}

func (w *Worker) answer(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	switch request.Action {
	case ActionCommLog:
		return w.commLog(ctx, request)
	case ActionFlightPlan:
		return w.flightPlan(ctx, request)
	case ActionRefreshFlightPlan:
		return w.refreshFlightPlan(ctx, request)
	case ActionSubmitText:
		return w.submitText(ctx, request)
	case ActionPilotCall:
		return w.pilotCall(ctx, request)
	case ActionPilotMenu:
		return w.pilotMenu(ctx, request)
	case ActionEndFlightSession:
		return w.endFlightSession(ctx, request)
	case ActionSubscribe:
		// One answer, whatever the topics were. The panel treats this response
		// as the whole of "the console is listening": a refusal here leaves it
		// showing an unreachable console and deadening every control on it,
		// however well the rest of this worker is running.
		return json.Marshal(map[string]any{"answers": Answered()})
	default:
		return nil, fmt.Errorf("%s", refusal(request.Action))
	}
}

// commLog is the chat window: what this pilot said and what they were told, in
// the order it happened.
func (w *Worker) commLog(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	if w.config.Conversation == nil {
		return nil, fmt.Errorf("this console is not keeping the radio record")
	}
	var args commLogArgs
	if err := decode(request.Payload, &args); err != nil {
		return nil, err
	}
	entries, err := w.config.Conversation.Read(ctx, request.FlightID, args.Limit)
	if err != nil {
		return nil, fmt.Errorf("the radio record could not be read")
	}
	if entries == nil {
		entries = []conversation.Entry{}
	}
	return json.Marshal(entries)
}

func (w *Worker) flightPlan(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	if w.config.Plans == nil {
		return nil, fmt.Errorf("this console is not holding flight plans")
	}
	plan, found, err := w.config.Plans.Get(ctx, request.FlightID)
	if err != nil {
		return nil, fmt.Errorf("the flight plan could not be read")
	}
	return json.Marshal(viewOf(plan, found))
}

// refreshFlightPlan files the plan the pilot already filed somewhere else.
//
// The pilot ID is the aircraft's, never the console's: a facility has as many
// answers to "whose plan" as it has pilots connected, so a blank one falls back
// to the identity this flight arrived with rather than to a console setting.
func (w *Worker) refreshFlightPlan(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	if w.config.Plans == nil || w.config.Filed == nil {
		return nil, fmt.Errorf("this console cannot fetch flight plans")
	}
	var args refreshArgs
	if err := decode(request.Payload, &args); err != nil {
		return nil, err
	}
	pilotID := strings.TrimSpace(args.PilotID)
	if pilotID == "" {
		// The identity the aircraft arrived with, which is the plugin's config
		// file speaking. A pilot who changed it in the panel changed it there,
		// and the panel sends it explicitly when it has one.
		pilotID = strings.TrimSpace(request.SimbriefID)
	}
	if pilotID == "" {
		return nil, fmt.Errorf("a SimBrief pilot ID is required, and this aircraft sent none")
	}
	plan, err := w.config.Filed.Fetch(ctx, pilotID)
	if err != nil {
		err = fmt.Errorf("no flight plan: %w", err)
		w.announceFailure(ctx, request, err)
		return nil, err
	}
	plan.FlightID = request.FlightID
	if err := plan.Validate(); err != nil {
		w.announceFailure(ctx, request, err)
		return nil, err
	}
	started, err := w.newFlight(ctx, request, plan)
	if err != nil {
		return nil, err
	}
	if err := w.config.Plans.Save(ctx, plan); err != nil {
		return nil, fmt.Errorf("the flight plan could not be filed")
	}
	w.log.Info("flight plan filed", "flight_id", request.FlightID,
		"origin", plan.Origin, "destination", plan.Destination, "route_fixes", len(plan.Fixes))
	view := viewOf(plan, true)
	w.announce(ctx, request.FlightID,
		request.FlightID+":flight-plan:"+strconv.FormatInt(plan.FiledAt.UnixNano(), 10),
		PlanEvent, filedView{planView: view, NewFlight: started})
	return json.Marshal(view)
}

// The events a filed plan is announced with. They are wire contracts with the
// plugin, whose HUD says where the plan says the pilot is going and whose panel
// already redraws its plan tab on PlanEvent.
const (
	PlanEvent       = "flight_plan"
	PlanFailedEvent = "flight_plan_failed"
)

// filedView is a plan as it is announced: the panel's own view, and whether
// filing it started a new flight.
type filedView struct {
	planView
	NewFlight bool `json:"newFlight"`
}

// announceFailure tells the cockpit a fetch for a pilot who has an identity
// came back with nothing. Most fetches are not the pilot pressing a button —
// the plugin reloads when the aircraft loads and when the airport changes — and
// the answer to those goes to a request nobody is looking at, so without this a
// pilot finds out their plan never arrived when Delivery asks where they are
// going. A pilot with no identity at all is not told on every aircraft load:
// they may simply not use SimBrief.
func (w *Worker) announceFailure(ctx context.Context, request gateway.PanelRequest, cause error) {
	w.announce(ctx, request.FlightID,
		request.FlightID+":flight-plan-failed:"+strconv.FormatUint(request.RequestID, 10)+
			":"+strconv.FormatInt(request.At.UnixMilli(), 10),
		PlanFailedEvent, map[string]string{
			"error": cause.Error(),
			// When it failed, so a cockpit replaying the event later can tell
			// it is not news.
			"at": w.config.Now().UTC().Format(time.RFC3339),
		})
}

// announce pushes one event to the cockpit holding the flight. It is published
// before the request's own answer, and a failure to send it costs the notice,
// never the plan.
func (w *Worker) announce(ctx context.Context, flightID, id, name string, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	envelope, err := gateway.NewEgressEnvelope(id, w.config.Now(), flightID, 0, wire.NewGUIEvent(name, body))
	if err != nil {
		w.log.Warn("flight plan notice not built", "flight_id", flightID, "event", name, "error", err)
		return
	}
	if _, err := w.stream.Publish(ctx, gateway.EgressStream(flightID), envelope); err != nil {
		w.log.Warn("flight plan notice not sent", "flight_id", flightID, "event", name, "error", err)
	}
}

// newPlanGrace is how recent a position has to be for the aircraft to be
// known to be on the ground.
const newPlanGrace = 2 * time.Minute

// newFlight ends the session when the plan just fetched is a different flight
// from the one this console has been working, and the aircraft is on the
// ground.
//
// A flight ID is the plugin installation, so every flight a pilot flies is
// the same flight to this console until somebody says otherwise. Pressing
// "new flight" is one way; loading a different plan is another, and a pilot
// who did the second has every reason to think they did the first. Out of CYUL
// on 22 October, LOWW's plan and then KMIA's were loaded at the gate, and
// every position still held the flight before.
//
// Only on the ground. A plan refiled in the air is a reroute or a diversion,
// and wiping Center's record of an aircraft it is working would be far worse
// than a stale one at the gate. A position this console does not have, or one
// older than newPlanGrace, is not known to be on the ground.
func (w *Worker) newFlight(ctx context.Context, request gateway.PanelRequest, plan flightplan.Plan) (bool, error) {
	if w.config.Flights == nil {
		return false, nil
	}
	previous, found, err := w.config.Plans.Get(ctx, request.FlightID)
	if err != nil || !found || sameFlight(previous, plan) {
		return false, nil
	}
	record, found, err := w.config.Flights.Get(ctx, request.FlightID)
	if err != nil || !found || !record.Ownship.OnGround ||
		record.ObservedAt.IsZero() || w.config.Now().Sub(record.ObservedAt) > newPlanGrace {
		return false, nil
	}
	at := w.config.Now()
	ended := flight.SessionEnded{FlightID: request.FlightID, Reason: "new_flight_plan", At: at}
	// The plan's own fetch time, so a retried refresh that fetched it once
	// ends one session, and the next plan ends another.
	id := request.FlightID + ":session-ended:plan:" + strconv.FormatInt(plan.FiledAt.UnixNano(), 10)
	envelope, err := event.New(id, event.TypeFlightSessionEnded, at, ended)
	if err != nil {
		return false, fmt.Errorf("the console could not start the new flight")
	}
	envelope.FlightID = request.FlightID
	envelope.CorrelationID = id
	// Before the plan is saved: a save that fails is retried and finds the old
	// plan still there, where an end that failed after the save would never be
	// tried again.
	if _, err := w.stream.Publish(ctx, flight.SessionEndedStream, envelope); err != nil {
		return false, fmt.Errorf("the console could not start the new flight")
	}
	w.log.Info("a new flight plan started a new flight session", "flight_id", request.FlightID,
		"was", previous.Origin+"-"+previous.Destination, "now", plan.Origin+"-"+plan.Destination)
	return true, nil
}

// sameFlight reports whether two plans are one flight: the same callsign
// between the same fields by the same route. Fetching the same plan again is
// not a new flight, and neither is the panel opening twice.
func sameFlight(a, b flightplan.Plan) bool {
	same := func(x, y string) bool {
		return strings.EqualFold(strings.Join(strings.Fields(x), " "), strings.Join(strings.Fields(y), " "))
	}
	return same(a.Origin, b.Origin) && same(a.Destination, b.Destination) &&
		same(a.Route, b.Route) && same(a.Callsign, b.Callsign)
}

// submitText is a pilot speaking with a keyboard.
//
// It enters where a transcript enters and nowhere else: the same per-flight
// ordinal, so a typed turn and a spoken one are released to a controller in the
// order the pilot produced them; the same radio fact the gateway stamped when
// the request arrived, so it is gated on the frequency they were on when they
// pressed send; and the same event, so routing, the frequency check and every
// controller are unchanged and unaware.
func (w *Worker) submitText(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	var args submitTextArgs
	if err := decode(request.Payload, &args); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return nil, fmt.Errorf("there is nothing here to say")
	}
	if len(text) > MaxTypedTurn {
		// A transmission has a length, and a pilot who pastes a page into the
		// box is not making one. Refused with the limit rather than truncated:
		// a clearance request cut in half is worse than one not sent.
		return nil, fmt.Errorf("that is %d characters; a transmission is at most %d", len(text), MaxTypedTurn)
	}

	at := request.At
	if at.IsZero() {
		at = w.config.Now()
	}
	turnID := request.FlightID + ":typed:" + strconv.FormatUint(request.RequestID, 10) +
		":" + strconv.FormatInt(at.UnixMilli(), 10)
	ordinal, err := w.turns.Assign(ctx, request.FlightID, turnID)
	if err != nil {
		return nil, fmt.Errorf("the console could not take your turn")
	}
	completed := turn.Completed{
		TurnID: turnID, Source: turn.SourceTyped, FlightID: request.FlightID,
		Ordinal: ordinal, Radio: args.capture(request.Radio, at), CompletedAt: at,
		Transcript: turn.Transcript{
			Text: text,
			// Certain, and honestly so: these are the pilot's own characters.
			// Nothing transcribed them, so there is no transcription to doubt —
			// which is not the same as the controller being sure what they meant.
			Confidence: 1, Provider: "pilot", Model: "typed",
		},
	}
	if err := completed.Validate(); err != nil {
		return nil, err
	}
	envelope, err := turn.NewCompletedEnvelope(completed)
	if err != nil {
		return nil, fmt.Errorf("the console could not take your turn")
	}
	if _, err := w.stream.Publish(ctx, turn.CompletedStream, envelope); err != nil {
		return nil, fmt.Errorf("the console could not take your turn")
	}
	w.onTheAir(ctx, request.FlightID, completed.Radio.FrequencyHz, text, at)
	w.log.Info("pilot typed a transmission",
		"flight_id", request.FlightID, "turn_id", turnID, "ordinal", ordinal,
		"frequency_hz", completed.Radio.FrequencyHz, "certain", completed.Radio.Certain)
	return json.Marshal(map[string]any{"accepted": true, "turnId": turnID, "ordinal": ordinal})
}

// synthesis is how long a cockpit takes to start saying a call it was told
// the console took.
const synthesis = time.Second

// onTheAir holds a channel for a real pilot's pressed or typed call for as
// long as their cockpit takes to say it, the way a push-to-talk holds it
// (#1102): nobody, the controller answering included, talks over a pilot
// still saying their call (#1143). It is the window kept for their readback
// used, too. An AI pilot claims its own channel when it presses.
func (w *Worker) onTheAir(ctx context.Context, flightID string, channel contract.FrequencyHz, said string, at time.Time) {
	if w.config.Occupancy == nil || channel == 0 || flight.Simulated(flightID) {
		return
	}
	if err := w.config.Occupancy.Occupy(ctx, channel, w.siteOf(ctx, flightID), frequency.PilotHolder(flightID),
		at.Add(synthesis+contract.SayingFor(said))); err != nil {
		w.log.Debug("channel not marked in use", "flight_id", flightID, "error", err)
	}
	_ = w.config.Occupancy.Release(ctx, channel, frequency.ReadbackHolder(flightID))
}

// siteOf is where a pilot's aircraft is; one that cannot be read is a place not
// known, in range of everywhere.
func (w *Worker) siteOf(ctx context.Context, flightID string) frequency.Site {
	if w.config.Flights == nil {
		return frequency.Site{}
	}
	record, found, err := w.config.Flights.Get(ctx, flightID)
	if err != nil || !found {
		return frequency.Site{}
	}
	return record.Site()
}

// endFlightSession is the pilot saying the journey a console has been working
// is over.
//
// A flight ID comes from the plugin installation, so nothing else distinguishes
// flying again tomorrow from still sitting at the gate: a controller would load
// yesterday's clearance and work from it. Some of that a role notices itself —
// a different callsign, a different filed plan, a long enough silence — but
// only the person in the cockpit knows for certain, and only they can say so
// before a controller has worked it out.
//
// One fact is published and nothing here decides what it costs anybody. Which
// roles hear it is the activation carrier's answer, because it already knows
// which of them have worked this flight, and what each of them throws away is
// its own.
//
// The response is deliberately not "your clearance is gone". The panel is told
// the console took the message, which is all this has actually done: a role
// retiring its state is a turn that has not happened yet.
func (w *Worker) endFlightSession(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	at := request.At
	if at.IsZero() {
		at = w.config.Now()
	}
	ended := flight.SessionEnded{FlightID: request.FlightID, Reason: "pilot_ended", At: at}
	// Stable in the request, so a panel that retried a promise it never saw
	// settle ends one session rather than two — and in the connection too,
	// because the panel numbers its requests from one again every time it
	// connects. Keyed on the request alone, the pilot pressing "new flight" at
	// 16:32, 18:00 and 21:09 on 22 October was the same fact three times:
	// "session-ended:3". Every controller had already processed that input
	// once and dropped the next two as duplicates, so Departure answered the
	// KMIA departure with the LOWW departure's handoff. The epoch is the
	// connection's fence, and it only ever goes up.
	id := request.FlightID + ":session-ended:" + strconv.FormatUint(request.Epoch, 10) +
		":" + strconv.FormatUint(request.RequestID, 10)
	envelope, err := event.New(id, event.TypeFlightSessionEnded, at, ended)
	if err != nil {
		return nil, fmt.Errorf("the console could not end the session")
	}
	envelope.FlightID = request.FlightID
	envelope.CorrelationID = id
	if _, err := w.stream.Publish(ctx, flight.SessionEndedStream, envelope); err != nil {
		return nil, fmt.Errorf("the console could not end the session")
	}
	w.log.Info("pilot ended the flight session", "flight_id", request.FlightID, "at", at)
	return json.Marshal(map[string]any{"accepted": true})
}
