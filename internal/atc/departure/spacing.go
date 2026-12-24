package departure

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Overtaking in trail.
//
// Out of CYUL AC21 left three miles behind PD2466, a DH8D, on the same course,
// and Departure's first look found it a mile behind at the same altitude: the
// safety alert is two minutes out (FAA JO 7110.65 2-1-6), and an aircraft
// closing on another at seventy knots is two minutes from losing three miles
// long before anybody alerts on it. A departure controller sees that coming
// and fixes it while there is still room, and fixes it in an order:
//
//  1. Altitude. Two aircraft a thousand feet apart are separated however fast
//     one closes on the other (4-5-1), and a level is what this position
//     already assigns: the follower is stopped below the leader, or climbed
//     above it, whichever the separation logic finds clear.
//  2. Speed. Where no level is clear, the follower is slowed to the leader's
//     speed (5-7-2), never below the departure minima 5-7-3 sets: 230 knots
//     for a turbojet and 150 for a turboprop or a piston. A speed the leader
//     is slower than every assignable one does not stop the closure, and is
//     not issued.
//  3. A vector. "Turn left heading two two zero, vector for spacing" (5-6-2),
//     away from the side the leader is on, ended once the two are five miles
//     apart with "proceed direct" to the route.
//
// One remedy per encounter. A speed restriction is taken off with "resume
// normal speed" once the leader is no longer a factor, because a restriction
// nobody cancels is flown into the next controller's airspace.

const (
	// closureLookNM is how far ahead a leader on the same course is still
	// worth fixing for: beyond it the next controller has the time.
	closureLookNM = 10.0
	// closureKts is how much faster the follower has to be before it is
	// overtaking rather than following at its own speed.
	closureKts = 20.0
	// closureHorizon is how soon the gap has to fall to the minimum for this
	// position to act on it now.
	closureHorizon = 5 * time.Minute
	// inTrailAcrossNM is how far either side of this aircraft's track a
	// leader can be and still be on the same route.
	inTrailAcrossNM = 2.0
	// spacedNM is far enough behind that the leader is no longer a factor:
	// the minimum, and room to stop closing.
	spacedNM = 5.0
	// spacingTurnDeg is the turn that opens the gap.
	spacingTurnDeg = 30
	// The departure speed minima of FAA JO 7110.65 5-7-3.
	jetDepartureMinKts  = 230
	propDepartureMinKts = 150
	// levelledFt is how close to a level an aircraft is to be at it.
	levelledFt = 300
	// tasPerThousandFt converts a true airspeed at altitude to the indicated
	// one an aircraft is assigned: about two per cent per thousand feet.
	tasPerThousandFt = 0.02
)

// Speed is a speed this position assigned, or took off.
type Speed struct {
	ID string `json:"id"`
	// Kts is the indicated airspeed assigned. Zero is "resume normal speed":
	// an instruction too, read back like any other.
	Kts int `json:"kts,omitempty"`
	contract.Phrase
	Issued time.Time `json:"issued"`
	// For is the track the restriction keeps this aircraft behind.
	For string `json:"for,omitempty"`

	Heard     bool  `json:"heard,omitempty"`
	ReadBack  bool  `json:"readBack,omitempty"`
	Reminders uint8 `json:"reminders,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (s *Speed) awaited() string {
	if s == nil || s.ReadBack {
		return ""
	}
	return s.ID
}

// restricted reports a speed restriction in force.
func (s *Speed) restricted() bool { return s != nil && s.Kts > 0 }

type speedIssued struct {
	Speed Speed `json:"speed"`
}

// spacingWorked is an encounter this position has acted on, and how.
type spacingWorked struct {
	TrackID string `json:"trackId"`
	Means   string `json:"means"`
}

// overtaking is a leader this aircraft is closing on in trail.
type overtaking struct {
	other      otherAircraft
	alongNM    float64
	acrossNM   float64
	closingKts float64
}

// closingOn is the nearest aircraft ahead on this one's course, inside the
// vertical minimum of where it is going, that it will close to the radar
// minimum on within closureHorizon.
func (m *Module) closingOn(ctx context.Context, state State, input contract.Input) (overtaking, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.OnGround || ownship.GroundspeedKts <= 0 || !ownshipPosition.Usable() {
		return overtaking{}, false
	}
	target := ownship.AltitudeFtMSL
	if assigned, known := assignedLevel(state); known {
		target = float64(assigned)
	}
	var best overtaking
	found := false
	for _, other := range m.others(ctx, input) {
		ahead, inTrail := inTrailOf(ownship, other.Track)
		if !inTrail || !verticallyInvolved(ownship.AltitudeFtMSL, target, other) {
			continue
		}
		ahead.other = other
		ahead.closingKts = ownship.GroundspeedKts - other.Track.GroundspeedKts
		if ahead.closingKts < closureKts {
			continue
		}
		within := time.Duration((ahead.alongNM - terminalMinimumNM) / ahead.closingKts * float64(time.Hour))
		if within > closureHorizon {
			continue
		}
		if !found || ahead.alongNM < best.alongNM {
			best, found = ahead, true
		}
	}
	return best, found
}

// verticallyInvolved reports whether this aircraft, going from where it is to
// targetFt, comes within the vertical minimum of the other one on the way or
// at the end: a follower climbing through its leader's level is overtaking it
// as surely as one levelling at it.
func verticallyInvolved(fromFt, targetFt float64, other otherAircraft) bool {
	low, high := math.Min(fromFt, targetFt), math.Max(fromFt, targetFt)
	for _, feet := range []float64{other.Track.AltitudeFtMSL, other.TargetFt} {
		minimum := contract.VerticalMinimumFt(high, feet)
		if feet > low-minimum && feet < high+minimum {
			return true
		}
	}
	return false
}

// inTrailOf is a track ahead of this aircraft on its course, and where.
func inTrailOf(ownship contract.AircraftState, track contract.Track) (overtaking, bool) {
	if !contract.SameWay(ownship.HeadingDeg, track.GroundTrackDeg) {
		return overtaking{}, false
	}
	ownshipPosition := ownship.Position()
	east, north := ownshipPosition.OffsetMeters(track.Position())
	radians := ownship.HeadingDeg * math.Pi / 180
	along := (east*math.Sin(radians) + north*math.Cos(radians)) / metersPerNauticalMile
	across := (east*math.Cos(radians) - north*math.Sin(radians)) / metersPerNauticalMile
	if along <= 0 || along > closureLookNM || math.Abs(across) > inTrailAcrossNM {
		return overtaking{}, false
	}
	return overtaking{alongNM: along, acrossNM: across}, true
}

func (s *State) spaced(trackID string) bool {
	return slices.Contains(s.SpacedTracks, trackID)
}

// spacing is the order of remedies for an aircraft overtaking another, and the
// cancellation of the speed restriction once it has done its job.
func (m *Module) spacing(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !state.Identified {
		return contract.Outcome{}, false, nil
	}
	if outcome, resumed, err := m.resumeSpeed(ctx, rec, state, input); resumed || err != nil {
		return outcome, resumed, err
	}
	closing, found := m.closingOn(ctx, state, input)
	if !found || state.spaced(closing.other.Track.ID) || alerted(state, closing.other.Track.ID) {
		return contract.Outcome{}, false, nil
	}
	trackID := closing.other.Track.ID

	if level, climbing := m.resolution(ctx, state, input, encounter{Other: closing.other, FeetAt: closing.other.TargetFt}); level > 0 {
		if assigned, known := assignedLevel(state); !known || assigned != level {
			rec.Add(eventSpacingWorked, spacingWorked{TrackID: trackID, Means: "level"})
			oweReplacedLevel(rec, state, assignedAltitude(state), level)
			words := m.levelWords(ctx, input, level, climbing)
			if math.Abs(float64(level)-input.World.Ownship.AltitudeFtMSL) < levelledFt {
				// Stopped where it is: "maintain four thousand", not a descent
				// to the altitude it is already at.
				field, _ := m.field(ctx, input)
				words = address(input.Flight.Callsign, then(assignWords(verbMaintain, level, field), "."))
			}
			outcome, err := m.issueLevel(ctx, rec, input, level, words)
			return outcome, true, err
		}
	}
	if kts, slows := m.spacingSpeed(ctx, input, closing); slows {
		rec.Add(eventSpacingWorked, spacingWorked{TrackID: trackID, Means: "speed"})
		speed := Speed{
			ID: input.TransmissionID(), Kts: kts, Issued: input.Since(), For: trackID,
			Phrase: contract.PhraseOf(reduceSpeedWords(input.Flight.Callsign, kts)),
		}
		rec.Add(eventSpeedIssued, speedIssued{Speed: speed})
		outcome, err := rec.instruct(input, contract.CategoryInstruction, speed.Words(), speed.elements(),
			readbacks.Arm(speed.ID, input.Since()))
		return outcome, true, err
	}
	if state.Vector != nil && !state.Vector.Direct {
		// Already on a heading this position gave it, which is its own
		// answer to where the aircraft goes; the alert is the backstop.
		return contract.Outcome{}, false, nil
	}
	if turn, turned := m.spacingVector(ctx, input, closing); turned && m.turnClears(ctx, input, turn, assignedAltitude(state)) {
		rec.Add(eventSpacingWorked, spacingWorked{TrackID: trackID, Means: "vector"})
		rec.Add(eventVectorIssued, vectorIssued{Vector: turn})
		outcome, err := rec.instruct(input, contract.CategoryInstruction, turn.Words(), turn.elements(),
			readbacks.Arm(turn.ID, input.Since()))
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// spacingSpeed is the indicated airspeed that stops this aircraft closing on
// the leader, where an assignable one does.
func (m *Module) spacingSpeed(ctx context.Context, input contract.Input, closing overtaking) (int, bool) {
	minimum, known := m.departureMinimumKts(ctx, input.World.Ownship.AircraftType)
	if !known {
		return 0, false
	}
	ownship := input.World.Ownship
	// The leader's groundspeed as the indicated airspeed this aircraft would
	// fly to match it here. Both fly in the same wind, so groundspeeds compare
	// as true airspeeds do.
	matching := closing.other.Track.GroundspeedKts / (1 + tasPerThousandFt*ownship.AltitudeFtMSL/1000)
	kts := int(math.Floor(matching/10)) * 10
	if kts < minimum {
		return 0, false
	}
	if ownship.IndicatedAirspeedKts > 0 && float64(kts) >= ownship.IndicatedAirspeedKts {
		return 0, false
	}
	return kts, true
}

func (m *Module) departureMinimumKts(ctx context.Context, designator string) (int, bool) {
	if m.sizes == nil {
		return 0, false
	}
	size, known := m.sizes.AircraftSize(ctx, strings.TrimSpace(designator))
	if !known {
		return 0, false
	}
	switch strings.ToLower(size.Engine) {
	case "jet":
		return jetDepartureMinKts, true
	case "turboprop", "piston":
		return propDepartureMinKts, true
	}
	return 0, false
}

// spacingVector turns the aircraft away from the side the leader is on.
func (m *Module) spacingVector(ctx context.Context, input contract.Input, closing overtaking) (Vector, bool) {
	field, issue := m.field(ctx, input)
	if issue != "" || !field.MagneticVariationKnown {
		return Vector{}, false
	}
	turn := float64(spacingTurnDeg)
	if closing.acrossNM > 0 {
		// The leader is right of track: turn left.
		turn = -turn
	}
	ownship := input.World.Ownship
	heading := assignableHeading(contract.SpokenHeadingDegrees(ownship.HeadingDeg + turn - field.MagneticVariationDeg))
	vector := Vector{
		ID: input.TransmissionID(), HeadingDeg: heading, Issued: input.Since(),
		Spacing: closing.other.Track.ID,
	}
	if toward, onRoute, known := m.onCourse(ctx, input); known && onRoute {
		vector.Toward = toward.Ident
	}
	vector.Phrase = contract.PhraseOf(spacingVectorWords(input.Flight.Callsign, heading, turn > 0))
	return vector, true
}

// stillFactor reports whether the aircraft a spacing remedy was for is still
// one: ahead on the same course, inside the vertical minimum and inside
// spacedNM.
func (m *Module) stillFactor(ctx context.Context, state State, input contract.Input, trackID string) bool {
	ownship := input.World.Ownship
	target := ownship.AltitudeFtMSL
	if assigned, known := assignedLevel(state); known {
		target = float64(assigned)
	}
	for _, other := range m.others(ctx, input) {
		if other.Track.ID != trackID {
			continue
		}
		ahead, inTrail := inTrailOf(ownship, other.Track)
		if !inTrail {
			return false
		}
		return ahead.alongNM < spacedNM && verticallyInvolved(ownship.AltitudeFtMSL, target, other)
	}
	return false
}

// resumeSpeed takes a speed restriction off once the leader it was for is no
// longer a factor (5-7-1).
func (m *Module) resumeSpeed(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !state.Speed.restricted() || !state.Speed.ReadBack {
		return contract.Outcome{}, false, nil
	}
	if m.stillFactor(ctx, state, input, state.Speed.For) {
		return contract.Outcome{}, false, nil
	}
	resume := Speed{
		ID: input.TransmissionID(), Issued: input.Since(),
		Phrase: contract.PhraseOf(resumeSpeedWords(input.Flight.Callsign)),
	}
	rec.Add(eventSpeedIssued, speedIssued{Speed: resume})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, resume.Words(), resume.elements(),
		readbacks.Arm(resume.ID, input.Since()))
	return outcome, true, err
}

func reduceSpeedWords(callsign string, kts int) contract.Words {
	return address(callsign, line("reduce_speed", "speed", digits(fmt.Sprint(kts))))
}

func resumeSpeedWords(callsign string) contract.Words {
	return address(callsign, line("resume_normal_speed"))
}

func spacingVectorWords(callsign string, headingDeg int, right bool) contract.Words {
	return address(callsign, then(joined(", ", line("turn_heading",
		"direction", spokenDirection(right), "heading", spokenHeading(headingDeg)),
		line("vector_for_spacing")), "."))
}

// endSpacingVector ends a vector for spacing once the leader is no longer a
// factor: "proceed direct" to the route where it has a fix, and otherwise
// "resume own navigation" (5-6-2).
func (m *Module) endSpacingVector(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vector := state.Vector
	if vector.Alert {
		if alerted(state, vector.Spacing) {
			return contract.Outcome{}, false, nil
		}
	} else if m.stillFactor(ctx, state, input, vector.Spacing) {
		return contract.Outcome{}, false, nil
	}
	if vector.Toward == "" {
		rec.Add(eventVectorEnded, vectorEnded{ID: vector.ID})
		outcome, err := rec.instruct(input, contract.CategoryInstruction,
			resumeNavigationWords(input.Flight.Callsign), resumeNavigation(), endsVectorClock(state)...)
		return outcome, true, err
	}
	toward := m.aheadOnRoute(ctx, input, vector.Toward)
	direct := Vector{
		ID: input.TransmissionID(), Toward: toward, Direct: true, Issued: input.Since(),
		Phrase: contract.PhraseOf(directWords(input.Flight.Callsign, toward, "")),
	}
	climbTo, safe := m.overGround(ctx, state, input, direct, assignedAltitude(state))
	if !safe {
		// The vector stands until the ground on the way to the fix allows it.
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.issueTurn(ctx, rec, input, direct, climbTo)
	return outcome, true, err
}
