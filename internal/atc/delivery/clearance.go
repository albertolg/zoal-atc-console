package delivery

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Clearance is what Delivery gave one aircraft, element by element, and how
// sure it is that the aircraft received it.
//
// Heard is the aircraft's own delivery report. ReadBack is the pilot saying the
// clearance back correctly. They are separate because a clearance can be issued
// and never heard, or heard and never confirmed.
type Clearance struct {
	ID string `json:"id"`
	// Standard is whose air traffic order the clearance was said under, taken
	// from the field's country when it was composed, so that any later saying of
	// it uses the same words (docs/national-standards.md). Empty in older
	// records, which keep the wording they went out in.
	Standard contract.Standard `json:"standard,omitempty"`
	// Corrected is the one element this clearance was re-said to correct, so
	// the pilot saying back just that element completes the readback.
	Corrected string `json:"corrected,omitempty"`
	// AskedFor is the one element a readback left out and this controller asked
	// for ("read back squawk"). Saying it completes the readback.
	AskedFor string `json:"askedFor,omitempty"`
	Rules    Rules  `json:"rules"`
	// DestinationICAO is the field the dataset resolved, and Destination is what
	// Delivery calls it out loud. An IFR clearance has both; a VFR departure
	// needs neither.
	DestinationICAO string `json:"destinationIcao,omitempty"`
	// DestinationFrom and AltitudeFrom say where each element came from. They
	// are separate because a pilot may say one and leave the other to the plan.
	DestinationFrom Source `json:"destinationFrom,omitempty"`
	AltitudeFrom    Source `json:"altitudeFrom,omitempty"`
	// Route is the route this aircraft was cleared on, exactly as it was filed.
	// It is stored because the clearance only says "as filed" and the plan can
	// change or disappear afterwards.
	//
	// Empty means no route element was issued, and RouteNone says why. FAA
	// 7110.65 4-3-2 d requires a route, and this controller cannot invent one.
	Route     string `json:"route,omitempty"`
	RouteNone string `json:"routeNone,omitempty"`

	Destination string `json:"destination,omitempty"`
	// AltitudeFt is the level the pilot asked for, normally their filed cruise.
	// It is not always the level assigned: see InitialFt.
	AltitudeFt int `json:"altitudeFt,omitempty"`
	// InitialFt is the level this clearance actually assigns, when the requested
	// one is not this facility's to give or a SID is flown to a level (see
	// ClimbViaTo). The pilot is told when to expect the rest (4-3-2 e.3). Zero
	// means AltitudeFt was assigned whole (e.2).
	InitialFt int `json:"initialFt,omitempty"`
	// InitialFrom records where the assigned level came from, so an operator
	// reading a clearance can see whether a boundary decided it.
	InitialFrom string `json:"initialFrom,omitempty"`
	// Information is the ATIS letter the field is broadcasting, and
	// AdviseInformation that this clearance asked the pilot to have it. Both are
	// empty where the field broadcasts none, where the pilot already reported
	// the current one, and where this console could not find out.
	Information       string `json:"information,omitempty"`
	AdviseInformation bool   `json:"adviseInformation,omitempty"`
	// InitialFlightLevel is whether InitialFt is said as a flight level, decided
	// against the field's transition altitude. It is separate from FlightLevel
	// because the two levels can sit either side of that altitude.
	InitialFlightLevel bool `json:"initialFlightLevel,omitempty"`
	// Squawk is four octal digits, kept as the string it is said as so a
	// readback is compared against exactly what went out.
	Squawk               string               `json:"squawk"`
	DepartureFrequencyHz contract.FrequencyHz `json:"departureFrequencyHz,omitempty"`
	// Departure is the procedure this aircraft was cleared out on, or empty
	// where none was assigned. DepartureTransition is where it joins the route.
	// DepartureNone records why there is no procedure.
	Departure           string `json:"departure,omitempty"`
	DepartureTransition string `json:"departureTransition,omitempty"`
	DepartureNone       string `json:"departureNone,omitempty"`
	// PublishedClimb means the assigned SID supplies the climb instructions and
	// top altitude. AltitudeFt remains the requested cruise level and is not
	// spoken as an instruction to climb.
	//
	// A procedure with a radar vector segment ends by handing the aircraft to a
	// controller, so it publishes no top altitude and the clearance carries its
	// own.
	PublishedClimb bool `json:"publishedClimb,omitempty"`
	// ClimbVia is which FAA altitude sentence this clearance carries, decided by
	// the assigned procedure. 4-3-2 e.4 issues "climb via SID" for a departure
	// with published crossing restrictions and no vector segment; e.5 issues
	// "climb and maintain (altitude)" for one with a vector segment, or one that names
	// no altitude. They cannot be swapped: "maintain" cancels the published
	// restrictions (e.5 note 2).
	//
	// Under climb-via the level the pilot asked for is only the one to expect.
	ClimbVia bool `json:"climbVia,omitempty"`
	// ClimbViaTo is ICAO's climb-via: the SID's restrictions flown to the
	// level in InitialFt, which this clearance assigns and the pilot reads
	// back.
	ClimbViaTo bool `json:"climbViaTo,omitempty"`
	// VFR is what kind of VFR flight this is, when the pilot said. An aircraft
	// staying in the circuit is not sent to Departure, and later positions need
	// to tell local and departing flights apart.
	VFR VFRKind `json:"vfr,omitempty"`
	// VoidAt is when this clearance stops being authority to depart, and Void
	// that the time has passed. It is set only at a field where nobody releases
	// departures.
	//
	// A void clearance is not withdrawn. Its route, level and code still stand,
	// but the pilot needs a new release to leave on them.
	VoidAt time.Time `json:"voidAt"`
	Void   bool      `json:"void,omitempty"`
	// Amended records that this clearance replaced one the aircraft already
	// held, and is said as an amendment (7110.65BB 4-2-5) so the pilot knows the
	// earlier one no longer applies. A correction after a wrong readback is the
	// same clearance said again, not an amendment.
	Amended bool `json:"amended,omitempty"`
	// Text is exactly what went out, so a correction or a repeat does not
	// rebuild the clearance from state that has since changed.
	Text string `json:"text"`
	// Said is the same clearance in every other language Delivery speaks. Empty
	// in older records, which are repeated in English.
	Said     map[contract.Language]string `json:"said,omitempty"`
	Heard    bool                         `json:"heard,omitempty"`
	ReadBack bool                         `json:"readBack,omitempty"`
	// ReadBackAt is when the pilot read it back, which starts the time they
	// have to set the code.
	ReadBackAt time.Time `json:"readBackAt"`
	// IssuedAt is when this clearance was issued. It fences the public strip:
	// two consoles can both finish a turn during a handover, and the older
	// clearance must not replace the newer one. The turn's own time cannot do
	// this, because one clearance is posted both when the radio confirms it and
	// when the pilot reads it back.
	IssuedAt time.Time `json:"issuedAt"`
	// Posted records that the clearance reached the public board. An issued
	// clearance may not be posted if the store was unreachable.
	Posted bool `json:"posted,omitempty"`
	// FlightLevel is whether the altitude is said as a flight level, decided
	// against the field's transition altitude at issue so that a correction says
	// it the same way.
	FlightLevel bool `json:"flightLevel,omitempty"`
	// Reminders counts the prompts for a clearance nobody read back; Asked
	// counts the prompts for a part missing from a readback that did arrive.
	// Each has its own limit.
	Reminders uint8 `json:"reminders,omitempty"`
	Asked     uint8 `json:"asked,omitempty"`
	// ReminderOwedSince is when the first of a run of reminders still unsaid was
	// decided, which is the place in line of the next (reminder.go).
	ReminderOwedSince time.Time `json:"reminderOwedSince,omitzero"`
	// Unacknowledged records that this controller stopped asking for a readback.
	// The clearance stands, but later positions must not treat it as read back.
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

// elements is what this clearance instructed, as data (contract/uplink.go): the
// limit, the procedure, the level, the code and the departure frequency, each
// only where the words said it. No level is given when a published SID supplies
// the climb. A VFR departure is only a code.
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
