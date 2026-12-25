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

// Filed retrieves a plan from wherever the pilot filed it, such as SimBrief. It
// is an interface so that tests need no network.
type Filed interface {
	Fetch(ctx context.Context, pilotID string) (flightplan.Plan, error)
}

type WorkerConfig struct {
	Consumer string
	event.Pace
	// Occupancy is who is on each channel. A real pilot's pressed or typed call
	// is a transmission like a spoken one, and holds the channel while the
	// cockpit says it. Optional.
	Occupancy frequency.Occupancy
	Now       func() time.Time

	// What the panel reads from the rest of the console. Each is optional; a
	// request that needs an absent one is refused with that as the reason.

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
// is settled only by a response carrying the request's own id, so an action
// this console cannot serve produces a refusal, not silence.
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

	// Answers go through the egress stream like everything else bound for a
	// pilot, including when this instance holds the socket. The epoch travelled
	// with the request, so an answer cannot be written to a newer connection.
	out, err := gateway.NewEgressEnvelope(
		envelope.ID+":answered", w.config.Now(), request.FlightID, request.Epoch, reply)
	if err != nil {
		w.log.Error("panel answer could not be encoded",
			"flight_id", request.FlightID, "action", request.Action, "error", err)
		return w.stream.Ack(ctx, gateway.PanelStream, ConsumerGroup, delivery.EntryID)
	}
	out.Trace(envelope)
	if _, err := w.stream.Publish(ctx, gateway.EgressStream(request.FlightID), out); err != nil {
		// Unacknowledged: the panel is still waiting, and another instance can
		// answer late.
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
		// One answer, whatever the topics were. The panel reads this response
		// as "the console is listening"; a refusal would leave it showing an
		// unreachable console with every control disabled.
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
// The pilot ID is the aircraft's, never the console's: a blank one falls back
// to the identity this flight arrived with, because a facility serves many
// pilots.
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
		// The identity the aircraft arrived with, from the plugin's config
		// file. The panel sends an ID explicitly when it has one.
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

// announceFailure tells the cockpit that a fetch for a pilot who has an
// identity came back with nothing. The plugin usually fetches by itself, when
// the aircraft loads or the airport changes, and nobody sees the answer to that
// request. A pilot with no identity is not told, because they may not use
// SimBrief.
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
// A flight ID is the plugin installation, so every flight a pilot flies looks
// like the same one until somebody says otherwise. Loading a different plan is
// one way of saying so; pressing "new flight" is the other.
//
// Only on the ground. A plan refiled in the air is a reroute or a diversion,
// and wiping the record of an aircraft being worked would be far worse than
// keeping a stale one at the gate. A position that is missing, or older than
// newPlanGrace, is not known to be on the ground.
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
	// Before the plan is saved: if the save fails, the retry still finds the
	// old plan and ends the session again under the same ID. An end that failed
	// after the save would never be retried.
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
// It enters where a transcript enters. The same per-flight ordinal releases
// typed and spoken turns to a controller in the order the pilot produced them.
// The radio the gateway stamped on arrival gates it on the frequency tuned when
// the pilot pressed send. The event is the same, so routing and controllers
// treat both alike.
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
		// Refused with the limit, not truncated: a clearance request cut in
		// half is worse than one not sent.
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
			// Certain, because these are the pilot's own characters and nothing
			// transcribed them. It says nothing about whether their meaning is
			// clear.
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

// onTheAir holds a channel for a real pilot's pressed or typed call for as long
// as their cockpit takes to say it, as a push-to-talk does, so that nobody, the
// controller answering included, talks over it. It also uses up the window kept
// for their readback. An AI pilot claims its own channel when it presses.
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
// A flight ID comes from the plugin installation, so a controller would
// otherwise work the next flight from the last one's clearance. Roles notice
// some of this themselves (a different callsign, a different filed plan, a long
// silence), but only the pilot knows for certain.
//
// One fact is published. The activation carrier decides which roles hear it,
// and each role decides what it forgets. The response therefore says only that
// the console took the message, not that a clearance is gone.
func (w *Worker) endFlightSession(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	at := request.At
	if at.IsZero() {
		at = w.config.Now()
	}
	ended := flight.SessionEnded{FlightID: request.FlightID, Reason: "pilot_ended", At: at}
	// Stable in the request, so a panel that retries ends one session, not two.
	// The epoch is part of it because the panel numbers its requests from one
	// again on every connection: keyed on the request alone, a press on a later
	// connection would be dropped by every controller as a duplicate.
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
