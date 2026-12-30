package approach

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "Radar contact", with a position or without.
//
// The FAA's phrase is "radar contact (position if required)" (FAA JO 7110.65 5-3-7), and
// 5-3-6 requires it where the aircraft was identified by its transponder or by turns. It
// is not required for one identified by its own position report (5-3-2), nor for one
// another radar position handed over with its identification, once its discrete code is
// received (5-4-3, 5-4-6).

// radarHandoff is a radar position handing the aircraft to this field's Approach.
type radarHandoff struct {
	Facility string `json:"facility"`
}

// radarPosition is a position whose handoff transfers a radar identification. Tower and
// Oceanic hand over aircraft they do not have on radar.
func radarPosition(from contract.Role) bool {
	return from == contract.RoleCenter || from == contract.RoleDeparture || from == contract.RoleApproach
}

// positionLeftOut reports whether "radar contact" goes without the aircraft's position.
// Only the FAA's order has been read for this. Elsewhere it is given.
func (m *Module) positionLeftOut(ctx context.Context, state State, input contract.Input, judged judgement, standard contract.Standard) bool {
	if standard != contract.StandardFAA {
		return false
	}
	if _, said := number(judged.Slot("distance_nm")); said && strings.TrimSpace(judged.Slot("direction")) != "" {
		// It has matched what the radar shows, or the aircraft would not be identified.
		return true
	}
	return state.RadarHandedAt != "" && state.RadarHandedAt == input.Station.Facility && m.onItsCode(ctx, input)
}

// onItsCode is an aircraft squawking a discrete code, and the one on its strip where that
// names one.
func (m *Module) onItsCode(ctx context.Context, input contract.Input) bool {
	if input.World.Ownship.SquawkCode == 0 {
		return false
	}
	squawk := fmt.Sprintf("%04d", input.World.Ownship.SquawkCode)
	// One ending in 00 is not discrete: many aircraft squawk it.
	if !contract.DiscreteCode(squawk) || strings.HasSuffix(squawk, "00") {
		return false
	}
	if m.strips == nil {
		return true
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	return err == nil && (!found || strip.SquawkCode == "" || strip.SquawkCode == squawk)
}
