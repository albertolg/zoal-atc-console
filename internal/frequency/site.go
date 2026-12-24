package frequency

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	// antennaFt is the least height a radio is taken to be at: a ground
	// station's mast, which is what an aircraft on the ramp is talking through.
	// Two aircraft on the ground hear one another's frequency within 25 miles.
	antennaFt = 100
	// hfBelowHz is where VHF starts. HF follows the earth round, so an oceanic
	// channel has no horizon.
	hfBelowHz contract.FrequencyHz = 30_000_000
)

// Site is where on the earth something is said on a channel.
//
// A VHF channel is reused all over the world, so a channel in use at Memphis is
// not in use at Ottawa (#1384). It is the aircraft's own position, for the
// controller's half of the exchange too: the transmitter a controller speaks
// through is the one near the aircraft it is speaking to.
//
// The zero Site is a place not known, which is in range of everywhere.
type Site struct {
	geo.Point
	// HeightFt is the antenna's height above the surface.
	HeightFt float64
	// Station is the position speaking, where a controller is. One controller
	// has one voice however far apart its aircraft are.
	Station string
}

// SiteOf is where an aircraft is. On the ground its antenna is the mast's
// height and not the field's elevation: Denver's ramp is not a mile up.
func SiteOf(state contract.AircraftState) Site {
	site := Site{Point: state.Position(), HeightFt: antennaFt}
	if !state.OnGround {
		site.HeightFt = max(state.AltitudeFtMSL, antennaFt)
	}
	return site
}

// FieldSite is an airport's own antenna.
func FieldSite(at geo.Point) Site { return Site{Point: at, HeightFt: antennaFt} }

// For is this site with the controller speaking there named.
func (s *Site) For(station string) Site {
	out := *s
	out.Station = station
	return out
}

// Reaches reports whether what is said at one site on a channel is heard at the
// other. VHF goes as far as the radio horizon, 1.23 miles times the square root
// of each antenna's height in feet.
func (s *Site) Reaches(other Site, channel contract.FrequencyHz) bool {
	if channel < hfBelowHz || !s.placed() || !other.placed() {
		return true
	}
	if s.Station != "" && s.Station == other.Station {
		return true
	}
	horizonNM := 1.23 * (math.Sqrt(max(s.HeightFt, antennaFt)) + math.Sqrt(max(other.HeightFt, antennaFt)))
	return s.DistanceNM(other.Point) <= horizonNM
}

func (s *Site) placed() bool { return s.LatitudeDeg != 0 || s.LongitudeDeg != 0 }

// String is the site as a shared record keeps it: "@lat,lon,height,station",
// holding no '|' whatever the station is called.
func (s *Site) String() string {
	return fmt.Sprintf("@%.4f,%.4f,%.0f,%s", s.LatitudeDeg, s.LongitudeDeg, s.HeightFt, url.QueryEscape(s.Station))
}

// ParseSite reads String back; false for anything else.
func ParseSite(written string) (Site, bool) {
	rest, found := strings.CutPrefix(written, "@")
	parts := strings.Split(rest, ",")
	if !found || len(parts) != 4 {
		return Site{}, false
	}
	var numbers [3]float64
	for i := range numbers {
		value, err := strconv.ParseFloat(parts[i], 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return Site{}, false
		}
		numbers[i] = value
	}
	station, err := url.QueryUnescape(parts[3])
	if err != nil {
		return Site{}, false
	}
	return Site{Point: geo.At(numbers[0], numbers[1]), HeightFt: numbers[2], Station: station}, true
}
