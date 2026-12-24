package delivery

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Clearance is what Delivery gave one aircraft, element by element, and how
// sure it is that the aircraft actually received it.
//
// Heard and ReadBack are separate on purpose. Heard is the aircraft's own
// delivery report. ReadBack is the pilot saying the clearance back correctly.
// A console that conflates the two comes to believe it cleared aircraft that
// were never told anything.
type Clearance struct {
	ID string `json:"id"`
	// Standard is whose air traffic order the clearance was said under — the
	// field's country, read when it was composed — so every later saying of
	// any part of it (again, corrected, asked for) is in the same words
	// (docs/national-standards.md). Empty for a clearance from before it was
	// recorded, which keeps the wording it went out in.
	Standard contract.Standard `json:"standard,omitempty"`
	// Corrected is the one element this clearance was re-said to correct, so
	// the pilot saying back just that element completes the readback.
	Corrected string `json:"corrected,omitempty"`
	// AskedFor is the one element a readback left out and this controller
	// asked for ("read back squawk"). What the pilot owes is that element,
	// and saying it completes the readback: everything else already came back.
	AskedFor string `json:"askedFor,omitempty"`
	Rules    Rules  `json:"rules"`
	// DestinationICAO is the field the dataset resolved, and Destination is
	// what Delivery calls it out loud. An IFR clearance has both; a VFR
	// departure needs neither, because nobody is cleared to anywhere.
	DestinationICAO string `json:"destinationIcao,omitempty"`
	// DestinationFrom and AltitudeFrom say where each element came from. One
	// boolean used to cover both, which made "did the pilot say this" a
	// question with one answer for two facts — and a correction or an amendment
	// has to know which of them it is changing.
	DestinationFrom Source `json:"destinationFrom,omitempty"`
	AltitudeFrom    Source `json:"altitudeFrom,omitempty"`
	// Route is the route this aircraft was cleared on, exactly as it was filed.
	// It is stored because "what route was cleared?" had no durable answer:
	// the clearance said "as filed" and the plan it deferred to could be
	// refetched, amended or gone by the time anybody asked.
	//
	// Empty means no route element was issued. RouteNone says why, and a
	// clearance with neither is not a complete clearance — 4-3-2 d wants a
	// route, and this controller cannot invent one.
	Route     string `json:"route,omitempty"`
	RouteNone string `json:"routeNone,omitempty"`

	Destination string `json:"destination,omitempty"`
	// AltitudeFt is the level the pilot asked for, which is their filed cruise.
	// It is what the clearance is working toward and not always what it
	// assigns: see InitialFt.
	AltitudeFt int `json:"altitudeFt,omitempty"`
	// InitialFt is the level this clearance actually assigns, when that is
	// lower than the one the pilot asked for.
	//
	// A clearance's altitude element is not a wish, it is authority to climb,
	// and a facility may only give away sky it holds. Ottawa Terminal tops out
	// at 12,500 feet, so "climb and maintain flight level three four zero" out
	// of CYOW hands an aircraft twenty-one thousand feet of somebody else's
	// airspace — which is what this said, and what a live flight reported as
	// being cleared off the ground straight to cruise.
	//
	// 4-3-2 e.3 is the sentence for it: assign a level as near as possible to
	// the one requested and tell the pilot when to expect the rest. Zero means
	// the requested level was this facility's to give and AltitudeFt was
	// assigned whole, which is e.2 and the ordinary case at a field whose
	// airspace reaches the filed cruise.
	InitialFt int `json:"initialFt,omitempty"`
	// InitialFrom records where the assigned level came from, so an operator
	// reading a clearance can see whether a boundary decided it.
	InitialFrom string `json:"initialFrom,omitempty"`
	// Information is the ATIS letter the field is broadcasting, and
	// AdviseInformation that this clearance asked the pilot to have it. Both
	// are empty where the field broadcasts none, where the pilot already
	// reported the current one, and where this console could not find out —
	// which are three different silences and only the first is a fact about
	// the field.
	Information       string `json:"information,omitempty"`
	AdviseInformation bool   `json:"adviseInformation,omitempty"`
	// InitialFlightLevel is how the assigned level is said, decided against the
	// field's own transition altitude the same way FlightLevel is for the
	// cruise. They are separate because they are different numbers and a field
	// can sit either side of them: twelve thousand is feet at Ottawa and a
	// flight level where the transition altitude is lower.
	InitialFlightLevel bool `json:"initialFlightLevel,omitempty"`
	// Squawk is four octal digits, kept as the string it is said as so a
	// readback is compared against exactly what went out.
	Squawk               string               `json:"squawk"`
	DepartureFrequencyHz contract.FrequencyHz `json:"departureFrequencyHz,omitempty"`
	// Departure is the procedure this aircraft was cleared out on and the
	// transition it joins the route at, or empty where none was assigned.
	// DepartureNone records why there is none, because a clearance that could
	// have named a procedure and did not is a decision.
	Departure           string `json:"departure,omitempty"`
	DepartureTransition string `json:"departureTransition,omitempty"`
	DepartureNone       string `json:"departureNone,omitempty"`
	// PublishedClimb means the assigned SID supplies the climb instructions and
	// top altitude. AltitudeFt remains the requested cruise level; it is not an
	// instruction to climb there, and is not spoken as one.
	//
	// A procedure with a radar vector segment supplies neither, whatever the
	// profile says about SIDs in general: it ends by handing the aircraft to a
	// controller, so there is no published top altitude to inherit and the
	// clearance carries its own.
	PublishedClimb bool `json:"publishedClimb,omitempty"`
	// ClimbVia is which FAA altitude sentence this clearance carries, and it is
	// a fact about the assigned procedure rather than a choice. 4-3-2 e.4 issues
	// "climb via SID" for a departure with published crossing restrictions and
	// no vector segment; e.5 issues "climb and maintain (altitude)" for one
	// with a vector segment. Note 2 under e.5 is why they cannot be swapped:
	// "maintain (altitude)" over a climb-via procedure cancels the restrictions
	// the procedure exists for.
	//
	// Under climb-via the level the pilot asked for is not assigned. It is what
	// they are told to expect, and the altitude they are climbing to now is on
	// the chart.
	ClimbVia bool `json:"climbVia,omitempty"`
	// ClimbViaTo is ICAO's climb-via: the SID's restrictions flown to the
	// level in InitialFt, which this clearance assigns and the pilot reads
	// back.
	ClimbViaTo bool `json:"climbViaTo,omitempty"`
	// VFR is what kind of VFR flight this is, when the pilot said. It changes
	// nothing about the code and one thing about the words — an aircraft
	// staying in the circuit is not sent to Departure — and it is written down
	// because a local flight and a departing one are different flights to
	// everybody after this position, and identical from it.
	VFR VFRKind `json:"vfr,omitempty"`
	// VoidAt is when this clearance stops being authority to depart, and Void
	// that it has. A field with a tower releases its own departures and needs
	// neither; a field without one has nobody to, so the clearance carries its
	// own limit.
	//
	// Void is not the clearance being withdrawn. The route, the level and the
	// code all still stand — what a passed void time takes away is permission
	// to leave on them, until a new release is given.
	VoidAt time.Time `json:"voidAt"`
	Void   bool      `json:"void,omitempty"`
	// Amended records that this clearance replaced one the aircraft already
	// held. It changes what is said: 7110.65BB 4-2-5 issues a changed route or
	// altitude as an amendment rather than as a fresh clearance, because a
	// pilot needs to know the thing they wrote down is no longer what they
	// have. A correction after a misheard readback is not this — that is the
	// same clearance said again.
	Amended bool `json:"amended,omitempty"`
	// Text is exactly what went out, so a correction or a repeat is the same
	// clearance rather than a second one built from state that has moved.
	Text string `json:"text"`
	// Said is the same clearance in every other language Delivery speaks,
	// worked out with Text, so a repeat to a pilot who chose one is the
	// clearance as it went out in their language too. Empty for a clearance
	// from before it was recorded, which is repeated in English.
	Said     map[contract.Language]string `json:"said,omitempty"`
	Heard    bool                         `json:"heard,omitempty"`
	ReadBack bool                         `json:"readBack,omitempty"`
	// ReadBackAt is when the pilot read it back, which starts the time they
	// have to set the code.
	ReadBackAt time.Time `json:"readBackAt"`
	// IssuedAt is when this clearance was issued, and it is the fence on the
	// public strip: two consoles working one flight through a handover can both
	// finish a turn, and the older clearance must not replace the newer one.
	// The turn's own time would not do — the same clearance is posted twice,
	// once when the radio confirms it and once when the pilot reads it back.
	IssuedAt time.Time `json:"issuedAt"`
	// Posted records that the clearance reached the public board, which is a
	// different fact from having been issued: a store that was unreachable
	// leaves an aircraft cleared and no later position knowing it.
	Posted bool `json:"posted,omitempty"`
	// FlightLevel is how this clearance's altitude is said, decided once
	// against the field's published transition altitude when it was issued.
	// A correction has to say the level the same way the clearance did.
	FlightLevel bool `json:"flightLevel,omitempty"`
	// Reminders counts the times nobody read this clearance back at all; Asked
	// counts the times part of it was missing from a readback that did arrive.
	// Separate budgets because they are separate conversations: a pilot who
	// says nothing and a pilot who says half of it are not the same pilot.
	Reminders uint8 `json:"reminders,omitempty"`
	Asked     uint8 `json:"asked,omitempty"`
	// Unacknowledged records this controller having stopped asking. The
	// clearance stands and the aircraft has it; what it does not have is a
	// readback, and no later position may treat it as though it does.
	Unacknowledged bool `json:"unacknowledged,omitempty"`
}

// words is this clearance as it went out, in whichever language it is asked
// for.
func (c *Clearance) words() contract.Words { return kept(c.Text, c.Said) }

// issue records the words this clearance went out in, in every language.
func (c *Clearance) issue(words contract.Words) {
	c.Text = words.In(contract.LanguageEnglish)
	c.Said = everyLanguage(words)
}

// elements is what this clearance instructed, as data (contract/uplink.go):
// the limit, the procedure, the level it assigns, the code and the departure
// frequency, each only where the words said it. A climb a published SID
// supplies is the procedure's, and no level is given for it. A VFR departure
// is a code and nothing else that is flown.
func (c *Clearance) elements() []contract.Element {
	if c.Rules != RulesIFR {
		if c.Squawk == "" {
			return nil
		}
		return []contract.Element{contract.Squawk(c.Squawk)}
	}
	cleared := contract.Element{Kind: contract.ElementClearedAsFiled, Fix: c.DestinationICAO,
		Procedure: c.Departure, Squawk: c.Squawk, Frequency: c.DepartureFrequencyHz}
	if !c.PublishedClimb && !c.ClimbVia {
		switch {
		case c.InitialFt > 0 && c.InitialFlightLevel:
			level := contract.FlightLevelOf(c.InitialFt / 100)
			cleared.Altitude = &level
		case c.InitialFt > 0:
			level := contract.FeetOf(c.InitialFt)
			cleared.Altitude = &level
		case c.AltitudeFt > 0 && c.FlightLevel:
			level := contract.FlightLevelOf(c.AltitudeFt / 100)
			cleared.Altitude = &level
		case c.AltitudeFt > 0:
			level := contract.FeetOf(c.AltitudeFt)
			cleared.Altitude = &level
		}
	}
	if cleared.Fix == "" {
		return nil
	}
	return []contract.Element{cleared}
}
