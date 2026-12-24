package navdata

import (
	"slices"
	"strconv"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A centre's sectors, from the frequencies its fields publish.
//
// A centre is published as one boundary and a flat list of channels, and
// nothing published draws where its sectors are. What is published is the
// other half of the same fact, at the airports: the centre frequency to call
// near each field. Hayden lists Denver Center on 120.475, Aspen lists 119.85,
// 127.1 and 128.65, Thunder Bay lists Winnipeg Centre on 119.2 and 132.125.
// That is the low-altitude sector working the sky over the field, which is
// what a chart supplement prints it for.
//
// So each channel a field under a centre publishes as that centre's is a
// sector position of its own — a person, with a memory of their own and a
// voice of their own — and the sky below sectorCeilingFt is worked by the
// sector whose field is nearest. Measured against the cycle 2612 export, the
// nearest other field's centre frequency is the field's own 77% of the time in
// the US and 73% in Canada; a field is 20 NM from the next one at the median.
// It is an approximation of a boundary, and only that: a sector drawn wrong
// costs a frequency change a few miles early or late, never a pilot sent to a
// channel nobody works.
//
// Above the ceiling, and beyond sectorReachNM of every field, the sky is the
// centre's own position under its plain ID, on the channels no field claims,
// which are usually its high sectors. A centre whose every channel is a
// field's has no such position, and its fields' sectors work all of it. A
// centre no field names is one position, as it always was.

const (
	// sectorCeilingFt is where a field's published centre frequency stops
	// being the sector working the aircraft. A chart supplement prints the
	// centre frequency for an aircraft arriving or departing the field; the
	// high sectors over it are on other channels.
	sectorCeilingFt = 18000
	// sectorReachNM is how far from the nearest field publishing a channel the
	// sector on it is taken to reach. Beyond it nothing published says which
	// sector the sky belongs to.
	sectorReachNM = 60
)

// SectorField is one field under a centre publishing one of the centre's
// channels as the one to call near it.
type SectorField struct {
	Airport      string               `json:"airport"`
	LatitudeDeg  float64              `json:"latitude_deg"`
	LongitudeDeg float64              `json:"longitude_deg"`
	FrequencyHz  contract.FrequencyHz `json:"frequency_hz"`
}

// PlaceSectors records, on every centre, the fields under it that publish one
// of its own channels as the centre to call. published is the export's
// centre channels per airport. It returns how many fields were placed.
//
// It runs after ClaimChannels: a channel a field publishes as a terminal
// position is not a centre sector, whoever else lists it.
func PlaceSectors(facilities []Facility, airports map[string]*Airport, published map[string][]contract.FrequencyHz) int {
	placed := 0
	for ident, channels := range published {
		airport := airports[ident]
		if airport == nil || (airport.LatitudeDeg == 0 && airport.LongitudeDeg == 0) {
			continue
		}
		for index := range facilities {
			facility := &facilities[index]
			if facility.Role != contract.RoleCenter || len(facility.Airspace) == 0 {
				continue
			}
			var here []contract.FrequencyHz
			for _, channel := range channels {
				if facility.Works(channel) && !facility.claimed(channel) && !slices.Contains(here, channel) {
					here = append(here, channel)
				}
			}
			if len(here) == 0 || !facility.Over(airport.LatitudeDeg, airport.LongitudeDeg) {
				continue
			}
			for _, channel := range here {
				facility.Sectors = append(facility.Sectors, SectorField{
					Airport: airport.ICAO, LatitudeDeg: airport.LatitudeDeg,
					LongitudeDeg: airport.LongitudeDeg, FrequencyHz: channel,
				})
				placed++
			}
		}
	}
	for index := range facilities {
		// The export is read from a map: the order is made stable here so two
		// builds of one dataset are one dataset.
		slices.SortFunc(facilities[index].Sectors, func(a, b SectorField) int {
			if a.Airport != b.Airport {
				if a.Airport < b.Airport {
					return -1
				}
				return 1
			}
			return int(a.FrequencyHz) - int(b.FrequencyHz)
		})
	}
	return placed
}

// sector reports whether a channel is one of this centre's field sectors.
func (f *Facility) sector(channel contract.FrequencyHz) bool {
	for _, field := range f.Sectors {
		if field.FrequencyHz == channel {
			return true
		}
	}
	return false
}

// own is the channel of the centre's own position, the one under its plain
// ID: the first it lists that is neither somebody else's nor a field's
// sector, and not a field's recorded broadcast while there is another.
func (f *Facility) own() (contract.FrequencyHz, bool) {
	var fallback contract.FrequencyHz
	for _, channel := range f.Frequencies {
		if f.claimed(channel) || f.sector(channel) {
			continue
		}
		if !f.broadcast(channel) {
			return channel, true
		}
		if fallback == 0 {
			fallback = channel
		}
	}
	return fallback, fallback != 0
}

// PositionID is the position working a channel of this facility: the sector
// on it, where a field publishes it, and otherwise the facility itself.
func (f *Facility) PositionID(channel contract.FrequencyHz) string {
	if f.sector(channel) {
		return f.ID() + "_" + strconv.FormatInt(int64(channel)/1000, 10)
	}
	return f.ID()
}

// PositionAt is the position working the sky at a point inside this facility,
// and the channel it works it on.
func (f *Facility) PositionAt(latitude, longitude, altitudeFt float64) (string, contract.FrequencyHz) {
	if len(f.Sectors) == 0 {
		return f.ID(), f.Channel()
	}
	at := geo.At(latitude, longitude)
	nearest, best := -1, 0.0
	for index, field := range f.Sectors {
		distance := at.DistanceNM(geo.At(field.LatitudeDeg, field.LongitudeDeg))
		if nearest < 0 || distance < best {
			nearest, best = index, distance
		}
	}
	channel, has := f.own()
	if !has || (altitudeFt < sectorCeilingFt && best <= sectorReachNM) {
		sector := f.Sectors[nearest].FrequencyHz
		return f.PositionID(sector), sector
	}
	return f.ID(), channel
}
