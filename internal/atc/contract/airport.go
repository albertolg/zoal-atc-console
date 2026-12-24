package contract

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Airport is one published field as the dataset describes it.
//
// It is deliberately the small set of facts a controller says out loud or
// reasons from: what the place is called, where it is, and the published
// altitudes that decide whether a number is an altitude or a flight level.
// What is needed to taxi on the field is in Surface, and what is needed to fly
// a procedure out of it is not decoded yet.
type Airport struct {
	ICAO string `json:"icao"`
	Name string `json:"name,omitempty"`
	City string `json:"city,omitempty"`
	// Country is the field's own, as the dataset publishes it: an ISO 3166-1
	// alpha-3 code, usually followed by a name ("CAN Canada", "USA United
	// States"). It is here because which air traffic order a facility works to
	// is not something a controller may infer from an identifier, and because a
	// handful of fields have it typed by hand and wrong — so a role reading it
	// has to be able to see that it did not recognise one.
	Country      string  `json:"country,omitempty"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
	ElevationFt  float64 `json:"elevation_ft"`
	// TransitionAltitudeFt is where an altitude becomes a flight level at this
	// field, and TransitionLevelFt the first usable level above it. Both are
	// published per airport and differ by country, so zero means this field
	// published none: a controller then says feet rather than assuming the
	// eighteen thousand that happens to be true in one part of the world.
	TransitionAltitudeFt float64 `json:"transition_altitude_ft,omitempty"`
	TransitionLevelFt    float64 `json:"transition_level_ft,omitempty"`
	// MagneticVariationDeg is east-positive, and it is what turns a course into
	// a heading. See MagneticVariation for where it comes from and how precise
	// it is; zero means the field published no runway it could be read from,
	// and a controller with no variation must not treat true as magnetic.
	MagneticVariationDeg float64 `json:"magnetic_variation_deg,omitempty"`
	// MagneticVariationKnown separates a field with no answer from one whose
	// answer is genuinely zero, which is a real place: the agonic line runs
	// through the middle of the continent.
	MagneticVariationKnown bool `json:"magnetic_variation_known,omitempty"`
	// Procedures are the instrument procedures published for this field. They
	// travel with the airport rather than through a port of their own because
	// the source is organised that way — one file per field — and because
	// everything that asks about a procedure has the airport in its hand.
	Procedures []Procedure `json:"procedures,omitempty"`
	// SafeAltitudes are the field's published minimum sector altitudes: the
	// lowest altitude giving a thousand feet over every obstacle within a
	// radius of a point, by bearing sector. They are the published terrain
	// floor a radar controller here would otherwise read off a minimum
	// vectoring altitude chart, which nothing publishes to this console.
	SafeAltitudes []SafeAltitude `json:"safe_altitudes,omitempty"`
	// Localizers are the field's published localizers, one per runway end
	// that has one. The course is the localizer's own, which is the runway's
	// at most fields and is not at an offset one: an LDA's course does not
	// run down the centreline at all.
	Localizers []Localizer `json:"localizers,omitempty"`
}

// Localizer is one published ILS, localizer or LDA.
type Localizer struct {
	Runway      string      `json:"runway"`
	Ident       string      `json:"ident,omitempty"`
	FrequencyHz FrequencyHz `json:"frequency_hz,omitempty"`
	// CourseTrueDeg is the front course, true.
	CourseTrueDeg float64 `json:"course_true_deg"`
	// LatitudeDeg and LongitudeDeg are the antenna, which the course runs
	// through.
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
	// GlideslopeDeg is the glidepath angle, zero for a localizer alone.
	GlideslopeDeg float64 `json:"glideslope_deg,omitempty"`
}

// LocalizerFor is the localizer serving a runway end.
func (a *Airport) LocalizerFor(runway string) (Localizer, bool) {
	wanted := NormalizeRunway(runway)
	for _, localizer := range a.Localizers {
		if NormalizeRunway(localizer.Runway) == wanted {
			return localizer, true
		}
	}
	return Localizer{}, false
}

// SafeAltitude is one published minimum sector altitude, placed.
type SafeAltitude struct {
	// Centre is the point the sectors are drawn around: the airport, a navaid
	// or a runway threshold.
	CentreLatitudeDeg  float64 `json:"centre_latitude_deg"`
	CentreLongitudeDeg float64 `json:"centre_longitude_deg"`
	// Magnetic says the sector bearings are magnetic, which is how almost all
	// of them are published.
	Magnetic bool         `json:"magnetic,omitempty"`
	Sectors  []SafeSector `json:"sectors"`
}

// SafeSector runs clockwise from its bearing to the next sector's. The bearing
// is the one to the centre, as a chart draws it.
type SafeSector struct {
	FromBearingDeg float64 `json:"from_bearing_deg"`
	RadiusNM       float64 `json:"radius_nm"`
	AltitudeFt     int     `json:"altitude_ft"`
}

// SafeAltitudeAt is the minimum sector altitude over a point: the highest of
// every published sector the point is inside, because two circles that overlap
// both apply. Inside reports whether any did. A point outside every circle is
// answered with the highest sector the field publishes anywhere, which is never
// lower than the terrain the circles were drawn over, and inside is false.
// Nothing published answers zero.
func (a *Airport) SafeAltitudeAt(latitude, longitude float64) (feet int, inside bool) {
	highest := 0
	for _, safe := range a.SafeAltitudes {
		if len(safe.Sectors) == 0 {
			continue
		}
		from, centre := geo.At(latitude, longitude), geo.At(safe.CentreLatitudeDeg, safe.CentreLongitudeDeg)
		distance, bearingTo := from.DistanceNM(centre), from.BearingTo(centre)
		if safe.Magnetic && a.MagneticVariationKnown {
			bearingTo = math.Mod(bearingTo-a.MagneticVariationDeg+720, 360)
		}
		sector := sectorFor(safe.Sectors, bearingTo)
		for _, each := range safe.Sectors {
			highest = max(highest, each.AltitudeFt)
		}
		if distance <= sector.RadiusNM {
			if !inside || sector.AltitudeFt > feet {
				feet = sector.AltitudeFt
			}
			inside = true
		}
	}
	if !inside {
		return highest, false
	}
	return feet, true
}

// sectorFor is the sector a bearing falls in: the one whose bearing is the
// last at or before it, going clockwise.
func sectorFor(sectors []SafeSector, bearing float64) SafeSector {
	best, bestGap := sectors[0], 361.0
	for _, sector := range sectors {
		gap := math.Mod(bearing-sector.FromBearingDeg+720, 360)
		if gap < bestGap {
			best, bestGap = sector, gap
		}
	}
	return best
}

// Approaches are the published approaches to one runway end, in the order the
// field publishes them.
func (a *Airport) Approaches(runway string) []Procedure {
	var out []Procedure
	for _, procedure := range a.Procedures {
		if procedure.Kind == ProcedureApproach && procedure.Serves(runway) {
			out = append(out, procedure)
		}
	}
	return out
}

// Departures are the published departure procedures for one runway end.
func (a *Airport) Departures(runway string) []Procedure {
	var out []Procedure
	for _, procedure := range a.Procedures {
		if procedure.Kind == ProcedureSID && procedure.Serves(runway) {
			out = append(out, procedure)
		}
	}
	return out
}

// FlightLevel reports whether an altitude in feet is said as a flight level at
// this field. A field that published no transition altitude answers no, because
// a level nobody published is a level nobody can be assigned.
func (a *Airport) FlightLevel(feet float64) bool {
	return a.TransitionAltitudeFt > 0 && feet >= a.TransitionAltitudeFt
}

// Airports is the read-only airport-facts port a controller may hold.
//
// Like Surfaces it is a port rather than a field on WorldView: an airport does
// not change on a telemetry tick, and a controller usually wants a field the
// aircraft is nowhere near — the one the pilot asked to be cleared to.
type Airports interface {
	Airport(ctx context.Context, icao string) (Airport, bool, error)
}

// AirportsFunc adapts a function, for tests and small compositions.
type AirportsFunc func(context.Context, string) (Airport, bool, error)

func (f AirportsFunc) Airport(ctx context.Context, icao string) (Airport, bool, error) {
	return f(ctx, icao)
}
