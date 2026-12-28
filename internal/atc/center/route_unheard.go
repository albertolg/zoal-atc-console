package center

// An arrival or a direct nobody heard.
//
// Clearing one replaces what the aircraft was flying: its arrival, its direct,
// a vector, and the level the arrival's own altitudes take over from. So the
// record before it is kept until it has played, and put back if it never does.

// routeBefore is the part of the record a cleared arrival or direct changes, and
// the transmission that changed it.
type routeBefore struct {
	ID                string       `json:"id"`
	Assigned          *Assignment  `json:"assigned,omitempty"`
	Arrival           string       `json:"arrival,omitempty"`
	ArrivalTransition string       `json:"arrivalTransition,omitempty"`
	ArrivalVia        string       `json:"arrivalVia,omitempty"`
	ArrivalRunway     string       `json:"arrivalRunway,omitempty"`
	ArrivalClearance  *Instruction `json:"arrivalClearance,omitempty"`
	DescendVia        bool         `json:"descendVia,omitempty"`
	DescendViaFt      int          `json:"descendViaFt,omitempty"`
	DescendViaLanding string       `json:"descendViaLanding,omitempty"`
	ViaSuspended      bool         `json:"viaSuspended,omitempty"`
	ViaCancelled      bool         `json:"viaCancelled,omitempty"`
	Direct            string       `json:"direct,omitempty"`
	DirectClearance   *Instruction `json:"directClearance,omitempty"`
	OnVector          *OnVector    `json:"onVector,omitempty"`
	Deviating         bool         `json:"deviating,omitempty"`
	WantedFt          int          `json:"wantedFt,omitempty"`
	WantedOverGround  bool         `json:"wantedOverGround,omitempty"`
}

// keepRoute remembers the route before a transmission changes it. An arrival
// and a direct in one transmission go back together.
func (s *State) keepRoute(id string) {
	if id == "" || s.RouteBefore != nil && s.RouteBefore.ID == id {
		return
	}
	s.RouteBefore = &routeBefore{
		ID: id, Assigned: s.Assigned, Arrival: s.Arrival, ArrivalTransition: s.ArrivalTransition,
		ArrivalVia: s.ArrivalVia, ArrivalRunway: s.ArrivalRunway, ArrivalClearance: s.ArrivalClearance,
		DescendVia: s.DescendVia, DescendViaFt: s.DescendViaFt, DescendViaLanding: s.DescendViaLanding,
		ViaSuspended: s.ViaSuspended, ViaCancelled: s.ViaCancelled, Direct: s.Direct, DirectClearance: s.DirectClearance,
		OnVector: s.OnVector, Deviating: s.Deviating, WantedFt: s.WantedFt, WantedOverGround: s.WantedOverGround,
	}
}

// withdrawRoute puts the route back as it was before a transmission nobody
// heard. A level given since stands, and so do the suspension it made and what is
// owed after it: the level this transmission replaced, where the one owed is its own.
func (s *State) withdrawRoute(id string) {
	before := s.RouteBefore
	if before == nil || before.ID != id {
		return
	}
	saidLevel := s.levelSaidIn(id)
	s.RouteBefore = nil
	s.Arrival, s.ArrivalTransition, s.ArrivalVia = before.Arrival, before.ArrivalTransition, before.ArrivalVia
	s.ArrivalRunway, s.ArrivalClearance = before.ArrivalRunway, before.ArrivalClearance
	s.DescendVia, s.DescendViaFt, s.DescendViaLanding = before.DescendVia, before.DescendViaFt, before.DescendViaLanding
	s.ViaSuspended, s.ViaCancelled = before.ViaSuspended, before.ViaCancelled
	s.Direct, s.DirectClearance = before.Direct, before.DirectClearance
	s.OnVector, s.Deviating = before.OnVector, before.Deviating
	since := s.Assigned != nil && s.Assigned.ID != id && (before.Assigned == nil || before.Assigned.ID != s.Assigned.ID)
	switch {
	case !since:
		s.WantedFt, s.WantedOverGround = before.WantedFt, before.WantedOverGround
	case s.WantedFt != 0 && s.WantedFt == saidLevel && before.WantedFt != 0:
		s.WantedFt, s.WantedOverGround = before.WantedFt, before.WantedOverGround
	case s.WantedFt != 0 && s.WantedFt == saidLevel && before.Assigned != nil:
		s.WantedFt, s.WantedOverGround = before.Assigned.AltitudeFt, false
	}
	if s.Assigned == nil || s.Assigned.ID == id {
		s.Assigned = before.Assigned
	} else if before.DescendVia {
		s.DescendVia, s.ViaSuspended = false, true
	}
}

// levelSaidIn is the level an arrival or a direct came with, in feet, and zero for one
// that came with none.
func (s *State) levelSaidIn(id string) int {
	for _, cleared := range []*Instruction{s.ArrivalClearance, s.DirectClearance} {
		if cleared == nil || cleared.ID != id {
			continue
		}
		for _, element := range cleared.Elements {
			if element.Altitude != nil {
				return element.Altitude.Feet
			}
		}
	}
	return 0
}
