package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// ControllerMenuStream carries every position's menu, for every role: what a
// pilot can say to it by pressing a button (docs/architecture/pilot-menu.md).
// All roles share one stream because one carrier reads it and it is not a
// role's work queue.
const ControllerMenuStream = "controller-menu"

// MenuEvent is a position's menu for one flight, as it stands after a turn or
// when the pilot tuned it.
//
// It is a projection and not an outcome. It commits nothing and is not on the
// outcome stream, so activation cannot conclude that a role holds state about a
// flight it has only offered buttons to.
type MenuEvent struct {
	Role        contract.Role        `json:"role"`
	FlightID    string               `json:"flight_id"`
	StationID   string               `json:"station_id"`
	StationName string               `json:"station_name,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequency_hz"`
	// StateVersion is the role's state the menu was read from, so a carrier
	// can tell a newer menu from an older one that arrived after it.
	StateVersion uint64        `json:"state_version"`
	Menu         contract.Menu `json:"menu"`
	At           time.Time     `json:"at"`
	// Fingerprint is what the position offered, read before the pilot's words
	// were varied by the input's ID: two menus with one fingerprint offer the
	// same calls, whatever their wording. A carrier uses it to avoid resending
	// an unchanged menu after every position report.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Wanted is a menu the cockpit asked for, by tuning, reconnecting or
	// retrying. It is always sent, because that cockpit may have none.
	Wanted bool `json:"wanted,omitempty"`
	// Heard is the generation of the transmission the pilot had just heard
	// when this menu was decided, zero for a menu after anything else. It is
	// always sent too: it says whether the position wants those words read
	// back, and a menu withheld as unchanged would not say so.
	Heard uint64 `json:"heard,omitempty"`
}

// menuFingerprint identifies a position's offer to a flight.
func menuFingerprint(stationID string, menu contract.Menu) string {
	body, err := json.Marshal(menu)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte(stationID+"\x00"), body...))
	return hex.EncodeToString(sum[:12])
}

// Menu is what a role offers a flight by button, read from its state as it
// stands now. A module that offers none answers false.
func (r *Runner) Menu(ctx context.Context, module contract.Module, input contract.Input) (contract.Menu, uint64, bool, error) {
	menus, ok := module.(contract.Menus)
	if !ok || r == nil || r.store == nil {
		return contract.Menu{}, 0, false, nil
	}
	turn, err := r.standing(ctx, module, input)
	if err != nil {
		return contract.Menu{}, 0, false, err
	}
	menu, err := menus.Menu(ctx, turn)
	if err != nil {
		return contract.Menu{}, 0, false, fmt.Errorf("atc runtime: %s menu: %w", module.Definition().Role, err)
	}
	if err := menu.Validate(); err != nil {
		return contract.Menu{}, 0, false, err
	}
	written := strings.TrimSpace(input.Flight.Callsign)
	language := input.Flight.Language.Or()
	if !language.English() {
		// The pilot's own words in the language they chose, for the cockpit
		// to say; the English is still what is sent (pilot_language.go).
		menu.Items = saidIn(language, menu.Items)
	}
	// The cockpit speaks the sentence aloud, so the callsign is written as it
	// is said. The key is untouched, so the role still recognises what comes
	// back.
	callsigned := func(sentence, _ string) string { return sentence }
	if written != "" {
		whole := regexp.MustCompile(`\b` + regexp.QuoteMeta(written) + `\b`)
		callsigned = whole.ReplaceAllLiteralString
	}
	spoken := contract.RadioCallsign(r.telephony, written)
	heard := language.Callsign(r.telephony, written)
	menu.Items = spokenItems(menu.Items, func(item contract.MenuItem) contract.MenuItem {
		item.Sentence = runwaysSaid(contract.LanguageEnglish, callsigned(item.Sentence, spoken))
		if item.Said != "" {
			item.Said = runwaysSaid(language, callsigned(item.Said, heard))
		}
		return item
	})
	return menu, turn.StateVersion, true, nil
}

// spokenItems is the items with every sentence, an option's among them, put
// through say. The role's own items are left as they were.
func spokenItems(items []contract.MenuItem, say func(contract.MenuItem) contract.MenuItem) []contract.MenuItem {
	if len(items) == 0 {
		return items
	}
	out := make([]contract.MenuItem, len(items))
	for i, item := range items {
		item = say(item)
		item.Options = spokenItems(item.Options, say)
		out[i] = item
	}
	return out
}

// Menu is the hosted role's menu for an input.
func (h *Host) Menu(ctx context.Context, input contract.Input) (contract.Menu, uint64, bool, error) {
	module, ok := h.registry.Module(input.Station.Role)
	if !ok {
		return contract.Menu{}, 0, false, fmt.Errorf("atc runtime: no %s controller is hosted here", input.Station.Role)
	}
	return h.runner.Menu(ctx, module, input)
}

// publishMenu sends the position's menu as it stands after this input.
//
// After a turn it is best effort: the outcome is already published, and a menu
// that did not go out is replaced by the next one or by the cockpit asking
// again. For a menu request it is the whole of the work, so the caller returns
// the error and the request is retried.
func (w *Worker) publishMenu(ctx context.Context, envelope event.Envelope, input contract.Input) error {
	if input.Flight.ID == "" || input.Station.FrequencyHz == 0 {
		return nil
	}
	menu, version, offered, err := w.host.Menu(ctx, input)
	if err != nil || !offered {
		return err
	}
	fingerprint := menuFingerprint(input.Station.ID, menu)
	for i, item := range menu.Items {
		menu.Items[i] = varyPilotItem(input.EventID, item)
	}
	payload := MenuEvent{
		Role: input.Station.Role, FlightID: input.Flight.ID,
		StationID: input.Station.ID, StationName: input.Station.Name,
		FrequencyHz: input.Station.FrequencyHz, StateVersion: version,
		Menu: menu, At: w.now(),
		Fingerprint: fingerprint, Wanted: input.Kind == contract.InputMenuWanted,
	}
	if input.Delivery != nil && input.Delivery.Delivered {
		payload.Heard = input.Delivery.Generation
	}
	out, err := event.New(input.EventID+":menu", event.TypeControllerMenu, w.now(), payload)
	if err != nil {
		return err
	}
	out.FlightID = input.Flight.ID
	out.StationID = input.Station.ID
	out.Trace(envelope)
	if _, err := w.stream.Publish(ctx, ControllerMenuStream, out); err != nil {
		return err
	}
	if w.config.Menus != nil {
		// Best effort: without the record a press only reaches the seat whose
		// button it was.
		if err := w.config.Menus.KeepMenu(ctx, payload); err != nil {
			slog.Default().Debug("controller menu not kept", "role", input.Station.Role,
				"flight_id", input.Flight.ID, "error", err)
		}
	}
	return nil
}

// MenuSink keeps the newest menu each position offered each flight: what the
// cockpit was last sent for that seat.
type MenuSink interface {
	KeepMenu(ctx context.Context, menu MenuEvent) error
}
