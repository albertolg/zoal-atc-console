package dashboard

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
)

// Conversations is what was said on the radio, per flight.
type Conversations interface {
	Read(ctx context.Context, flightID string, limit int) ([]conversation.Entry, error)
}

// LineView is one thing said on a position's frequency.
type LineView struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Text     string    `json:"text"`
	Callsign string    `json:"callsign,omitempty"`
	Heard    bool      `json:"heard"`
}

// said is what was said on a position: its own transmissions, and the pilots'
// words on its frequency or answered by it.
func said(lines map[string][]conversation.Entry, at *positionAt, records map[string]flight.Record) []LineView {
	var out []LineView
	for flightID := range at.flights {
		entries := lines[flightID]
		answered := map[string]bool{}
		for _, entry := range entries {
			if entry.Kind == conversation.SpeakerATC && !entry.Overheard && ours(entry, at.view) {
				answered[entry.TurnID] = true
			}
		}
		callsign := records[flightID].Callsign
		for _, entry := range entries {
			if entry.Overheard {
				continue
			}
			switch {
			case entry.Kind == conversation.SpeakerATC && ours(entry, at.view):
				out = append(out, LineView{At: entry.At, Kind: "atc", Text: entry.Text, Callsign: callsign, Heard: entry.Delivered})
			case entry.Kind == conversation.SpeakerPilot &&
				(answered[entry.TurnID] || (entry.FrequencyHz != 0 && entry.FrequencyHz == at.view.FrequencyHz)):
				out = append(out, LineView{At: entry.At, Kind: "pilot", Text: entry.Text, Callsign: callsign, Heard: true})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > conversationShown {
		out = out[len(out)-conversationShown:]
	}
	return out
}

// ours is an ATC line said by this position: by station where the line
// records one, and otherwise by role and channel, for lines written before it
// did.
func ours(entry conversation.Entry, position PositionView) bool {
	if entry.Station != "" {
		return strings.EqualFold(entry.Station, position.ID)
	}
	return entry.SpokenBy == position.Role &&
		(entry.FrequencyHz == 0 || entry.FrequencyHz == position.FrequencyHz)
}

// FlightLineView is one line of a flight's conversation.
type FlightLineView struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	// Role and Station are the position that said an ATC line.
	Role        string               `json:"role,omitempty"`
	Station     string               `json:"station,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequency_hz,omitempty"`
	// Overheard is a line to or by another aircraft on this flight's
	// frequency; Other names that aircraft.
	Overheard bool   `json:"overheard,omitempty"`
	Other     string `json:"other,omitempty"`
	// Delivered is an ATC line the cockpit played.
	Delivered bool `json:"delivered,omitempty"`
}

// flightLinesShown is the most lines a flight's conversation carries.
const flightLinesShown = 400

// conversationOf is a flight's whole conversation as the route view carries it.
func (d *Dashboard) conversationOf(ctx context.Context, flightID string) []FlightLineView {
	if d.config.Conversations == nil {
		return nil
	}
	entries, err := d.config.Conversations.Read(ctx, flightID, flightLinesShown)
	if err != nil {
		return nil
	}
	var out []FlightLineView
	for _, entry := range conversation.Chronological(entries) {
		line := FlightLineView{
			At: entry.At, Kind: entry.Kind, Text: entry.Text, Station: entry.Station,
			FrequencyHz: entry.FrequencyHz, Overheard: entry.Overheard, Delivered: entry.Delivered,
		}
		switch {
		case entry.Overheard && entry.Kind == conversation.SpeakerPilot:
			// An overheard pilot line carries that aircraft's callsign here.
			line.Other = string(entry.SpokenBy)
		case entry.Overheard:
			line.Other = entry.AddressedTo
			line.Role = string(entry.SpokenBy)
		case entry.Kind == conversation.SpeakerATC:
			line.Role = string(entry.SpokenBy)
		}
		out = append(out, line)
	}
	if len(out) > flightLinesShown {
		out = out[len(out)-flightLinesShown:]
	}
	return out
}
