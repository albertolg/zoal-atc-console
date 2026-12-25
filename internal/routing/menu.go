package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// MenuRequestStream is the cockpit asking for the calls it can make by button
// on the channel it is tuned to (docs/architecture/pilot-menu.md).
const MenuRequestStream = "menu-requested"

// MenuRequest is one such ask. The radio is the one the gateway stamped when it
// arrived, which is the channel the pilot is on now.
type MenuRequest struct {
	FlightID  string            `json:"flight_id"`
	RequestID string            `json:"request_id"`
	Radio     turn.RadioCapture `json:"radio"`
	At        time.Time         `json:"at"`
}

// NewMenuRequest is the envelope a menu request travels in.
func NewMenuRequest(request MenuRequest) (event.Envelope, error) {
	if strings.TrimSpace(request.FlightID) == "" || strings.TrimSpace(request.RequestID) == "" {
		return event.Envelope{}, fmt.Errorf("routing: a menu request needs a flight and an id")
	}
	envelope, err := event.New(request.RequestID, event.TypeMenuRequested, request.At, request)
	if err != nil {
		return event.Envelope{}, err
	}
	envelope.FlightID = request.FlightID
	envelope.CorrelationID = request.RequestID
	return envelope, nil
}

// pressedFor is the position a pressed call goes to, and that position's key
// for it (Directory.Pressed, SameCall). The station is the one the same words
// spoken would reach.
func (w *Worker) pressedFor(ctx context.Context, completed turn.Completed, station contract.StationView) (contract.StationView, string) {
	key := strings.TrimSpace(completed.Selection)
	if completed.Source != turn.SourceMenu {
		return station, key
	}
	drawn := w.directory.Pressed(ctx, station, contract.Role(strings.TrimSpace(completed.SelectionRole)))
	if drawn.ID == station.ID || w.menus == nil {
		return drawn, key
	}
	pressed, found, err := w.menus.OfferedMenu(ctx, completed.FlightID, drawn.Role, drawn.ID)
	if err != nil || !found {
		return drawn, key
	}
	calling, found, err := w.menus.OfferedMenu(ctx, completed.FlightID, station.Role, station.ID)
	if err != nil || !found {
		return drawn, key
	}
	theirs, same := SameCall(pressed, calling, key)
	if !same {
		return drawn, key
	}
	w.log.Info("a call two seats offered reaches the seat being called",
		"flight_id", completed.FlightID, "drawn_by", drawn.ID, "calling", station.ID,
		"key", key, "their_key", theirs)
	return station, theirs
}

// sharing is every position working the station's channel (Directory.Sharing).
func (w *Worker) sharing(ctx context.Context, station contract.StationView) []contract.StationView {
	return w.directory.Sharing(ctx, station)
}

// Pressed is the position a call made by button goes to: the role whose menu
// drew the button, where that role works the same channel at the same field
// as the position the call would otherwise reach. A button is a role's own
// key, and on a channel two roles share, such as Tower working ground control at
// a field that publishes no Ground, the other role would not recognise it. A
// role that is not on this channel leaves the answer as it was, so a press is
// never sent somewhere the pilot is not tuned.
func (d *Directory) Pressed(ctx context.Context, station contract.StationView, role contract.Role) contract.StationView {
	if role == "" || role == station.Role || role.Validate() != nil {
		return station
	}
	return d.SentTo(ctx, station, role)
}

// Sharing is every position working a station's channel at its field: the
// station itself first, and any other role combined onto the same channel.
func (d *Directory) Sharing(ctx context.Context, station contract.StationView) []contract.StationView {
	sharing := []contract.StationView{station}
	stations, err := d.At(ctx, station.Facility)
	if err != nil {
		return sharing
	}
	for _, other := range stations {
		if other.FrequencyHz == station.FrequencyHz && other.Role != station.Role {
			sharing = append(sharing, other)
		}
	}
	return sharing
}

func selection(completed turn.Completed, key string) *contract.Selection {
	if completed.Source != turn.SourceMenu || key == "" {
		return nil
	}
	return &contract.Selection{Key: key}
}

// menuRequests puts each request in front of the position the pilot would be
// calling on that channel, the same answer a transcript on it gets. Read on the
// assignment loop's tick, as refusals are, and best effort: an unanswered
// request is asked again the next time the cockpit tunes, connects or presses.
func (w *Worker) menuRequests(ctx context.Context) error {
	deliveries, err := w.stream.ReadNew(ctx, MenuRequestStream, ConsumerGroup,
		w.config.Consumer, w.config.BatchSize, time.Millisecond)
	if err != nil {
		return err
	}
	for _, delivery := range deliveries {
		if err := w.menuRequest(ctx, delivery.Event); err != nil {
			w.log.Warn("menu request not carried", "flight_id", delivery.Event.FlightID, "error", err)
		}
		if err := w.stream.Ack(ctx, MenuRequestStream, ConsumerGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) menuRequest(ctx context.Context, envelope event.Envelope) error {
	var request MenuRequest
	if err := json.Unmarshal(envelope.Payload, &request); err != nil || request.FlightID == "" {
		return nil
	}
	channel := request.Radio.FrequencyHz
	if channel == 0 {
		return nil
	}
	record, _, err := w.flights.Get(ctx, request.FlightID)
	if err != nil {
		return err
	}
	station, ok, err := w.directory.Calling(ctx, w.handoffs, request.FlightID, record.AirportID, channel, record.Ownship)
	if err != nil || !ok {
		return err
	}
	at := request.At
	if at.IsZero() {
		at = w.config.Now()
	}
	world := w.picture(ctx, record)
	// Every role on the channel, so a pilot on a shared one sees what each
	// would take, such as both "clear of the runway" and "taxi to the gate"
	// after landing on a tower that works ground control.
	for _, position := range w.sharing(ctx, station) {
		input := contract.Input{
			EventID:    request.RequestID + ":menu:" + string(position.Role),
			Kind:       contract.InputMenuWanted,
			OccurredAt: at,
			Flight: contract.FlightView{
				ID: request.FlightID, Callsign: record.Callsign,
				ActiveFrequencyHz: channel, TurnsCaptured: record.TurnsCaptured,
				Language: record.Language, Datalink: record.Can(wire.CapabilityDatalink),
			},
			Station:    position,
			World:      world,
			MenuWanted: &contract.MenuWanted{},
		}
		out, err := atcruntime.NewControllerInputEnvelope(input)
		if err != nil {
			return err
		}
		out.CorrelationID = request.RequestID
		if _, err := w.stream.Publish(ctx, atcruntime.InputStreamFor(position.Role, out.FlightID), out); err != nil {
			return err
		}
	}
	return nil
}
