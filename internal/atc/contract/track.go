package contract

import "time"

// TrackClass is a fused world-picture classification. A plugin observation
// never sets this directly.
type TrackClass string

const (
	TrackParticipant      TrackClass = "participant"
	TrackStaleParticipant TrackClass = "stale_participant"
	TrackNonParticipant   TrackClass = "non_participant"
)

// TrackSource is what produced a position. It is evidence, not a quality score:
// FAA JO 7110.65 3-6-2 depends on whether an aircraft reported its own position
// or another aircraft's traffic display did.
//
// The zero value means unrecorded, which is how a track written without a
// source decodes, and has to be read as not established.
type TrackSource string

const (
	// SourceUnrecorded is a position whose origin was never written down.
	SourceUnrecorded TrackSource = ""
	// SourceReported is the aircraft's own telemetry: it said where it was.
	SourceReported TrackSource = "reported"
	// SourceObserved is another aircraft's traffic feed seeing this one.
	SourceObserved TrackSource = "observed"
)

// TrackAccuracy is how close to the truth a position of this origin is. It is a
// coarse category because nothing here measures an error.
type TrackAccuracy string

const (
	// AccuracyUnknown is the zero value: nothing said how good this is.
	AccuracyUnknown TrackAccuracy = ""
	// AccuracyPrecise is the simulator's own answer about an aircraft, taken
	// from that aircraft, and is exact.
	AccuracyPrecise TrackAccuracy = "precise"
	// AccuracyCoarse is one aircraft's traffic feed reporting another. It is
	// close enough to say where a target is, and not to decide wingtip
	// clearance, a hold line or which of two parallel taxiways it is on.
	AccuracyCoarse TrackAccuracy = "coarse"
)

// TrackIdentification is how a target came to be identified.
//
// It is a category rather than a confidence number, because FAA 3-6-2 asks
// which evidence established identity (a position report, a visual observation
// or another identified display), not how much of it there was.
type TrackIdentification string

const (
	// IdentificationNone is the zero value: a target is there and nothing says
	// who. A track written without the field decodes to this, which blocks
	// rather than permits.
	IdentificationNone TrackIdentification = ""
	// IdentificationReported is the aircraft naming itself over its own link.
	IdentificationReported TrackIdentification = "reported"
	// IdentificationCorrelated is an observation matched to a known aircraft
	// by a discrete Mode S address.
	IdentificationCorrelated TrackIdentification = "correlated"
	// IdentificationAmbiguous is more than one candidate matching. It is worse
	// than none, because the identity that is present is not to be believed.
	IdentificationAmbiguous TrackIdentification = "ambiguous"
)

// TrackActor is what kind of thing is moving.
//
// FAA 3-7-1 and 3-7-2 apply movement instructions to aircraft, vehicles,
// equipment and personnel, and control runway crossings for all of them. The
// shipped plugin reports only aircraft, so ActorVehicle has no producer yet.
type TrackActor string

const (
	// ActorUnknown is the zero value: something is there and its kind was not
	// established.
	ActorUnknown  TrackActor = ""
	ActorAircraft TrackActor = "aircraft"
	ActorVehicle  TrackActor = "vehicle"
)

// TrackMotion is whether a target is going anywhere.
//
// It is separate from GroundspeedKts because a target reported as stopped and
// one whose speed nobody reported both arrive as 0.0.
type TrackMotion string

const (
	// MotionUnknown is the zero value: nothing reported a velocity.
	MotionUnknown TrackMotion = ""
	// MotionStopped is a reported velocity below the speed at which a surface
	// target is taxiing rather than jittering in place.
	MotionStopped TrackMotion = "stopped"
	MotionMoving  TrackMotion = "moving"
)

// StoppedBelowKts is the groundspeed under which a target counts as stopped.
// It is deliberately low: an aircraft creeping toward a hold line is moving,
// and only sensor jitter lives below this.
const StoppedBelowKts = 1.0

// MotionOf classifies a measured groundspeed.
//
// Only a producer that measured a groundspeed may call it. One with no velocity
// leaves Motion at MotionUnknown.
func MotionOf(groundspeedKts float64) TrackMotion {
	if groundspeedKts < StoppedBelowKts {
		return MotionStopped
	}
	return MotionMoving
}

// Track is one canonical target after surveillance correlation and dedupe,
// carried with the evidence behind it: when it was seen, what produced it, how
// it was identified and whether its motion was measured. Controllers need these
// to tell a current, established target from one that is stale or unknown.
type Track struct {
	ID            string     `json:"id"`
	Class         TrackClass `json:"class"`
	FlightID      string     `json:"flight_id,omitempty"`
	Callsign      string     `json:"callsign,omitempty"`
	AircraftType  string     `json:"aircraft_type,omitempty"`
	LatitudeDeg   float64    `json:"latitude_deg"`
	LongitudeDeg  float64    `json:"longitude_deg"`
	AltitudeFtMSL float64    `json:"altitude_ft_msl"`
	OnGround      bool       `json:"on_ground"`

	// ObservedAt is when this target was seen, which is not when the picture
	// containing it was assembled. WorldView.ObservedAt timestamps the
	// snapshot; a coasted return inside it can be much older than that.
	ObservedAt time.Time `json:"observed_at"`
	// GroundTrackDeg is the direction of travel over the ground, true. It is
	// meaningless unless Motion is MotionMoving.
	GroundTrackDeg float64 `json:"ground_track_deg,omitempty"`
	GroundspeedKts float64 `json:"groundspeed_kts,omitempty"`
	// VerticalSpeedFpm is the target's rate of climb, positive up, as the
	// reporting aircraft's traffic display shows it. Zero where it is level or
	// nobody reported one. It tells an aircraft climbing out on the extended
	// centreline from one descending in to land.
	VerticalSpeedFpm float64             `json:"vertical_speed_fpm,omitempty"`
	Motion           TrackMotion         `json:"motion,omitempty"`
	Source           TrackSource         `json:"source,omitempty"`
	Accuracy         TrackAccuracy       `json:"accuracy,omitempty"`
	Actor            TrackActor          `json:"actor,omitempty"`
	Identification   TrackIdentification `json:"identification,omitempty"`
	// Simulated is a participant this console flies itself
	// (docs/architecture/traffic.md). It is for the dashboard only: no
	// controller may read it, because every participant has to be treated
	// alike. TestNoControllerReadsSimulated enforces that.
	Simulated bool `json:"simulated,omitempty"`
}

// Age is how long before now this target was observed. It is zero for a track
// with no observation time, so check Observed first.
func (t *Track) Age(now time.Time) time.Duration {
	if t.ObservedAt.IsZero() || now.IsZero() || now.Before(t.ObservedAt) {
		return 0
	}
	return now.Sub(t.ObservedAt)
}

// Observed reports whether this track says when it was seen.
func (t *Track) Observed() bool { return !t.ObservedAt.IsZero() }

// Fresh reports whether this target was seen within limit. A track that does
// not say when it was seen is never fresh: unknown age is not recent age.
func (t *Track) Fresh(now time.Time, limit time.Duration) bool {
	if !t.Observed() || limit <= 0 {
		return false
	}
	return t.Age(now) <= limit
}

// Identified reports whether this target's identity is established well enough
// to be acted on as that aircraft. Ambiguous is not identified, because the
// identity the track carries may be the wrong candidate's.
func (t *Track) Identified() bool {
	switch t.Identification {
	case IdentificationReported, IdentificationCorrelated:
		return true
	default:
		return false
	}
}
