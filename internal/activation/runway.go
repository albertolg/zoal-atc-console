package activation

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// RunwayGroup is the consumer group carrying a field's runway change.
const RunwayGroup = "activation-runway"

// followRunwayChanges carries a field turning its runways round to the
// controllers working aircraft there.
func (w *Worker) followRunwayChanges(ctx context.Context) error {
	return (&event.Subscription{
		Stream: runwayinuse.ChangedStream, Group: RunwayGroup,
		Consumer: w.config.Consumer + "-runway", Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Turned))
}

// Turned puts one runway change in front of every role working an aircraft
// from that field: a world change of kind contract.WorldRunwayChanged, with
// the world as it is, so the role weighs the runway it gave against the one
// the field now uses on the spot.
//
// The field decides once, and every role still decides for its aircraft: a
// flow publishes several runways for an operation, and which one this
// aircraft now gets is the role's own question, asked the way it asks it on
// every report. So this changes when a role looks, never what it sees.
//
// Only roles whose last facility for the flight is the field hear it; a
// centre working an arrival into it finds out at the next report, as before.
// The event ID is the change's and the flight's, so two consoles carrying one
// change produce one input per role. On each channel one of them is marked to
// tell everybody tuned there (chooseAnnouncers).
func (w *Worker) Turned(ctx context.Context, delivery event.Delivery) error {
	stream := runwayinuse.ChangedStream
	ack := func() error { return w.stream.Ack(ctx, stream, RunwayGroup, delivery.EntryID) }
	if delivery.Event.Type != event.TypeFieldRunwayChanged {
		return ack()
	}
	var change runwayinuse.Change
	if err := json.Unmarshal(delivery.Event.Payload, &change); err != nil || strings.TrimSpace(change.Airport) == "" {
		return ack()
	}
	records, err := w.facts.flights.List(ctx)
	if err != nil {
		return err
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	var inputs []contract.Input
	for _, record := range records {
		if strings.TrimSpace(record.ID) == "" {
			continue
		}
		roles, err := w.interest.Roles(ctx, record.ID)
		if err != nil {
			return err
		}
		for _, role := range roles {
			facility, known, err := w.interest.Facility(ctx, record.ID, role)
			if err != nil {
				return err
			}
			if !known || !strings.EqualFold(strings.TrimSpace(facility), change.Airport) {
				continue
			}
			input, ready, err := w.facts.assemble(ctx, record.ID, role)
			if err != nil {
				return err
			}
			if !ready {
				continue
			}
			input.EventID = delivery.Event.ID + ":" + record.ID + ":" + string(role)
			input.Kind = contract.InputWorldChanged
			input.OccurredAt = change.At
			input.WorldEvent = &contract.WorldEvent{
				Kind:   contract.WorldRunwayChanged,
				Detail: change.Airport + " " + change.From + " to " + change.To,
			}
			inputs = append(inputs, input)
		}
	}
	chooseAnnouncers(inputs)
	for _, input := range inputs {
		if err := w.publish(ctx, input, delivery.Event); err != nil {
			return err
		}
	}
	return ack()
}

// announcing is the positions that tell their frequency the field has turned
// round (#1237): the ones whose words are about its runways. Delivery amends
// a departure procedure aircraft by aircraft, and says nothing to everybody.
var announcing = map[contract.Role]bool{
	contract.RoleGround: true, contract.RoleTower: true, contract.RoleApproach: true,
}

// chooseAnnouncers marks, for each channel, the one input through which the
// position working it tells everybody tuned there: the first aircraft, by
// flight ID and then by role, that is tuned to it. Every aircraft on the
// channel hears what is said to that one. A channel two seats share is one
// channel and hears it once, and two consoles carrying one change choose the
// same aircraft, because they choose from the same facts in the same order.
func chooseAnnouncers(inputs []contract.Input) {
	told := map[contract.FrequencyHz]bool{}
	for index := range inputs {
		input := &inputs[index]
		if !announcing[input.Station.Role] || !input.OnFrequency() || told[input.Station.FrequencyHz] {
			continue
		}
		told[input.Station.FrequencyHz] = true
		input.WorldEvent.Announce = true
	}
}
