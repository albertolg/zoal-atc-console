package surveillance

import (
	"sort"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// Participant is one aircraft's report of itself, from its own link: a real
// pilot's telemetry, or an AI aircraft's trajectory at the present.
//
// It is the whole of the picture (docs/architecture/traffic.md, "Surveillance:
// every aircraft watched"). Every aircraft near a pilot is another pilot or an
// aircraft the console flies, so nothing has to be seen by somebody else to
// be known, and nothing a simulator's TCAS says is read. What the picture holds
// is what each aircraft does, never what it was told: a controller watching an
// AI aircraft's track can catch it disobeying.
type Participant struct {
	FlightID      string
	Callsign      string
	AircraftType  string
	ModeS         int
	LatitudeDeg   float64
	LongitudeDeg  float64
	AltitudeFtMSL float64
	// GroundTrackDeg is where the aircraft is going, true. The shipped plugin
	// reports the ownship's heading rather than its track, which on the surface
	// is the same fact: an aeroplane taxis where it is pointing. In the air the
	// report store derives it from successive reports, a sweep apart, as a
	// radar does, and the heading stands only until it has (#1116).
	GroundTrackDeg float64
	GroundspeedKts float64
	// VerticalSpeedFpm is the rate of climb the aircraft reported, positive up.
	VerticalSpeedFpm float64
	OnGround         bool
	ObservedAt       time.Time
	Stale            bool
}

// Track is one aircraft on the picture.
type Track struct {
	contract.Track
	ModeS     int       `json:"mode_s,omitempty"`
	Connected bool      `json:"connected"`
	LastSeen  time.Time `json:"last_seen"`
}

// TrackID is an aircraft's identity on the picture: its flight, which it keeps
// whoever else is near it.
func TrackID(flightID string) string { return "participant:" + flightID }

// Tracks is the picture's tracks: one per aircraft that reported, in ID order.
// One that has gone quiet is a stale participant, not gone: gone and silent
// are different.
func Tracks(participants []Participant) []Track {
	tracks := make([]Track, 0, len(participants))
	for _, participant := range participants {
		if participant.FlightID == "" {
			continue
		}
		class := contract.TrackParticipant
		if participant.Stale {
			class = contract.TrackStaleParticipant
		}
		tracks = append(tracks, Track{
			ID: TrackID(participant.FlightID), Class: class,
			FlightID: participant.FlightID, Callsign: participant.Callsign,
			AircraftType: participant.AircraftType, LatitudeDeg: participant.LatitudeDeg,
			LongitudeDeg: participant.LongitudeDeg, AltitudeFtMSL: participant.AltitudeFtMSL,
			OnGround: participant.OnGround, ObservedAt: participant.ObservedAt,
			GroundTrackDeg: participant.GroundTrackDeg, GroundspeedKts: participant.GroundspeedKts,
			VerticalSpeedFpm: participant.VerticalSpeedFpm,
			Motion:           contract.MotionOf(participant.GroundspeedKts),
			// The aircraft said this about itself over its own link, which
			// is the strongest evidence this console ever gets for either
			// question: the simulator's exact position, and an identity
			// nothing had to correlate to arrive at.
			Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise,
			Actor: contract.ActorAircraft, Identification: contract.IdentificationReported,
			Simulated: flight.Simulated(participant.FlightID),
			ModeS:     participant.ModeS & 0xFFFFFF, Connected: !participant.Stale, LastSeen: participant.ObservedAt,
		})
	}
	sort.SliceStable(tracks, func(i, j int) bool { return tracks[i].ID < tracks[j].ID })
	return tracks
}
