package contract

import (
	"fmt"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Uplink elements: what a transmission instructed, as data.
//
// A controller's sentence is for a pilot to hear, and its wording varies by
// role and national standard, so a machine that has to act on it, such as the
// console's own AI pilots, cannot reliably parse it. A transmission therefore
// also carries its content as a list of elements in the shape of CPDLC uplink
// message elements (ICAO Doc 4444, Annex 5), each one instruction with its
// values.
//
// Elements describe a transmission the role has already decided and authorize
// nothing. They never go on the wire to a pilot's socket.
//
// Only what a pilot must do is an element. Wind, the altimeter and where the
// traffic is are information, carried in the words alone; traffic_information
// marks that some was given. docs/architecture/traffic.md, "Uplink elements".

// ElementKind is one kind of instruction. The list is closed: a kind is added
// here, in the role that says it, and in every pilot that flies it.
type ElementKind string

const (
	// Clearance.

	ElementClearedAsFiled ElementKind = "cleared_as_filed" // Fix (limit), Procedure, Altitude, Squawk, Frequency (departure)

	// On the surface.

	ElementPushback       ElementKind = "pushback"         // Fix (the stand), Route (the way pushed, stand first), FacingDeg
	ElementTaxi           ElementKind = "taxi"             // Runway or Fix (a stand), Route, Taxiways, HoldShort
	ElementHoldShort      ElementKind = "hold_short"       // Runway
	ElementCrossRunway    ElementKind = "cross_runway"     // Runway
	ElementHoldPosition   ElementKind = "hold_position"    //
	ElementContinueTaxi   ElementKind = "continue_taxi"    // after hold_position: the taxi already given
	ElementLineUpAndWait  ElementKind = "line_up_and_wait" // Runway
	ElementClearedTakeoff ElementKind = "cleared_takeoff"  // Runway
	ElementVacate         ElementKind = "vacate"           // Runway

	// In the air.

	ElementClimb              ElementKind = "climb"               // Altitude
	ElementDescend            ElementKind = "descend"             // Altitude
	ElementMaintain           ElementKind = "maintain"            // Altitude
	ElementExpectAltitude     ElementKind = "expect_altitude"     // Altitude; never flown
	ElementFlyHeading         ElementKind = "fly_heading"         // Heading, Turn
	ElementThreeSixty         ElementKind = "three_sixty"         // Turn: one full circle, then on as before
	ElementSpeed              ElementKind = "speed"               // SpeedKts
	ElementResumeSpeed        ElementKind = "resume_speed"        //
	ElementDirectTo           ElementKind = "direct_to"           // Fix
	ElementResumeNavigation   ElementKind = "resume_navigation"   // Fix, optional
	ElementClearedArrival     ElementKind = "cleared_arrival"     // Procedure (a STAR), Fix (the limit), optional; Runway (the landing runway), optional
	ElementDescendVia         ElementKind = "descend_via"         // Procedure; Runway (the landing runway), optional
	ElementClearedApproach    ElementKind = "cleared_approach"    // Procedure, Runway; Fix, where it is joined at one; Altitude, not below before that fix, or kept until established where there is none
	ElementClearedVisual      ElementKind = "cleared_visual"      // Runway
	ElementCancelApproach     ElementKind = "cancel_approach"     // the approach cleared is over; a level or heading goes with it
	ElementClearedLand        ElementKind = "cleared_land"        // Runway
	ElementGoAround           ElementKind = "go_around"           //
	ElementHold               ElementKind = "hold"                // Fix
	ElementContact            ElementKind = "contact"             // Station, Frequency
	ElementMonitor            ElementKind = "monitor"             // Station, Frequency
	ElementSquawk             ElementKind = "squawk"              // Squawk
	ElementIdentified         ElementKind = "identified"          // no action
	ElementTrafficInformation ElementKind = "traffic_information" // no action
	ElementStandby            ElementKind = "standby"             // no action
	ElementSayAgain           ElementKind = "say_again"           // no action
	ElementUnable             ElementKind = "unable"              // no action
)

// ElementKinds is every kind, in the order above.
var ElementKinds = []ElementKind{
	ElementClearedAsFiled,
	ElementPushback, ElementTaxi, ElementHoldShort, ElementCrossRunway, ElementHoldPosition, ElementContinueTaxi, ElementLineUpAndWait,
	ElementClearedTakeoff, ElementVacate,
	ElementClimb, ElementDescend, ElementMaintain, ElementExpectAltitude, ElementFlyHeading, ElementThreeSixty, ElementSpeed,
	ElementResumeSpeed, ElementDirectTo, ElementResumeNavigation, ElementClearedArrival, ElementDescendVia, ElementClearedApproach, ElementClearedVisual,
	ElementCancelApproach, ElementClearedLand, ElementGoAround, ElementHold,
	ElementContact, ElementMonitor, ElementSquawk,
	ElementIdentified, ElementTrafficInformation, ElementStandby, ElementSayAgain, ElementUnable,
}

func (k ElementKind) known() bool {
	return slices.Contains(ElementKinds, k)
}

// Altitude is a level as instructed. A flight level and an altitude in feet
// are different instructions even where they are the same height: FL110 is
// flown on standard pressure and 11,000 feet on the local altimeter.
type Altitude struct {
	Feet        int  `json:"feet"`
	FlightLevel bool `json:"flight_level,omitempty"`
}

// FlightLevelOf is a flight level: 110 is FL110.
func FlightLevelOf(level int) Altitude { return Altitude{Feet: level * 100, FlightLevel: true} }

// FeetOf is an altitude in feet.
func FeetOf(feet int) Altitude { return Altitude{Feet: feet} }

// String is the altitude as written: "FL110", "11000 ft".
func (a *Altitude) String() string {
	if a.FlightLevel {
		return fmt.Sprintf("FL%03d", a.Feet/100)
	}
	return fmt.Sprintf("%d ft", a.Feet)
}

// TurnDirection is the direction a heading is turned to.
type TurnDirection string

const (
	TurnEither TurnDirection = ""
	TurnLeft   TurnDirection = "left"
	TurnRight  TurnDirection = "right"
)

// Element is one instruction with its values. Which values a kind carries is
// listed beside it; Validate says which are required.
type Element struct {
	Kind     ElementKind `json:"kind"`
	Altitude *Altitude   `json:"altitude,omitempty"`
	// Heading is in degrees magnetic, as said: 1..360.
	Heading  *int          `json:"heading,omitempty"`
	Turn     TurnDirection `json:"turn,omitempty"`
	SpeedKts *int          `json:"speed_kts,omitempty"`
	// Fix is a navaid, a waypoint, a clearance limit, or a stand to taxi to.
	Fix string `json:"fix,omitempty"`
	// Runway is the end, as said: "24R".
	Runway string `json:"runway,omitempty"`
	// Route is a taxi path over the diagram, resolved by the role.
	Route []geo.Point `json:"route,omitempty"`
	// FacingDeg is the true direction the nose points when a pushback ends,
	// the opposite of the tail direction said: the way it will taxi.
	FacingDeg *float64 `json:"facing_deg,omitempty"`
	// Taxiways are the names said, in order.
	Taxiways []string `json:"taxiways,omitempty"`
	// Procedure is a SID, STAR or approach by name; its legs are navdata's.
	Procedure string `json:"procedure,omitempty"`
	// HoldShort is the runways to stop before, in order along Route.
	HoldShort []string `json:"hold_short,omitempty"`
	// GiveWayAt is a point on Route where another aircraft's taxi joins this
	// one's and goes first: "give way to the E75L". The aircraft stops short
	// of it until that traffic is past.
	GiveWayAt *geo.Point `json:"give_way_at,omitempty"`
	// Passing identifies the aircraft holding clear of GiveWayAt for a continue taxi.
	Passing   string      `json:"passing,omitempty"`
	Squawk    string      `json:"squawk,omitempty"`
	Frequency FrequencyHz `json:"frequency_hz,omitempty"`
	// Station is the published position a frequency belongs to.
	Station string `json:"station,omitempty"`
}

// Validate is whether the element carries what its kind needs.
func (e *Element) Validate() error {
	if !e.Kind.known() {
		return fmt.Errorf("uplink: unknown element kind %q", e.Kind)
	}
	need := func(ok bool, what string) error {
		if !ok {
			return fmt.Errorf("uplink: %s needs %s", e.Kind, what)
		}
		return nil
	}
	switch e.Kind {
	case ElementClearedAsFiled:
		return need(e.Fix != "", "a clearance limit")
	case ElementTaxi:
		return need(e.Runway != "" || e.Fix != "", "a runway or a stand")
	case ElementPushback:
		return need(len(e.Route) >= 2 && e.FacingDeg != nil, "a way to push and a direction to face")
	case ElementHoldShort, ElementCrossRunway, ElementLineUpAndWait, ElementClearedTakeoff, ElementVacate,
		ElementClearedLand, ElementClearedVisual:
		return need(strings.TrimSpace(e.Runway) != "", "a runway")
	case ElementClimb, ElementDescend, ElementMaintain, ElementExpectAltitude:
		return need(e.Altitude != nil && e.Altitude.Feet > 0, "an altitude")
	case ElementFlyHeading:
		return need(e.Heading != nil && *e.Heading >= 1 && *e.Heading <= 360, "a heading of 1 to 360")
	case ElementThreeSixty:
		return need(e.Turn == TurnLeft || e.Turn == TurnRight, "a direction to turn")
	case ElementSpeed:
		return need(e.SpeedKts != nil && *e.SpeedKts > 0, "a speed")
	case ElementDirectTo, ElementHold:
		return need(e.Fix != "", "a fix")
	case ElementClearedApproach:
		return need(e.Procedure != "" || e.Runway != "", "an approach or a runway")
	case ElementClearedArrival, ElementDescendVia:
		return need(e.Procedure != "", "a procedure")
	case ElementContact, ElementMonitor:
		return need(e.Frequency > 0, "a frequency")
	case ElementSquawk:
		return need(len(e.Squawk) == 4 && strings.Trim(e.Squawk, "01234567") == "", "a four-digit octal code")
	}
	return nil
}

// ValidateElements is every element valid.
func ValidateElements(elements []Element) error {
	for _, element := range elements {
		if err := element.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Instructing gives a transmission the elements it said, and returns it.
// Called where the transmission is built, from the same values the words were
// built from.
func Instructing(transmission *Transmission, elements ...Element) *Transmission {
	if transmission == nil || len(elements) == 0 {
		return transmission
	}
	transmission.Elements = append(transmission.Elements, elements...)
	return transmission
}

// Element constructors, so a role writes what it said rather than a struct.

func Climb(to Altitude) Element    { return Element{Kind: ElementClimb, Altitude: &to} }
func Descend(to Altitude) Element  { return Element{Kind: ElementDescend, Altitude: &to} }
func Maintain(at Altitude) Element { return Element{Kind: ElementMaintain, Altitude: &at} }
func FlyHeading(heading int, turn TurnDirection) Element {
	return Element{Kind: ElementFlyHeading, Heading: new(heading), Turn: turn}
}
func ThreeSixty(turn TurnDirection) Element {
	return Element{Kind: ElementThreeSixty, Turn: turn}
}
func Speed(knots int) Element     { return Element{Kind: ElementSpeed, SpeedKts: new(knots)} }
func DirectTo(fix string) Element { return Element{Kind: ElementDirectTo, Fix: fix} }
func Contact(station string, frequency FrequencyHz) Element {
	return Element{Kind: ElementContact, Station: station, Frequency: frequency}
}
func Squawk(code string) Element                       { return Element{Kind: ElementSquawk, Squawk: code} }
func OnRunway(kind ElementKind, runway string) Element { return Element{Kind: kind, Runway: runway} }
func Actionless(kind ElementKind) Element              { return Element{Kind: kind} }

// ContactElements is the contact a handoff says: none where the pilot stays
// on the channel they are on, or where no channel is published, because there
// is nothing to tune.
func ContactElements(position string, channel, own FrequencyHz) []Element {
	if channel == 0 || channel == own {
		return nil
	}
	return []Element{Contact(position, channel)}
}

// Identified is the element of a transmission that says the aircraft is
// identified (radar contact): nothing to do, and the pilot now knows it is
// being watched by this position.
func Identified(also ...Element) []Element {
	return append([]Element{Actionless(ElementIdentified)}, also...)
}
