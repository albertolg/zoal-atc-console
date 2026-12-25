package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whose rules this position works to.
//
// Most of what Delivery says comes from the field's own data, but some
// procedure comes from the air traffic order the facility works to, and those
// orders differ. FAA JO 7110.65BB 2-4-3 requires the controller to ensure that
// the items read back are correct. Transport Canada AIM 2026-1 RAC 6.1 lets a
// departure clearance containing a SID be acknowledged with the callsign and
// transponder code, with the altitude only when ATC has amended it.
//
// A profile selects procedure. It never overrides anything the field itself
// publishes.

// Profile is one facility's procedure. It holds only rules that something
// reads.
type Profile struct {
	// Name is what the controller records having chosen. Nothing parses it.
	Name string
	// AltitudeMustBeReadBack decides whether a readback that never mentions the
	// assigned altitude is incomplete. It is under the FAA order (2-4-3). In
	// Canada the altitude is expected back only when it was amended.
	AltitudeMustBeReadBack bool
	// SIDCarriesClimb reports that assigning a SID also assigns the altitude
	// published on it. This is the Canadian rule, where an altitude is spoken
	// only when ATC amends the published one. FAA phraseology says how to climb
	// in the clearance.
	SIDCarriesClimb bool
	// ClimbViaToLevel is ICAO's "climb via SID to (level)": a SID flown with its
	// published restrictions to a level this position assigns and the pilot
	// reads back (Doc 4444 6.3.2.4, 12.3.3). FAA climb-via assigns no level.
	ClimbViaToLevel bool
}

// The profiles this controller can work to. They assume a controlled aerodrome:
// nothing here selects a separate non-towered procedure.
var (
	canadaControlled = Profile{
		Name:                   "canada/controlled",
		AltitudeMustBeReadBack: false,
		SIDCarriesClimb:        true,
	}
	faaControlled = Profile{
		Name:                   "faa/controlled",
		AltitudeMustBeReadBack: true,
	}
	// icaoControlled is ICAO PANS-ATM (Doc 4444), which most of the world's
	// orders are built on. A departure clearance carries a cleared level
	// whatever the procedure, and the level is read back.
	icaoControlled = Profile{
		Name:                   "icao/controlled",
		AltitudeMustBeReadBack: true,
		ClimbViaToLevel:        true,
	}
)

// defaultProfile is what a field gets when the dataset does not say whose rules
// it is under. Canada is the profile with the most verified behavior. The
// choice is recorded in state, so a field worked to the wrong order is visible
// in the journal.
var defaultProfile = canadaControlled

// jurisdictions maps whose order a field works to onto the profile this
// controller works it with. The standard comes from the field's published
// country (contract.StandardOf). Only jurisdictions whose own procedure is
// implemented belong here.
var jurisdictions = map[contract.Standard]Profile{
	contract.StandardCanada: canadaControlled,
	contract.StandardFAA:    faaControlled,
}

// profileFor is whose rules this field is worked under.
//
// The country is the one published in the dataset, not one derived from the
// identifier, because scenery packages can publish any identifier.
//
// The second return is false when the field gets a fallback profile. That does
// not stop a clearance.
func profileFor(airport contract.Airport) (Profile, bool) {
	standard := airport.Standard()
	if standard == contract.StandardUnknown {
		return defaultProfile, false
	}
	profile, known := jurisdictions[standard]
	if !known {
		// A country with no national order here is worked to ICAO's, and is still
		// recorded as unrecognised.
		return icaoControlled, false
	}
	return profile, true
}

// profile is whose rules this turn is decided under. It is recorded because it
// explains later decisions: a readback accepted under one order is incomplete
// under another.
func (m *Module) profile(ctx context.Context, rec *recorder, state State, input contract.Input) Profile {
	airport, issue := m.field(ctx, input)
	if issue != "" {
		// No field record, so the default profile applies. The caller decides
		// what the missing field means for the clearance.
		airport = contract.Airport{}
	}
	return recordProfile(rec, state, airport)
}

// recordProfile is profile for a caller that already has the field, which
// avoids a second airport lookup.
func recordProfile(rec *recorder, state State, airport contract.Airport) Profile {
	profile, recognised := profileFor(airport)
	if state.Profile != profile.Name {
		rec.Add(eventProfileSelected, profileSelected{
			Profile: profile.Name, Country: strings.TrimSpace(airport.Country),
			Recognised: recognised,
		})
	}
	return profile
}
