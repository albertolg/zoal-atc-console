package dashboard

import (
	"context"
	"math"
	"sort"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// TrafficView is one aircraft in a position's range.
type TrafficView struct {
	ID string `json:"id"`
	// FlightID is the connected pilot this track is, where it is one: what
	// the route view is asked for.
	FlightID    string              `json:"flight_id,omitempty"`
	Callsign    string              `json:"callsign,omitempty"`
	Type        string              `json:"type,omitempty"`
	Class       contract.TrackClass `json:"class"`
	Participant bool                `json:"participant"`
	// Simulated is a participant this console flies itself, drawn in an ink
	// of its own.
	Simulated   bool    `json:"simulated,omitempty"`
	Connected   bool    `json:"connected"`
	Latitude    float64 `json:"lat"`
	Longitude   float64 `json:"lon"`
	AltitudeFt  float64 `json:"alt_ft"`
	Groundspeed float64 `json:"gs_kts"`
	TrackDeg    float64 `json:"trk"`
	OnGround    bool    `json:"on_ground"`
	DistanceNM  float64 `json:"distance_nm"`
	// Squawk is the transponder code where the console knows it: a connected
	// pilot reports their own. The simulator's traffic carries none, so a
	// non-participant has no code to show.
	Squawk string `json:"squawk,omitempty"`
	// Origin, Destination and Next are the route the aircraft filed, where
	// it filed one: where from, where to, and the point it is flying toward.
	Origin      string `json:"origin,omitempty"`
	Destination string `json:"destination,omitempty"`
	Next        string `json:"next,omitempty"`
}

// routes puts on each aircraft that filed a plan where it is going and the
// point it is flying toward, for its label.
func (d *Dashboard) routes(ctx context.Context, aircraft []TrafficView) {
	if d.config.Plans == nil {
		return
	}
	fields := map[string]contract.Airport{}
	field := func(icao string) contract.Airport {
		got, known := fields[icao]
		if !known {
			got, _ = d.airport(ctx, icao)
			fields[icao] = got
		}
		return got
	}
	for i := range aircraft {
		a := &aircraft[i]
		if a.FlightID == "" {
			continue
		}
		plan, ok, err := d.config.Plans.FlightPlan(ctx, a.FlightID)
		if err != nil || !ok || plan.IsZero() {
			continue
		}
		a.Origin, a.Destination = plan.Origin, plan.Destination
		points := filedPoints(plan, field(plan.Origin), field(plan.Destination))
		if next := nextOnRoute(points, a.Latitude, a.Longitude); next >= 0 {
			a.Next = points[next].Ident
		}
	}
}

// traffic is every track within rangeNM of any flight the position works,
// nearest first.
func traffic(tracks []surveillance.Track, flights []FlightView, rangeNM float64, squawkOf func(string) string) []TrafficView {
	var out []TrafficView
	for _, track := range tracks {
		nearest := math.Inf(1)
		for _, f := range flights {
			if f.Latitude == 0 && f.Longitude == 0 {
				continue
			}
			point := geo.At(f.Latitude, f.Longitude)
			nearest = math.Min(nearest, point.DistanceNM(track.Position()))
		}
		if nearest > rangeNM {
			continue
		}
		// Every aircraft is a participant now; the ink that told pilots from
		// other traffic tells real pilots from the aircraft the console
		// flies.
		participant := (track.Class == contract.TrackParticipant || track.Class == contract.TrackStaleParticipant) &&
			!track.Simulated
		out = append(out, TrafficView{
			ID: track.ID, FlightID: track.FlightID, Callsign: track.Callsign, Type: track.AircraftType, Class: track.Class,
			Participant: participant, Simulated: track.Simulated, Connected: track.Connected,
			Latitude: track.LatitudeDeg, Longitude: track.LongitudeDeg, AltitudeFt: track.AltitudeFtMSL,
			Groundspeed: track.GroundspeedKts, TrackDeg: track.GroundTrackDeg, OnGround: track.OnGround,
			DistanceNM: math.Round(nearest*10) / 10,
			Squawk:     squawkOf(track.FlightID),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DistanceNM < out[j].DistanceNM })
	return out
}

// everything is every track on the radar, with connected pilots'
// callsigns where the track carries none.
func everything(tracks []surveillance.Track, records map[string]flight.Record) []TrafficView {
	var out []TrafficView
	for _, track := range tracks {
		if track.LatitudeDeg == 0 && track.LongitudeDeg == 0 {
			continue
		}
		// Every aircraft is a participant now; the ink that told pilots from
		// other traffic tells real pilots from the aircraft the console
		// flies.
		participant := (track.Class == contract.TrackParticipant || track.Class == contract.TrackStaleParticipant) &&
			!track.Simulated
		callsign := track.Callsign
		if callsign == "" && track.FlightID != "" {
			callsign = records[track.FlightID].Callsign
		}
		out = append(out, TrafficView{
			ID: track.ID, FlightID: track.FlightID, Callsign: callsign, Type: track.AircraftType, Class: track.Class,
			Participant: participant, Simulated: track.Simulated, Connected: track.Connected,
			Latitude: track.LatitudeDeg, Longitude: track.LongitudeDeg, AltitudeFt: track.AltitudeFtMSL,
			Groundspeed: track.GroundspeedKts, TrackDeg: track.GroundTrackDeg, OnGround: track.OnGround,
			Squawk: squawk(records[track.FlightID].Ownship.SquawkCode),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
