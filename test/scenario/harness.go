package scenario

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// Harness drives one independently testable controller.
type Harness struct {
	module contract.Module
	store  *atcruntime.MemoryStateStore
	runner *atcruntime.Runner
	now    time.Time
	next   uint64

	flight  contract.FlightView
	station contract.StationView
	world   contract.WorldView
	// heard is how well the transcriber made out the next spoken turn. One,
	// until a scenario says otherwise: that is what a typed transmission is,
	// and what no radio ever is.
	heard float64
	// turn counts the transmissions this scenario has had the pilot make.
	turn uint64
	// receiver answers the handoffs the controller under test offers.
	receiver Receiver
	// lines is the last few things said, for a HUD scene.
	lines []SceneLine
	// unplayed are the transmissions the cockpit has not yet said anything
	// about, in the order they were made.
	unplayed []string
}

func New(module contract.Module) (*Harness, error) {
	if module == nil {
		return nil, fmt.Errorf("scenario: controller module is required")
	}
	definition := module.Definition()
	if err := definition.Validate(); err != nil {
		return nil, err
	}
	store := atcruntime.NewMemoryStateStore()
	return &Harness{
		module: module,
		store:  store,
		runner: atcruntime.NewRunner(store, atcruntime.RunnerConfig{}),
		now:    time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		flight: contract.FlightView{ID: "flight-1", Callsign: "TEST123"},
		station: contract.StationView{
			ID: "station-1", Facility: "TEST", Role: definition.Role, FrequencyHz: 121900000,
		},
		heard: 1,
	}, nil
}

// Telephony gives the runtime the published operator names the role under
// test says callsigns with, so its check that a transmission names the
// aircraft reads "Delta one forty-one" as DAL141 the way production does.
func (h *Harness) Telephony(telephony contract.Telephony) *Harness {
	h.runner = atcruntime.NewRunner(h.store, atcruntime.RunnerConfig{Telephony: telephony})
	return h
}

func (h *Harness) Flight(flight contract.FlightView) *Harness {
	h.flight = flight
	return h
}

// Speaking is the language the pilot chose to be answered in.
func (h *Harness) Speaking(language contract.Language) *Harness {
	h.flight.Language = language
	return h
}

// Captured says how many transmissions the console has taken in from this
// aircraft, which is what a deadline about the pilot is compared against.
//
// Production advances it in the flight projection the moment audio is stored,
// well before there are words. A scenario sets it directly so it can put a turn
// in flight — captured and not yet understood — which is the state no test
// could previously describe and every long readback passes through.
func (h *Harness) Captured(turns uint64) *Harness {
	h.flight.TurnsCaptured = turns
	return h
}

// Fire fires a timer exactly as the controller scheduled it, carrying the turn
// count it was armed at.
//
// Timer and TimerID arm at whatever the pilot has said by then, which is the
// ordinary case. This form is for a scenario whose subject is the clock itself:
// it fires the change the controller actually produced, so what the deadline
// knows is what the controller wrote down when it set it rather than what the
// harness assumed.
func (h *Harness) Fire(ctx context.Context, change contract.TimerChange) (atcruntime.Result, error) {
	input := h.base(contract.InputTimerFired)
	input.Timer = &contract.TimerEvent{
		ID: change.ID, Kind: change.Kind, ArmedAtTurn: change.ArmedAtTurn,
	}
	return h.Execute(ctx, input)
}

func (h *Harness) Station(station contract.StationView) *Harness {
	station.Role = h.module.Definition().Role
	h.station = station
	return h
}

func (h *Harness) World(world contract.WorldView) *Harness {
	h.world = world
	return h
}

func (h *Harness) Tune(frequency contract.FrequencyHz) *Harness {
	h.flight.ActiveFrequencyHz = frequency
	return h
}

// Heard is how well the transcriber made out what the pilot said, for a
// scenario about a controller that has to decide whether it heard well enough
// to act. It stays set until it is changed, the way a bad radio does.
func (h *Harness) Heard(confidence float64) *Harness {
	h.heard = confidence
	return h
}

func (h *Harness) Advance(duration time.Duration) *Harness {
	h.now = h.now.Add(duration)
	return h
}

func (h *Harness) nextID() string {
	h.next++
	return fmt.Sprintf("scenario-%04d", h.next)
}

func (h *Harness) base(kind contract.InputKind) contract.Input {
	return contract.Input{
		EventID: h.nextID(), Kind: kind, OccurredAt: h.now,
		Flight: h.flight, Station: h.station, World: h.world,
	}
}

// Pilot is one transmission reaching the controller, which means the console
// captured it: the turn count advances with it, exactly as the flight
// projection advances in production when the audio is stored.
//
// A scenario that wants a turn still in flight — captured and not yet
// understood — calls Captured with a higher number, which is the state a long
// readback spends its transcription in.
func (h *Harness) Pilot(ctx context.Context, text string) (atcruntime.Result, error) {
	input := h.base(contract.InputPilotTranscript)
	h.turn++
	if h.flight.TurnsCaptured < h.turn {
		h.flight.TurnsCaptured = h.turn
	}
	input.Flight = h.flight
	input.Transcript = &contract.Transcript{
		Text: text, Confidence: h.heard, TurnID: input.EventID, Ordinal: h.turn,
	}
	return h.Execute(ctx, input)
}

// PilotTyped is a turn the pilot typed in the panel rather than spoke.
func (h *Harness) PilotTyped(ctx context.Context, text string) (atcruntime.Result, error) {
	input := h.base(contract.InputPilotTranscript)
	h.turn++
	if h.flight.TurnsCaptured < h.turn {
		h.flight.TurnsCaptured = h.turn
	}
	input.Flight = h.flight
	input.Transcript = &contract.Transcript{
		Text: text, Confidence: 1, TurnID: input.EventID, Ordinal: h.turn, Typed: true,
	}
	return h.Execute(ctx, input)
}

// Menu is what the controller offers the pilot by button now, as the runtime
// would publish it. False when the role offers none.
func (h *Harness) Menu(ctx context.Context) (contract.Menu, bool, error) {
	input := h.base(contract.InputMenuWanted)
	input.MenuWanted = &contract.MenuWanted{}
	menu, _, offered, err := h.runner.Menu(ctx, h.module, input)
	return menu, offered, err
}

// Plan is what the controller intends for the flight next, read from its
// state as it stands, with the world as the scenario has it now: what the
// runtime keeps for the dashboard after every turn.
func (h *Harness) Plan(ctx context.Context) (contract.Plan, bool, error) {
	input := h.base(contract.InputWorldChanged)
	input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldPositionReport}
	plan, _, planned, err := h.runner.Plan(ctx, h.module, input)
	return plan, planned, err
}

// Guidance is the way the controller has cleared the flight across the
// surface, as the cockpit would light it: what the runtime publishes after
// every turn.
func (h *Harness) Guidance(ctx context.Context) (contract.Guidance, bool, error) {
	input := h.base(contract.InputWorldChanged)
	input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldPositionReport}
	guidance, _, guided, err := h.runner.Guidance(ctx, h.module, input)
	return guidance, guided, err
}

// Press is the pilot pressing one of the controller's buttons: a turn like a
// typed one, whose words are the item's sentence and whose selection is its
// key. It fails when the menu offers no such key, because a test pressing a
// button that is not there is asserting nothing.
func (h *Harness) Press(ctx context.Context, key string) (atcruntime.Result, error) {
	menu, _, err := h.Menu(ctx)
	if err != nil {
		return atcruntime.Result{}, err
	}
	item, offered := menu.Offered(key)
	if !offered {
		return atcruntime.Result{}, fmt.Errorf("scenario: the menu offers no %q (it offers %v)", key, menuKeys(menu))
	}
	return h.press(ctx, item.Key, item.Sentence, item.Datalink)
}

// PressStale is a press of a key whatever the menu holds now: a button the
// cockpit still drew after the position moved on.
func (h *Harness) PressStale(ctx context.Context, key, sentence string) (atcruntime.Result, error) {
	return h.press(ctx, key, sentence, false)
}

// press is a press sent on the air, or by datalink where the item was offered
// that way (contract.MenuItem.Datalink), as a cockpit sends it.
func (h *Harness) press(ctx context.Context, key, sentence string, datalink bool) (atcruntime.Result, error) {
	input := h.base(contract.InputPilotTranscript)
	h.turn++
	if h.flight.TurnsCaptured < h.turn {
		h.flight.TurnsCaptured = h.turn
	}
	input.Flight = h.flight
	input.Transcript = &contract.Transcript{
		Text: sentence, Confidence: 1, TurnID: input.EventID, Ordinal: h.turn,
		Selection: &contract.Selection{Key: key}, Datalink: datalink,
	}
	return h.Execute(ctx, input)
}

func menuKeys(menu contract.Menu) []string {
	keys := make([]string, 0, len(menu.Items))
	for _, item := range menu.Items {
		keys = append(keys, item.Key)
	}
	return keys
}

// Questions is every question the menu offers now, by key.
func (h *Harness) Questions(ctx context.Context) []string {
	menu, _, err := h.Menu(ctx)
	if err != nil {
		return nil
	}
	var keys []string
	for _, item := range menu.Items {
		if strings.HasPrefix(item.Key, contract.AskPrefix) {
			keys = append(keys, item.Key)
		}
	}
	return keys
}

// ReadbackKey is the key of the readback the menu offers now, if any.
func (h *Harness) ReadbackKey(ctx context.Context) (string, bool) {
	menu, _, err := h.Menu(ctx)
	if err != nil {
		return "", false
	}
	for _, item := range menu.Items {
		if item.Readback {
			return item.Key, true
		}
	}
	return "", false
}

func (h *Harness) WorldChanged(ctx context.Context, kind, detail string) (atcruntime.Result, error) {
	input := h.base(contract.InputWorldChanged)
	input.WorldEvent = &contract.WorldEvent{Kind: kind, Detail: detail}
	return h.Execute(ctx, input)
}

// RunwayChanged is the field turning round as activation delivers it: a world
// change carrying the world, marked announce when this aircraft is the one
// the position tells its frequency through (#1237).
func (h *Harness) RunwayChanged(ctx context.Context, detail string, announce bool) (atcruntime.Result, error) {
	input := h.base(contract.InputWorldChanged)
	input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldRunwayChanged, Detail: detail, Announce: announce}
	return h.Execute(ctx, input)
}

// SessionEnded is the flight's session ending as activation delivers it: to
// the role and position, naming the flight and nothing else — no facility, no
// frequency, no picture — because forgetting a flight needs none of them.
// WorldChanged with WorldSessionEnded carries the scenario's whole station,
// which production never does, and Ground's release of its pavement passed
// that way while the real input fell at its frequency gate (#1079).
func (h *Harness) SessionEnded(ctx context.Context, reason string) (atcruntime.Result, error) {
	input := contract.Input{
		EventID: h.nextID(), Kind: contract.InputWorldChanged, OccurredAt: h.now,
		Flight:     contract.FlightView{ID: h.flight.ID},
		Station:    contract.StationView{Role: h.station.Role, ID: h.station.ID},
		WorldEvent: &contract.WorldEvent{Kind: contract.WorldSessionEnded, Detail: reason},
	}
	return h.Execute(ctx, input)
}

// Timer fires a timer of a kind, armed at everything the pilot has said so far.
//
// That is the ordinary case and the faithful default: a readback deadline is
// armed in answer to the turn that just happened, so by the time it fires
// there is nothing outstanding unless the pilot has spoken again. A scenario
// puts a turn in flight by calling Captured with a higher number.
func (h *Harness) Timer(ctx context.Context, kind string) (atcruntime.Result, error) {
	input := h.base(contract.InputTimerFired)
	input.Timer = &contract.TimerEvent{
		ID: input.EventID, Kind: kind, ArmedAtTurn: h.flight.TurnsCaptured,
	}
	return h.Execute(ctx, input)
}

// TimerID fires the exact timer a controller scheduled. Timer remains useful
// for scenarios whose policy depends only on kind; transaction-fencing tests
// use this form so the harness carries the same identity as the runtime.
func (h *Harness) TimerID(ctx context.Context, id, kind string) (atcruntime.Result, error) {
	input := h.base(contract.InputTimerFired)
	input.Timer = &contract.TimerEvent{
		ID: id, Kind: kind, ArmedAtTurn: h.flight.TurnsCaptured,
	}
	return h.Execute(ctx, input)
}

func (h *Harness) Coordination(ctx context.Context, event contract.CoordinationEvent) (atcruntime.Result, error) {
	input := h.base(contract.InputCoordination)
	input.Coordination = &event
	return h.Execute(ctx, input)
}

// Reading is the aircraft answering a query the controller made.
func (h *Harness) Reading(ctx context.Context, reading contract.AircraftReading) (atcruntime.Result, error) {
	input := h.base(contract.InputAircraftReading)
	input.Reading = &reading
	return h.Execute(ctx, input)
}

func (h *Harness) Delivery(ctx context.Context, event contract.DeliveryResult) (atcruntime.Result, error) {
	for i, id := range h.unplayed {
		if id == event.TransmissionID {
			h.unplayed = append(h.unplayed[:i:i], h.unplayed[i+1:]...)
			break
		}
	}
	input := h.base(contract.InputDeliveryResult)
	input.Delivery = &event
	return h.Execute(ctx, input)
}

// Played is the cockpit saying every transmission it has been sent has
// played, which is when the pilot has heard it and when a controller offers
// its readback (contract.Menu.WithoutReadback). A scenario calls it where
// its pilot would have listened.
func (h *Harness) Played(ctx context.Context) error {
	for len(h.unplayed) > 0 {
		if _, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: h.unplayed[0], Delivered: true}); err != nil {
			return err
		}
	}
	return nil
}

// Receiver is how the position a handoff is offered to answers it
// (docs/architecture/handoffs.md).
type Receiver int

const (
	// ReceiverAccepts takes every offer at once, which is the default: a
	// scenario about a handoff is about the one the next position takes.
	ReceiverAccepts Receiver = iota
	// ReceiverRefuses declines every offer.
	ReceiverRefuses
	// ReceiverSilent never answers, so the offer's own deadline decides.
	ReceiverSilent
)

// Receiving sets how offered handoffs are answered.
func (h *Harness) Receiving(receiver Receiver) *Harness {
	h.receiver = receiver
	return h
}

// Execute permits replaying an exact input ID to exercise idempotency.
//
// An outcome that offers a handoff is answered by the receiving position the
// scenario describes, and the result is what the controller did with the
// answer: the transfer, or keeping the aircraft. A scenario that wants the
// offer itself sets ReceiverSilent.
func (h *Harness) Execute(ctx context.Context, input contract.Input) (atcruntime.Result, error) {
	result, err := h.execute(ctx, input)
	if err == nil && result.Transmission != nil {
		if said := ElementsSaid(result.Transmission.Text, result.Transmission.Elements); said != nil {
			return result, fmt.Errorf("scenario: %s: %w", h.module.Definition().Role, said)
		}
		h.said(SceneLine{Kind: "atc", Text: result.Transmission.Text,
			SpokenBy: string(h.module.Definition().Role)})
		h.unplayed = append(h.unplayed, result.Transmission.ID)
	}
	return result, err
}

func (h *Harness) execute(ctx context.Context, input contract.Input) (atcruntime.Result, error) {
	if input.Transcript != nil {
		h.said(SceneLine{Kind: "pilot", Text: input.Transcript.Text})
	}
	result, err := h.runner.Execute(ctx, h.module, input)
	if err != nil || result.Duplicate || h.receiver == ReceiverSilent {
		return result, err
	}
	for _, effect := range result.Coordination {
		if effect.Kind != contract.CoordinationHandoffOffer {
			continue
		}
		offer := contract.CoordinationEvent{
			Kind: effect.Kind, From: effect.From, To: effect.To,
			FromStation: h.station.ID, Offer: effect.Offer,
		}
		answer := contract.AnswerHandoff(offer, effect.To, effect.StationID,
			h.receiver == ReceiverAccepts, "scenario")
		event := contract.CoordinationEvent{
			Kind: answer.Kind, From: answer.From, To: answer.To, Payload: answer.Payload,
			FromStation: effect.StationID, Offer: answer.Offer,
		}
		next := h.base(contract.InputCoordination)
		next.Coordination = &event
		return h.runner.Execute(ctx, h.module, next)
	}
	return result, err
}

func (h *Harness) State(ctx context.Context) (atcruntime.Snapshot, error) {
	return h.store.Load(ctx, atcruntime.StateRef{
		FlightID: h.flight.ID, Role: h.module.Definition().Role,
	})
}

// DecodeState is a small test convenience for controller packages that expose
// their private state type to their own external tests.
func DecodeState(snapshot atcruntime.Snapshot, target any) error {
	if err := json.Unmarshal(snapshot.Body, target); err != nil {
		return fmt.Errorf("scenario: decode controller state: %w", err)
	}
	return nil
}
