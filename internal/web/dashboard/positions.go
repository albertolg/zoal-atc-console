package dashboard

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// The positions view: which controller positions are working, the aircraft in
// their range, and what was said on them.
//
// A position is online while it has spoken to a connected pilot lately, read
// from the controller outcome streams without joining a consumer group:
// the dashboard watches, it never takes work. "In range" is the radar picture
// around the flights a position is working, within a range sized for its role.

// Flights is who is flying, joined with whether their aircraft is connected.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

const (
	// onlineWindow is how long after its last decision a position is still
	// shown as working.
	onlineWindow = 20 * time.Minute
	// conversationShown is the most lines a position shows.
	conversationShown = 120
)

// rangeNM is how far around the flights it works a position's traffic is
// shown, by role.
func rangeNM(role contract.Role) float64 {
	switch role {
	case contract.RoleDelivery, contract.RoleGround:
		return 5
	case contract.RoleTower:
		return 15
	case contract.RoleDeparture, contract.RoleApproach:
		return 50
	case contract.RoleOceanic:
		return 400
	default:
		return 200
	}
}

// PositionsView is everything the positions page shows.
type PositionsView struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Positions   []PositionView `json:"positions"`
	// Aircraft is everything on the radar, participants and other traffic,
	// for the map.
	Aircraft []TrafficView `json:"aircraft"`
}

// PositionView is one controller position.
type PositionView struct {
	ID          string               `json:"id"`
	Role        contract.Role        `json:"role"`
	Facility    string               `json:"facility,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequency_hz,omitempty"`
	LastActive  time.Time            `json:"last_active"`
	// Connected is a position working at least one pilot whose aircraft is
	// connected now; those positions are listed first.
	Connected bool `json:"connected"`
	// Latitude and Longitude place the position on the map: its airport, or
	// for an enroute position the pilots it works, because a centre's
	// published area has no single point.
	Latitude  float64 `json:"lat,omitempty"`
	Longitude float64 `json:"lon,omitempty"`
	// Area is the airspace the position owns, as published.
	Area [][][2]float64 `json:"area,omitempty"`
	// Volumes are the same airspace with its vertical limits, volume by
	// volume, for the profile: a terminal area published in tiers is a
	// stepped shape seen from the side, which the outline on the map is not.
	Volumes []AreaVolume `json:"volumes,omitempty"`
	// Expecting is a position a pilot has been handed to and has not yet
	// called: on the board, faded, until they check in.
	Expecting bool `json:"expecting,omitempty"`
	// Listening is a position a connected pilot is tuned to that has not
	// spoken to them yet: the controller they would reach if they keyed up.
	Listening    bool          `json:"listening,omitempty"`
	Flights      []FlightView  `json:"flights"`
	Traffic      []TrafficView `json:"traffic"`
	Conversation []LineView    `json:"conversation"`
}

// FlightView is a pilot a position is working.
type FlightView struct {
	ID          string               `json:"id"`
	Callsign    string               `json:"callsign,omitempty"`
	Type        string               `json:"type,omitempty"`
	Connected   bool                 `json:"connected"`
	FrequencyHz contract.FrequencyHz `json:"frequency_hz,omitempty"`
	Latitude    float64              `json:"lat"`
	Longitude   float64              `json:"lon"`
	AltitudeFt  float64              `json:"alt_ft"`
	Groundspeed float64              `json:"gs_kts"`
	HeadingDeg  float64              `json:"hdg"`
	OnGround    bool                 `json:"on_ground"`
	Airport     string               `json:"airport,omitempty"`
	Squawk      string               `json:"squawk,omitempty"`
}

type positionAt struct {
	view    PositionView
	flights map[string]bool
}

// Positions is the strip board: every position on line, the pilots it works,
// the traffic around them and what was said on its frequency.
func (d *Dashboard) Positions(ctx context.Context) (PositionsView, error) {
	view := PositionsView{GeneratedAt: time.Now().UTC()}
	if d.config.Tails == nil {
		return view, nil
	}
	since := view.GeneratedAt.Add(-onlineWindow)
	found := map[string]*positionAt{}
	// The channel a position last spoke on, from anywhere in the stream: a
	// position quiet for the last few minutes still has a frequency.
	channels := map[string]contract.FrequencyHz{}
	for _, role := range contract.Roles {
		outcomes, err := d.outcomes(ctx, role)
		if err != nil {
			return view, err
		}
		for _, entry := range outcomes {
			outcome := entry.outcome
			if outcome.StationID == "" || outcome.FlightID == "" {
				continue
			}
			key := string(outcome.Role) + "\x1f" + outcome.StationID
			if tx := outcome.Outcome.Transmission; tx != nil && tx.FrequencyHz != 0 {
				channels[key] = tx.FrequencyHz
			}
			if entry.at.Before(since) {
				continue
			}
			if outcome.Outcome.Transmission == nil {
				// Watching an aircraft is not working it. Every role observes
				// every flight it has state about, and Tower deciding in
				// silence that a taxiing aircraft is not its business put
				// ZUUU Tower on the board for a pilot who never called it.
				// A position is on line for a pilot once it has spoken to them.
				continue
			}
			at := found[key]
			if at == nil {
				at = &positionAt{view: PositionView{
					ID: outcome.StationID, Role: outcome.Role, Facility: outcome.Facility,
				}, flights: map[string]bool{}}
				found[key] = at
			}
			at.flights[outcome.FlightID] = true
			if entry.at.After(at.view.LastActive) {
				at.view.LastActive = entry.at
			}
		}
	}
	for key, at := range found {
		at.view.FrequencyHz = channels[key]
	}

	pictures, err := d.pictures.Pictures(ctx)
	if err != nil {
		return view, err
	}
	tracks := surveillance.Latest(pictures, view.GeneratedAt,
		surveillance.DefaultParticipantFreshness, surveillance.DefaultCoast)
	records := map[string]flight.Record{}
	lines := map[string][]conversation.Entry{}
	for _, at := range found {
		for flightID := range at.flights {
			record, known := records[flightID]
			if !known && d.config.Flights != nil {
				if got, ok, err := d.config.Flights.Get(ctx, flightID); err == nil && ok {
					record = got
					records[flightID] = got
				}
			}
			if _, read := lines[flightID]; !read && d.config.Conversations != nil {
				said, _ := d.config.Conversations.Read(ctx, flightID, 400)
				lines[flightID] = said
			}
			if record.ID == "" {
				continue
			}
			at.view.Connected = at.view.Connected || record.Connected
			at.view.Flights = append(at.view.Flights, flightView(record))
		}
		sort.Slice(at.view.Flights, func(i, j int) bool { return at.view.Flights[i].Callsign < at.view.Flights[j].Callsign })
		at.view.Traffic = traffic(tracks, at.view.Flights, rangeNM(at.view.Role), func(flightID string) string {
			if flightID == "" {
				return ""
			}
			record, known := records[flightID]
			if !known && d.config.Flights != nil {
				if got, ok, err := d.config.Flights.Get(ctx, flightID); err == nil && ok {
					record, records[flightID] = got, got
				}
			}
			return squawk(record.Ownship.SquawkCode)
		})
		if !at.view.Connected {
			// Only positions a connected pilot is talking to: a flight that
			// has gone leaves its controllers' strips with it.
			continue
		}
		at.view.Latitude, at.view.Longitude = d.placed(ctx, at.view)
		at.view.Area, at.view.Volumes = d.area(ctx, at.view)
		at.view.Conversation = said(lines, at, records)
		view.Positions = append(view.Positions, at.view)
	}
	// Every connected pilot on the radar, not only those a position has
	// spoken to, so the controller they are tuned to is on the board too.
	for _, track := range tracks {
		if _, known := records[track.FlightID]; track.FlightID == "" || known || d.config.Flights == nil {
			continue
		}
		if got, ok, err := d.config.Flights.Get(ctx, track.FlightID); err == nil && ok {
			records[track.FlightID] = got
		}
	}
	expected := d.expecting(ctx, found, records)
	view.Positions = append(view.Positions, expected...)
	view.Positions = append(view.Positions, d.listening(ctx, found, expected, records)...)
	view.Positions = oneStripEach(view.Positions)
	// Positions working a connected pilot first, then the most recently active.
	sort.SliceStable(view.Positions, func(i, j int) bool {
		left, right := view.Positions[i], view.Positions[j]
		if left.Connected != right.Connected {
			return left.Connected
		}
		return left.LastActive.After(right.LastActive)
	})
	for _, track := range tracks {
		if _, known := records[track.FlightID]; track.FlightID == "" || known || d.config.Flights == nil {
			continue
		}
		if got, ok, err := d.config.Flights.Get(ctx, track.FlightID); err == nil && ok {
			records[track.FlightID] = got
		}
	}
	view.Aircraft = everything(tracks, records)
	d.routes(ctx, view.Aircraft)
	return view, nil
}

func flightView(record flight.Record) FlightView {
	own := record.Ownship
	return FlightView{
		ID: record.ID, Callsign: record.Callsign, Type: record.AircraftType,
		Connected: record.Connected, FrequencyHz: record.ActiveFrequencyHz,
		Latitude: own.LatitudeDeg, Longitude: own.LongitudeDeg, AltitudeFt: own.AltitudeFtMSL,
		Groundspeed: own.GroundspeedKts, HeadingDeg: own.HeadingDeg, OnGround: own.OnGround,
		Airport: record.AirportID, Squawk: squawk(own.SquawkCode),
	}
}

// squawk is a transponder code as it is written, four digits.
func squawk(code int) string {
	if code <= 0 {
		return ""
	}
	return fmt.Sprintf("%04d", code)
}

// placed is where a position goes on the map.
func (d *Dashboard) placed(ctx context.Context, view PositionView) (float64, float64) {
	if d.config.Airports != nil && view.Role != contract.RoleCenter && view.Role != contract.RoleOceanic {
		if airport, found, err := d.config.Airports.Airport(ctx, view.Facility); err == nil && found &&
			(airport.LatitudeDeg != 0 || airport.LongitudeDeg != 0) {
			return airport.LatitudeDeg, airport.LongitudeDeg
		}
	}
	var latitude, longitude float64
	var n int
	for _, f := range view.Flights {
		if f.Latitude == 0 && f.Longitude == 0 {
			continue
		}
		latitude += f.Latitude
		longitude += f.Longitude
		n++
	}
	if n == 0 {
		return 0, 0
	}
	return latitude / float64(n), longitude / float64(n)
}

// area is the airspace a position owns, where the dataset publishes one: the
// outlines for the map, each footprint once, and the volumes for the profile.
func (d *Dashboard) area(ctx context.Context, view PositionView) ([][][2]float64, []AreaVolume) {
	if d.config.Areas == nil || view.Facility == "" {
		return nil, nil
	}
	volumes, err := d.config.Areas.Area(ctx, view.Facility, view.Role)
	if err != nil {
		return nil, nil
	}
	seen := map[string]bool{}
	var outlines [][][2]float64
	for _, volume := range volumes {
		if len(volume.Points) == 0 {
			continue
		}
		// Stacked volumes share a footprint; the map draws it once.
		key := fmt.Sprintf("%.4f|%.4f|%d", volume.Points[0][0], volume.Points[0][1], len(volume.Points))
		if seen[key] {
			continue
		}
		seen[key] = true
		outlines = append(outlines, volume.Points)
	}
	return outlines, volumes
}

// expecting is every position a connected pilot has been handed to and has
// not yet heard from: the controller they are about to call.
func (d *Dashboard) expecting(ctx context.Context, found map[string]*positionAt, records map[string]flight.Record) []PositionView {
	if d.config.Handoffs == nil {
		return nil
	}
	var out []PositionView
	for flightID, record := range records {
		if !record.Connected {
			continue
		}
		stationID, handed, err := d.config.Handoffs.HandedStation(ctx, flightID)
		if err != nil || !handed || stationID == "" {
			continue
		}
		role, known, err := d.config.Handoffs.HandedTo(ctx, flightID)
		if err != nil || !known {
			continue
		}
		if at := found[string(role)+"\x1f"+stationID]; at != nil && at.flights[flightID] {
			continue // already working them
		}
		channel, _, _ := d.config.Handoffs.HandedChannel(ctx, flightID)
		view := PositionView{
			ID: stationID, Role: role, Facility: contract.StationFacility(stationID),
			FrequencyHz: channel, Connected: true, Expecting: true,
			Flights: []FlightView{flightView(record)},
		}
		view.Latitude, view.Longitude = d.placed(ctx, view)
		view.Area, view.Volumes = d.area(ctx, view)
		out = append(out, view)
	}
	return out
}

// listening is the position each connected pilot would reach on the
// frequency they are tuned to, where no position on the board already works
// them there: the controller on that channel, waiting for the call.
func (d *Dashboard) listening(ctx context.Context, found map[string]*positionAt, expected []PositionView, records map[string]flight.Record) []PositionView {
	if d.config.Tuned == nil {
		return nil
	}
	shown := map[string]bool{}
	for _, view := range expected {
		shown[string(view.Role)+"\x1f"+view.ID] = true
	}
	byKey := map[string]*PositionView{}
	var order []string
	for flightID, record := range records {
		if !record.Connected || record.ActiveFrequencyHz == 0 {
			continue
		}
		station, ok, err := d.config.Tuned.Tuned(ctx, record)
		if err != nil || !ok || station.ID == "" {
			continue
		}
		key := string(station.Role) + "\x1f" + station.ID
		if at := found[key]; at != nil && at.flights[flightID] {
			continue
		}
		if shown[key] {
			continue
		}
		if view := byKey[key]; view != nil {
			view.Flights = append(view.Flights, flightView(record))
			continue
		}
		view := &PositionView{
			ID: station.ID, Role: station.Role, Facility: station.Facility,
			FrequencyHz: station.FrequencyHz, Connected: true, Listening: true,
			Flights: []FlightView{flightView(record)},
		}
		view.Latitude, view.Longitude = d.placed(ctx, *view)
		view.Area, view.Volumes = d.area(ctx, *view)
		byKey[key] = view
		order = append(order, key)
	}
	out := make([]PositionView, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	return out
}

// oneStripEach folds every position shown more than once into its first
// strip. A position is one person, and the board keys a strip by role and
// station: at CYYZ, Ground on line for the aircraft it had spoken to was sent
// again as listening for one tuned to it that had not called, and the browser,
// given two strips under one key, left stale copies of both down the bay. The
// strip that came first keeps its standing, so on line outranks expecting and
// expecting outranks listening; the pilots of the others join it.
func oneStripEach(positions []PositionView) []PositionView {
	at := map[string]int{}
	out := positions[:0]
	for _, view := range positions {
		key := string(view.Role) + "\x1f" + view.ID
		first, seen := at[key]
		if !seen {
			at[key] = len(out)
			out = append(out, view)
			continue
		}
		strip := &out[first]
		shown := map[string]bool{}
		for _, f := range strip.Flights {
			shown[f.ID] = true
		}
		for _, f := range view.Flights {
			if !shown[f.ID] {
				shown[f.ID] = true
				strip.Flights = append(strip.Flights, f)
			}
		}
		sort.Slice(strip.Flights, func(i, j int) bool { return strip.Flights[i].Callsign < strip.Flights[j].Callsign })
		strip.Connected = strip.Connected || view.Connected
		if strip.FrequencyHz == 0 {
			strip.FrequencyHz = view.FrequencyHz
		}
		if view.LastActive.After(strip.LastActive) {
			strip.LastActive = view.LastActive
		}
	}
	return out
}
