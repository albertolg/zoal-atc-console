package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

// The pilot menu's two actions (docs/architecture/pilot-menu.md). A pilot who
// presses a button makes a call exactly as one who types does; asking for the
// menu makes none.
const (
	// ActionPilotCall is a button pressed: the key of a menu item and the
	// sentence it said.
	ActionPilotCall = "pilot_call"
	// ActionPilotMenu is the cockpit asking for the calls it can make on the
	// channel it is tuned to, when it tunes one or connects.
	ActionPilotMenu = "pilot_menu"
)

// pilotRadioArgs is the radio as the HUD read it at the click, which can precede
// the next telemetry frame.
type pilotRadioArgs struct {
	TransmitCOM int                  `json:"transmit_com,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequency_hz,omitempty"`
}

func (args *pilotRadioArgs) capture(fallback turn.RadioCapture, at time.Time) turn.RadioCapture {
	if args.FrequencyHz == 0 || (args.TransmitCOM != 1 && args.TransmitCOM != 2) {
		return fallback
	}
	return turn.RadioCapture{
		TransmitCOM: args.TransmitCOM, FrequencyHz: args.FrequencyHz,
		ObservedAt: at, Certain: true,
	}
}

type pilotCallArgs struct {
	pilotRadioArgs
	Key      string `json:"key"`
	Sentence string `json:"sentence"`
	// Said is the sentence as the cockpit said it, in the pilot's language,
	// where the menu offered one.
	Said string `json:"said,omitempty"`
	// Role is the role whose menu drew the button, as the menu named it.
	Role string `json:"role,omitempty"`
	// Datalink is a press sent by datalink (contract.MenuItem.Datalink).
	Datalink bool `json:"datalink,omitempty"`
}

// pilotCall is a pilot speaking with a button.
//
// It enters where a typed turn enters, with an ordinal and the selected radio,
// so routing, the frequency gate and the order a controller hears turns
// in are what they always were. What it adds is the key: the role that offered
// the item recognises it and needs no model to know what was meant. The
// sentence is what every other aircraft on the frequency reads, and what a
// role that no longer offers the key judges, as it would judge it typed.
func (w *Worker) pilotCall(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	var args pilotCallArgs
	if err := decode(request.Payload, &args); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(args.Key)
	text := strings.TrimSpace(args.Sentence)
	if key == "" || text == "" {
		return nil, fmt.Errorf("a pressed call needs the key and the sentence it says")
	}
	if len(text) > MaxTypedTurn || len(key) > 256 {
		return nil, fmt.Errorf("that call is longer than a transmission")
	}
	at := request.At
	if at.IsZero() {
		at = w.config.Now()
	}
	turnID := request.FlightID + ":menu:" + strconv.FormatUint(request.Epoch, 10) + ":" +
		strconv.FormatUint(request.RequestID, 10) + ":" + strconv.FormatInt(at.UnixMilli(), 10)
	ordinal, err := w.turns.Assign(ctx, request.FlightID, turnID)
	if err != nil {
		return nil, fmt.Errorf("the console could not take your call")
	}
	completed := turn.Completed{
		TurnID: turnID, Source: turn.SourceMenu, FlightID: request.FlightID,
		Ordinal: ordinal, Radio: args.capture(request.Radio, at), CompletedAt: at, Selection: key,
		SelectionRole: strings.TrimSpace(args.Role),
		Transcript: turn.Transcript{
			Text: text, Confidence: 1, Provider: "pilot", Model: "menu",
			Said: strings.TrimSpace(args.Said), Datalink: args.Datalink,
		},
	}
	if err := completed.Validate(); err != nil {
		return nil, err
	}
	envelope, err := turn.NewCompletedEnvelope(completed)
	if err != nil {
		return nil, fmt.Errorf("the console could not take your call")
	}
	if _, err := w.stream.Publish(ctx, turn.CompletedStream, envelope); err != nil {
		return nil, fmt.Errorf("the console could not take your call")
	}
	if !args.Datalink {
		// Datalink is not on the air.
		said := strings.TrimSpace(args.Said)
		if said == "" {
			said = text
		}
		w.onTheAir(ctx, request.FlightID, completed.Radio.FrequencyHz, said, at)
	}
	w.log.Info("pilot pressed a call",
		"flight_id", request.FlightID, "turn_id", turnID, "ordinal", ordinal, "key", key,
		"frequency_hz", completed.Radio.FrequencyHz)
	return json.Marshal(map[string]any{"accepted": true, "turnId": turnID, "ordinal": ordinal})
}

// pilotMenu asks the position on the pilot's channel what it would take by
// button. The answer is not this response: it arrives as a pushed pilot_menu
// event when that position has read its state, which is how a menu also
// arrives after every turn.
func (w *Worker) pilotMenu(ctx context.Context, request gateway.PanelRequest) (json.RawMessage, error) {
	var args pilotRadioArgs
	if err := decode(request.Payload, &args); err != nil {
		return nil, err
	}
	at := request.At
	if at.IsZero() {
		at = w.config.Now()
	}
	radio := args.capture(request.Radio, at)
	if radio.FrequencyHz == 0 {
		return json.Marshal(map[string]any{"accepted": false, "reason": "no radio tuned"})
	}
	envelope, err := routing.NewMenuRequest(routing.MenuRequest{
		FlightID: request.FlightID, Radio: radio, At: at,
		RequestID: request.FlightID + ":menu-request:" + strconv.FormatUint(request.Epoch, 10) +
			":" + strconv.FormatUint(request.RequestID, 10),
	})
	if err != nil {
		return nil, err
	}
	if _, err := w.stream.Publish(ctx, routing.MenuRequestStream, envelope); err != nil {
		return nil, fmt.Errorf("the console could not ask for the menu")
	}
	return json.Marshal(map[string]any{"accepted": true})
}
