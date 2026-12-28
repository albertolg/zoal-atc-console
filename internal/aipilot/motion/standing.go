package motion

// Standing is where an aircraft on the ground is, and what keeps it there.
type Standing struct {
	Phase    Phase
	Position Point
	// Runway is the one it was last told to line up on or take off from.
	Runway string
	// Waiting is what it waits for, and Neighbour the flight in its way when that
	// is another aircraft.
	Waiting   Waiting
	Neighbour string
}

// Waiting is what an aircraft on the ground is waiting for.
type Waiting string

const (
	// WaitingNothing is an aircraft its own instructions and the traffic let go.
	WaitingNothing Waiting = "nothing"
	// WaitingClearance is one lined up, or at the end of its taxi, that no take-off
	// clearance has reached.
	WaitingClearance    Waiting = "takeoff_clearance"
	WaitingHoldPosition Waiting = "hold_position"
	WaitingHoldShort    Waiting = "hold_short"
	WaitingTraffic      Waiting = "traffic_ahead"
	WaitingJoin         Waiting = "giving_way"
)

// Standing is what an aircraft on the ground is doing now, false for one in the air.
func (f *Flight) Standing() (Standing, bool) {
	if !f.State.OnGround {
		return Standing{}, false
	}
	s := Standing{Phase: f.Phase, Position: f.State.Position, Runway: f.now.Runway.Ident, Waiting: WaitingNothing}
	switch {
	case f.Phase == PhaseLinedUp || f.Phase == PhaseStopped:
		s.Waiting = WaitingClearance
	case f.Phase != PhaseTaxiing || f.taxi == nil:
	case f.now.Paused:
		s.Waiting = WaitingHoldPosition
	case f.Holding():
		s.Waiting = WaitingHoldShort
	default:
		if ahead, closing := f.following(); closing {
			s.Waiting, s.Neighbour = WaitingTraffic, ahead.FlightID
		} else if t := &f.taxi.now; t.GiveWay != nil && !t.GaveWay {
			if other, busy := f.atJoin(*t.GiveWay); busy {
				s.Waiting, s.Neighbour = WaitingJoin, other.FlightID
			}
		}
	}
	return s, true
}
