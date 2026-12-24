// Package dashboard is the read model behind the console's read-only board:
// the event flow, the surveillance pictures, the positions on line and each
// flight's route, assembled from shared state. It has no controller or
// delivery authority, and it knows nothing of HTTP: internal/web serves it.
package dashboard

import (
	"context"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

const (
	// RecentFlowLimit is how much of the event journal a snapshot carries.
	RecentFlowLimit    int64 = 200
	earliestFlowCursor       = "0-0"
)

// Pictures is every area's picture of the sky, read for the board.
type Pictures interface {
	Pictures(context.Context) ([]surveillance.Picture, error)
}

type Config struct {
	Instance string
	Roles    []contract.Role
	// Tails, Flights and Conversations feed the positions view: the controller
	// outcomes read without consuming them, who is flying, and what was said.
	// All optional; without Tails no position is shown.
	Tails         Tails
	Flights       Flights
	Conversations Conversations
	// Airports places an airport's positions on the map. Optional: without it
	// a position is drawn where the pilots it works are.
	Airports contract.Airports
	// Areas draws the airspace a position owns. Optional.
	Areas Areas
	// Charts draws airports under the traffic. Optional.
	Charts Charts
	// Tuned is the position a connected pilot reaches on the frequency they
	// are tuned to, so it is on the board before it has said anything.
	// Optional.
	Tuned Tuned
	// Handoffs says who each pilot was last sent to, so the position expecting
	// them is on the board before they call. Optional.
	Handoffs Handoffs
	// Plans, Strips, Fixes, Declination and Trails feed the route view: what a
	// flight filed and was cleared, where its procedures' fixes are, which way
	// is north, and where it has been. All optional; the route view draws
	// whichever it has.
	Plans       contract.FlightPlans
	Strips      contract.Strips
	Fixes       contract.Fixes
	Declination contract.Declination
	Trails      Trails
	// ControllerPlans is what each position intends for a flight next.
	// Optional.
	ControllerPlans ControllerPlans
	// Telephony says a flight's callsign the way it is said on the radio.
	// Optional.
	Telephony contract.Telephony
}

// Areas is the published airspace of one facility's positions for a role: each
// volume's outline as [latitude, longitude] points, with its floor and
// ceiling.
type Areas interface {
	Area(ctx context.Context, facility string, role contract.Role) ([]AreaVolume, error)
}

// AreaVolume is one published volume of a position's airspace.
type AreaVolume struct {
	FloorFt   float64      `json:"floor_ft"`
	CeilingFt float64      `json:"ceiling_ft"`
	Points    [][2]float64 `json:"points"`
}

// Tuned answers who a pilot calling on the frequency they are tuned to would
// reach: routing's own answer, custody first.
type Tuned interface {
	Tuned(ctx context.Context, record flight.Record) (contract.StationView, bool, error)
}

// Handoffs is the handoff record activation keeps per flight.
type Handoffs interface {
	HandedTo(ctx context.Context, flightID string) (contract.Role, bool, error)
	HandedStation(ctx context.Context, flightID string) (string, bool, error)
	HandedChannel(ctx context.Context, flightID string) (contract.FrequencyHz, bool, error)
}

// Dashboard answers what the board shows. Every method is a read.
type Dashboard struct {
	flow     event.FlowSource
	pictures Pictures
	config   Config
}

func New(flow event.FlowSource, pictures Pictures, cfg Config) (*Dashboard, error) {
	if flow == nil || pictures == nil {
		return nil, fmt.Errorf("dashboard: event flow and surveillance picture sources are required")
	}
	dash := &Dashboard{
		flow: flow, pictures: pictures,
		config: Config{
			Instance: cfg.Instance,
			Roles:    append([]contract.Role(nil), cfg.Roles...),
			Tails:    cfg.Tails, Flights: cfg.Flights, Conversations: cfg.Conversations,
			Airports: cfg.Airports, Areas: cfg.Areas, Handoffs: cfg.Handoffs, Charts: cfg.Charts, Tuned: cfg.Tuned,
			Plans: cfg.Plans, Strips: cfg.Strips, Fixes: cfg.Fixes, Declination: cfg.Declination, Trails: cfg.Trails,
			ControllerPlans: cfg.ControllerPlans, Telephony: cfg.Telephony,
		},
	}
	return dash, nil
}

type Counts struct {
	ConnectedParticipants int `json:"connected_participants"`
	StaleParticipants     int `json:"stale_participants"`
	NonParticipants       int `json:"non_participants"`
	Unknown               int `json:"unknown"`
	Total                 int `json:"total"`
}

type Snapshot struct {
	GeneratedAt time.Time              `json:"generated_at"`
	Instance    string                 `json:"instance"`
	Roles       []contract.Role        `json:"roles"`
	EventTypes  []event.Type           `json:"event_types"`
	Counts      Counts                 `json:"counts"`
	Pictures    []surveillance.Picture `json:"pictures"`
	RecentFlow  []event.FlowRecord     `json:"recent_flow"`
	FlowCursor  string                 `json:"flow_cursor,omitempty"`
}

// Snapshot is the whole picture at once: every area's tracks, counted, and
// the newest flowLimit entries of the event journal (none for zero).
func (d *Dashboard) Snapshot(ctx context.Context, flowLimit int64) (Snapshot, error) {
	pictures, err := d.pictures.Pictures(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	var flow []event.FlowRecord
	if flowLimit > 0 {
		flow, err = d.flow.RecentFlow(ctx, flowLimit)
		if err != nil {
			return Snapshot{}, err
		}
	}
	snapshot := Snapshot{
		GeneratedAt: time.Now().UTC(), Instance: d.config.Instance,
		Roles:      append([]contract.Role(nil), d.config.Roles...),
		EventTypes: event.KnownTypes(),
		Pictures:   pictures,
		RecentFlow: flow,
	}
	if len(flow) > 0 {
		snapshot.FlowCursor = flow[len(flow)-1].EntryID
	}
	// A reporter is filed into every area within reach of it, so the same
	// aircraft is on several pictures. It is counted once, as its newest
	// report has it.
	for _, track := range surveillance.Latest(pictures, snapshot.GeneratedAt,
		surveillance.DefaultParticipantFreshness, surveillance.DefaultCoast) {
		snapshot.Counts.Total++
		switch track.Class {
		case contract.TrackParticipant:
			if track.Connected {
				snapshot.Counts.ConnectedParticipants++
			} else {
				snapshot.Counts.StaleParticipants++
			}
		case contract.TrackStaleParticipant:
			snapshot.Counts.StaleParticipants++
		case contract.TrackNonParticipant:
			snapshot.Counts.NonParticipants++
		default:
			snapshot.Counts.Unknown++
		}
	}
	return snapshot, nil
}

// ReadFlow follows the event journal after a cursor, blocking up to block for
// something new. It reads without a consumer group: watching never takes work
// from a worker.
func (d *Dashboard) ReadFlow(ctx context.Context, after string, count int64, block time.Duration) ([]event.FlowRecord, error) {
	return d.flow.ReadFlow(ctx, after, count, block)
}

// FollowFrom is where a follower of the journal starts after a snapshot: the
// newest entry the snapshot carried, or the very beginning when it carried
// none.
func FollowFrom(snapshot Snapshot) string {
	if snapshot.FlowCursor != "" {
		return snapshot.FlowCursor
	}
	return earliestFlowCursor
}

// MovesThePicture reports whether any of records changed a surveillance
// picture, so a follower holding a snapshot needs a new one.
func MovesThePicture(records []event.FlowRecord) bool {
	for _, record := range records {
		if record.Event.Type == event.TypeWorldTrackChanged {
			return true
		}
	}
	return false
}
