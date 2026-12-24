package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whose rules this position works to.
//
// Almost everything Delivery says is already data-driven and jurisdiction-free:
// the transition altitude comes from the field, the pressure unit from the
// station's own report, the channels from the published positions. But some of
// what a controller does comes from the air traffic order the facility works
// to, and those orders disagree with each other.
//
// The concrete case is acknowledgement, and it is not a nuance. FAA JO
// 7110.65BB 2-4-3 requires the controller to ensure that the items read back
// are correct — every one of them. Transport Canada AIM 2026-1 RAC 6.1 says a
// departure clearance containing a SID may normally be acknowledged with the
// callsign and the assigned transponder code, with a SID altitude included only
// when ATC has amended it, and a full readback still available on request. One
// global rule cannot be both, and CYYZ — the field this hardening pass is
// measured against — is a NAV CANADA field.
//
// A profile selects procedure. It never turns model output into policy, and it
// never decides anything the field itself publishes.

// Profile is one facility's procedure. Only the rules something actually reads
// live here: a knob nothing consults is a claim about behavior that does not
// exist.
type Profile struct {
	// Name is what this profile is called, and what the controller records
	// having chosen. It is not parsed by anything.
	Name string
	// AltitudeMustBeReadBack decides whether a readback that never mentions the
	// assigned altitude is complete.
	//
	// Under the FAA order it is not: 2-4-3 wants every item back. Under the
	// Canadian one it is, for the ordinary case — the code is what identifies
	// the aircraft to radar, and the level is expected back only when it was
	// amended. The clearance records whether a published SID climb or an
	// explicit ATC altitude was issued, so this profile can tell those apart.
	AltitudeMustBeReadBack bool
	// SIDCarriesClimb reports that assigning a SID also assigns the altitude
	// published on it. Canadian departure clearances normally acknowledge that
	// by naming the SID; an altitude is spoken only when ATC amends the
	// published one. FAA phraseology instead says how to climb in the clearance.
	SIDCarriesClimb bool
	// ClimbViaToLevel is ICAO's climb-via: "climb via SID to (level)", a SID
	// flown with its published restrictions to a level this position assigns
	// and the pilot reads back (Doc 4444 6.3.2.4, 12.3.3). FAA climb-via
	// assigns no level at all.
	ClimbViaToLevel bool
}

// The profiles this controller can work to.
//
// Both assume a controlled aerodrome, which is an assumption rather than a
// selection: nothing yet reads whether a field is towered, and the Canadian
// non-towered/FSS procedure — clearance on request, release, void time — is
// scheduled rather than written. A field with no tower gets the controlled
// profile today, which is why DEL-RELEASE-001 says what it says.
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
	// whatever the procedure, and the level is read back. Out of Tokyo the
	// Canadian profile left a clearance on BEKL4B with no altitude and nothing
	// to expect, because a Canadian SID carries its own (D60).
	icaoControlled = Profile{
		Name:                   "icao/controlled",
		AltitudeMustBeReadBack: true,
		ClimbViaToLevel:        true,
	}
)

// defaultProfile is what a field gets when the dataset does not say whose
// rules it is under.
//
// Canada, because that is the profile this controller was hardened against and
// the one whose behavior is actually verified. The choice is recorded in state
// on every flight rather than assumed silently, so a field being worked to the
// wrong order is visible in the journal instead of only in a pilot's readback.
var defaultProfile = canadaControlled

// jurisdictions maps whose order a field works to onto the profile this
// controller works it with.
//
// The standard is the one contract.StandardOf reads from the field's published
// country. It is deliberately a short list of the jurisdictions whose
// procedure is actually implemented: adding a row here is a claim that this
// controller works that country's rules.
var jurisdictions = map[contract.Standard]Profile{
	contract.StandardCanada: canadaControlled,
	contract.StandardFAA:    faaControlled,
}

// profileFor is whose rules this field is worked under.
//
// The country is the field's own, published in the dataset rather than derived
// from its identifier: a third-party scenery package can publish whatever
// identifier it likes for a field it redraws, and the console has been sent to
// the wrong controller once already by reading meaning into a code.
//
// The second return is whether the dataset actually named a jurisdiction this
// controller knows. False is not an error and does not stop a clearance; it is
// the record that a field is being worked to a profile nobody chose for it.
func profileFor(airport contract.Airport) (Profile, bool) {
	standard := airport.Standard()
	if standard == contract.StandardUnknown {
		return defaultProfile, false
	}
	profile, known := jurisdictions[standard]
	if !known {
		// A country the dataset names and this controller has no national
		// order for is worked to ICAO's, which is the one its order is built
		// on. Recorded as unrecognised all the same: nobody chose it for this
		// field in particular.
		return icaoControlled, false
	}
	return profile, true
}

// profile is whose rules this turn is decided under, and the record of having
// chosen them.
//
// Recorded rather than merely used, because every later decision follows from
// it: a readback accepted under one order is incomplete under the other, and an
// operator looking at why needs to see which one was in force rather than
// re-deriving it from a country string.
func (m *Module) profile(ctx context.Context, rec *recorder, state State, input contract.Input) Profile {
	airport, issue := m.field(ctx, input)
	if issue != "" {
		// No field record at all. The caller decides what that means for the
		// clearance; for the profile it means nobody said, which is what the
		// default is for.
		airport = contract.Airport{}
	}
	return recordProfile(rec, state, airport)
}

// recordProfile is the same decision for a caller that already has the field in
// its hand, so composing a clearance does not look the airport up twice.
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
