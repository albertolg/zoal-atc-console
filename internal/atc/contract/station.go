package contract

import (
	"strings"
)

// StationView is the resolved staffed position for this turn. Combined
// stations may support several roles, but one input is always assigned to one.
type StationView struct {
	ID       string `json:"id"`
	Facility string `json:"facility,omitempty"`
	// Name is what the position is published as, which is what a controller
	// sending an aircraft to it says out loud: "contact Montreal Center". It is
	// the source's wording and may be absent, so nothing may depend on it
	// beyond the words.
	Name        string      `json:"name,omitempty"`
	Role        Role        `json:"role"`
	FrequencyHz FrequencyHz `json:"frequency_hz"`
	// CombinedWith is the published position's role where this one is a role
	// the field does not publish, worked by that position on its channel: a
	// tower at a field with no Ground position does ground control itself
	// (FAA JO 7210.3 combined positions). Empty for every published position.
	// A call nobody handed on that channel is the published role's.
	CombinedWith Role `json:"combined_with,omitempty"`
	// Country is the state this position belongs to, an ISO 3166-1 alpha-3
	// code: its airport's, or for a centre the one most of the airports under
	// its boundary publish, or an oceanic area's own. It is how a position
	// worked from a centre ident, which has no airport record, knows whose air
	// traffic order it works to (docs/national-standards.md). Empty where
	// nothing published says.
	Country string `json:"country,omitempty"`
}

// Standard is whose air traffic order this position works to.
func (s *StationView) Standard() Standard { return StandardOf(s.Country) }

// StationFacility is the facility a station ID names: the airport or centre
// identifier it is built on, "RKSI" for RKSI_APP_2. A handoff records the
// position by ID alone, and the facility is where that position is published.
func StationFacility(id string) string {
	facility, _, _ := strings.Cut(strings.TrimSpace(id), "_")
	return strings.ToUpper(facility)
}
