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
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// MenuFence answers whether a menu goes to the cockpit, for the slot it keeps
// menus in (one per flight, role and channel), and records it when it does.
// One decided before the last sent to the slot does not: it is out of date.
// One offering what the slot was last sent (atcruntime.MenuEvent.Fingerprint)
// does not either, unless the cockpit asked for it (Wanted) or it follows
// something the pilot heard (Heard).
type MenuFence interface {
	Send(ctx context.Context, menu atcruntime.MenuEvent) (bool, error)
}

type MenuCarrierConfig struct {
	Consumer string
	event.Pace
	Now func() time.Time
	// Fence drops a menu decided before the last one sent to its slot, and one
	// the cockpit already has. Two consoles carry menus side by side, and the
	// cockpit takes any position's menu for a channel over another's whatever
	// its revision. Without a fence every menu is sent.
	Fence MenuFence
}

// MenuCarrier sends every position's menu to the aircraft it is for.
//
// It decides nothing: the position chose what to offer and in what order. A
// menu is sent with no epoch, because it is not a clearance and a pilot who
// reconnected wants the buttons back.
type MenuCarrier struct {
	stream event.Stream
	config MenuCarrierConfig
	log    *slog.Logger
}

func NewMenuCarrier(stream event.Stream, cfg MenuCarrierConfig, log *slog.Logger) (*MenuCarrier, error) {
	if stream == nil {
		return nil, fmt.Errorf("panel: menu carrier needs an event stream")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("panel: menu carrier consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(16)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &MenuCarrier{stream: stream, config: cfg, log: log}, nil
}

// menuLanes is how many aircraft's menus are carried at once. Every decision
// about every aircraft offers a menu again, and most are withheld.
const menuLanes = 16

func (c *MenuCarrier) Run(ctx context.Context) error {
	var late event.Late
	return (&event.Subscription{
		Stream: atcruntime.ControllerMenuStream, Group: MenuCarrierGroup,
		Consumer: c.config.Consumer, Pace: c.config.Pace, Log: c.log,
	}).FollowByFlight(ctx, c.stream, menuLanes, func(envelope *event.Envelope) string { return envelope.FlightID },
		func(ctx context.Context, deliveries []event.Delivery) error {
			err := event.Each(c.Process)(ctx, deliveries)
			now := time.Now()
			late.Finished(deliveries, now)
			late.Say(now, c.log, "call buttons are late: positions' menus waited to be sent")
			return err
		})
}

// MenuEvent is the pushed event the cockpit draws its call buttons from. The
// client caches gui events by name and keeps the menus it is sent by channel,
// so it shows the one for the radio it is tuned to.
const MenuEvent = "pilot_menu"

const MenuCarrierGroup = "panel-menus"

// PilotMenu is the pilot_menu frame's payload: one position's menu for one
// flight, as the cockpit draws it and as the console's own cockpit reads it
// (internal/aipilot).
type PilotMenu struct {
	FrequencyHz     contract.FrequencyHz `json:"frequencyHz"`
	Role            contract.Role        `json:"role"`
	Station         string               `json:"station,omitempty"`
	StationName     string               `json:"stationName,omitempty"`
	Revision        uint64               `json:"revision"`
	NextFrequencyHz contract.FrequencyHz `json:"nextFrequencyHz,omitempty"`
	Items           []PilotMenuItem      `json:"items"`
}

type PilotMenuItem struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Sentence string `json:"sentence,omitempty"`
	Said     string `json:"said,omitempty"`
	Readback bool   `json:"readback,omitempty"`
	// Expected is the call a pilot flying a normal flight would make now
	// (contract.MenuItem.Expected). Additive: a cockpit that does not read
	// it draws the menu as before.
	Expected bool            `json:"expected,omitempty"`
	Datalink bool            `json:"datalink,omitempty"`
	Options  []PilotMenuItem `json:"options,omitempty"`
}

func viewOfItem(item contract.MenuItem) PilotMenuItem {
	view := PilotMenuItem{Key: item.Key, Label: item.Label, Sentence: item.Sentence, Said: item.Said,
		Readback: item.Readback, Expected: item.Expected, Datalink: item.Datalink}
	for _, option := range item.Options {
		view.Options = append(view.Options, viewOfItem(option))
	}
	return view
}

// ViewOfMenu is a position's menu as the pilot_menu frame carries it.
func ViewOfMenu(menu atcruntime.MenuEvent) PilotMenu {
	view := PilotMenu{
		FrequencyHz: menu.FrequencyHz, Role: menu.Role,
		Station: menu.StationID, StationName: menu.StationName,
		Revision: menu.StateVersion, NextFrequencyHz: menu.Menu.NextFrequencyHz,
		Items: make([]PilotMenuItem, 0, len(menu.Menu.Items)),
	}
	for _, item := range menu.Menu.Items {
		view.Items = append(view.Items, viewOfItem(item))
	}
	return view
}

func (c *MenuCarrier) Process(ctx context.Context, delivery event.Delivery) error {
	envelope := delivery.Event
	var menu atcruntime.MenuEvent
	if envelope.Type != event.TypeControllerMenu ||
		json.Unmarshal(envelope.Payload, &menu) != nil || menu.FlightID == "" {
		return c.stream.Ack(ctx, atcruntime.ControllerMenuStream, MenuCarrierGroup, delivery.EntryID)
	}
	if c.config.Fence != nil {
		send, err := c.config.Fence.Send(ctx, menu)
		switch {
		case err != nil:
			// Sent anyway: a menu out of order may show a wrong button, but a
			// menu not sent leaves none.
			c.log.Warn("menu sent without its order checked", "flight_id", menu.FlightID, "error", err)
		case !send:
			// Not logged: an unchanged menu is withheld on most turns.
			return c.stream.Ack(ctx, atcruntime.ControllerMenuStream, MenuCarrierGroup, delivery.EntryID)
		}
	}
	body, err := json.Marshal(ViewOfMenu(menu))
	if err != nil {
		return c.stream.Ack(ctx, atcruntime.ControllerMenuStream, MenuCarrierGroup, delivery.EntryID)
	}
	out, err := gateway.NewMenuEnvelope(
		"menu:"+menu.FlightID+":"+string(menu.Role)+":"+envelope.ID+":"+strconv.FormatUint(menu.StateVersion, 10),
		c.config.Now(), menu.FlightID, wire.NewGUIEvent(MenuEvent, body), menu.Heard)
	if err != nil {
		c.log.Warn("menu not sent to the cockpit", "flight_id", menu.FlightID, "error", err)
		return c.stream.Ack(ctx, atcruntime.ControllerMenuStream, MenuCarrierGroup, delivery.EntryID)
	}
	out.Trace(envelope)
	if _, err := c.stream.Publish(ctx, gateway.EgressStream(menu.FlightID), out); err != nil {
		return err
	}
	// Which console sent which position's menu at which revision. The cockpit
	// takes a different position's menu for a channel whatever its revision, so
	// this log is where a menu flipping between two positions can be diagnosed.
	if !flight.Simulated(menu.FlightID) {
		c.log.Debug("menu sent to the cockpit", "flight_id", menu.FlightID, "role", menu.Role,
			"station", menu.StationID, "frequency_hz", int64(menu.FrequencyHz), "revision", menu.StateVersion,
			"items", len(menu.Menu.Items), "menu_event", envelope.ID, "decided_at", menu.At,
			"wanted", menu.Wanted, "fingerprint", menu.Fingerprint)
	}
	return c.stream.Ack(ctx, atcruntime.ControllerMenuStream, MenuCarrierGroup, delivery.EntryID)
}
