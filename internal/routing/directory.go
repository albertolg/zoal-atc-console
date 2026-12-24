package routing

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Published is the read side of the navdata dataset that routing needs.
type Published interface {
	PublishedStations(ctx context.Context, icaos ...string) ([]navdata.PublishedStation, error)
}

// Enroute is the airspace half of the dataset: who owns the sky an aircraft is
// in. It is optional, because a console can route around airports without it.
type Enroute interface {
	EnrouteStations(ctx context.Context, latitude, longitude, altitudeFt float64) ([]navdata.PublishedStation, error)
}

// Owner narrows that to one facility: the smallest airspace containing a
// point, which is the controller actually working it.
type Owner interface {
	ControllingFacility(ctx context.Context, latitude, longitude, altitudeFt float64) (navdata.Facility, bool, error)
}

// Nearby lists the airports in the dataset with where they are and what they
// publish, so a call from the air can reach a field the aircraft is close to.
type Nearby interface {
	Airports(ctx context.Context) ([]navdata.AirportSummary, error)
}

// Covering is every facility whose airspace contains a point, smallest first.
type Covering interface {
	CoveringFacilities(ctx context.Context, latitude, longitude, altitudeFt float64) ([]navdata.Facility, error)
}

// Terminals answers whether a point is inside an airport's own terminal
// airspace.
type Terminals interface {
	TerminalCovers(ctx context.Context, airport string, latitude, longitude, altitudeFt float64) (bool, error)
}

// DirectoryConfig is what a directory may or may not be given. The published
// dataset is required; a zero config answers from it alone.
type DirectoryConfig struct {
	// SectorModel reads a field's published position names, so a controller
	// naming a channel at a field with several of them names the one that
	// works the aircraft rather than the first in the file.
	SectorModel contract.LanguageModel
	// Staffing and Load open and close a field's positions by how long
	// transmissions wait for their channels and how busy they are
	// (staffing.go). Without them every published position is open, which is
	// what a controller named before staffing existed.
	Staffing Staffing
	Load     frequency.Load
}

// Directory answers one question: at the airport this aircraft is at, on the
// channel it keyed up on, which controller is being called.
//
// There is no staffing file and nothing to keep in step with the charts. A
// facility exists where a pilot is, and the positions it works are the ones the
// simulator's own data publishes for that airport. The console staffs what the
// pilots it can see need, which is the only definition of a facility that
// cannot drift from reality.
type Directory struct {
	published Published
	enroute   Enroute
	owner     Owner
	covering  Covering
	terminals Terminals
	fields    Fields
	version   Versioned
	nearby    Nearby
	// overlying caches, per field, the centre's Approach and Departure bound
	// over a field that publishes neither. The dataset does not change under
	// a directory, so neither does the answer.
	overlying sync.Map
	// model reads a field's own published position names when it publishes
	// several for one role. It is optional: without it, and at every field that
	// publishes one position per role, nothing here calls a provider.
	model contract.LanguageModel
	// failedSectors is when each sector question last failed, by its ID, so it
	// is not asked again for sectorRetry.
	failedSectors sync.Map
	// staffing and load open and close a field's positions by how busy their
	// channels are (staffing.go). Optional: without them every published
	// position is open.
	staffing Staffing
	load     frequency.Load
	now      func() time.Time
}

// clock is the time staffing decides at.
func (d *Directory) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now().UTC()
}

// A directory is also the published position directory a controller may hold,
// so a role can name another role's channel without a second answer to keep in
// step with this one, and the published boundary a controller reads to know
// when an aircraft has left its airspace.
var (
	_ contract.Stations      = (*Directory)(nil)
	_ contract.Airspace      = (*Directory)(nil)
	_ contract.Jurisdictions = (*Directory)(nil)
	_ contract.Sectors       = (*Directory)(nil)
)

func NewDirectory(published Published, cfg DirectoryConfig) (*Directory, error) {
	if published == nil {
		return nil, fmt.Errorf("routing: a navdata dataset is required to resolve what a position transmits on")
	}
	directory := &Directory{published: published, model: cfg.SectorModel, staffing: cfg.Staffing, load: cfg.Load}
	// The same dataset answers all of these questions when it can.
	if enroute, ok := published.(Enroute); ok {
		directory.enroute = enroute
	}
	if nearby, ok := published.(Nearby); ok {
		directory.nearby = nearby
	}
	if owner, ok := published.(Owner); ok {
		directory.owner = owner
	}
	if covering, ok := published.(Covering); ok {
		directory.covering = covering
	}
	if terminals, ok := published.(Terminals); ok {
		directory.terminals = terminals
	}
	if fields, ok := published.(Fields); ok {
		directory.fields = fields
	}
	if version, ok := published.(Versioned); ok {
		directory.version = version
	}
	return directory, nil
}

// Host is the published position a combined one is worked by, or the station
// itself where it is published in its own right.
//
// A field that publishes no Ground has its tower work ground control on the
// tower's channel. That is one controller at one microphone, and the pilot
// should hear one voice: Queenstown's Ground and Tower were two people taking
// turns on 118.1.
func (d *Directory) Host(ctx context.Context, facility, stationID string) string {
	stations, err := d.At(ctx, facility)
	if err != nil {
		return stationID
	}
	for range stations {
		var combined *contract.StationView
		for i := range stations {
			if stations[i].ID == stationID && stations[i].CombinedWith != "" {
				combined = &stations[i]
				break
			}
		}
		if combined == nil {
			return stationID
		}
		if centre, overlying := overlyingHost(*combined); overlying {
			return centre
		}
		next := ""
		for _, other := range stations {
			if other.Role == combined.CombinedWith && other.FrequencyHz == combined.FrequencyHz && other.CombinedWith == "" {
				next = other.ID
				break
			}
		}
		if next == "" {
			return stationID
		}
		stationID = next
	}
	return stationID
}

// At lists the positions this console works at one airport.
func (d *Directory) At(ctx context.Context, facility string) ([]contract.StationView, error) {
	facility = strings.ToUpper(strings.TrimSpace(facility))
	if facility == "" {
		return nil, nil
	}
	published, err := d.published.PublishedStations(ctx, facility)
	if err != nil {
		return nil, err
	}
	stations := make([]contract.StationView, 0, len(published))
	for _, station := range published {
		stations = append(stations, enrouteView(station))
	}
	return d.withOverlyingRadar(ctx, facility, withAbsorbedRoles(stations)), nil
}

// Resolve finds one role's channel at an airport. A combined station may
// therefore bind the same frequency to Ground and Tower without merging their
// implementations.
func (d *Directory) Resolve(ctx context.Context, facility string, role contract.Role, tunedTo contract.FrequencyHz) (contract.StationView, bool, error) {
	stations, err := d.At(ctx, facility)
	if err != nil {
		return contract.StationView{}, false, err
	}
	// The position the aircraft is actually listening to, where the field
	// publishes more than one for this role.
	//
	// This is the frequency the pilot has tuned, and it decides who can talk to
	// them: a controller answers only where the captured radio fact matches its
	// staffed frequency, which `contract.Input.OnFrequency` is the assertion of.
	// Answering "the first one published" makes that assertion false for every
	// pilot on any other position, and a role then decides correctly and
	// refuses to transmit.
	//
	// Toronto is where that was found. CYYZ publishes Ground South on 121.900,
	// Ground North on 121.650 and Ground Center on 119.100, in that order. An
	// aircraft holding short on 119.100 had its transcripts routed by the
	// frequency it keyed up on and was answered normally — and every activation
	// that resolved its own station got 121.900, so the crossing Tower had
	// already approved was built, found the aircraft unaddressable, and was
	// never spoken. It sat at the hold line while 429 outcomes committed
	// `aircraft_not_addressable_on_ground_frequency`.
	for _, station := range stations {
		if station.Role == role && tunedTo != 0 && station.FrequencyHz == tunedTo {
			return station, true, nil
		}
	}
	// Nothing matched, so the first published, which is what this always
	// answered. A pilot who has retuned to something this field does not
	// publish, or who has not reported a frequency yet, is still worked by the
	// position the console staffs — and a role that cannot address them says so
	// for itself rather than being told a station does not exist.
	for _, station := range stations {
		if station.Role == role {
			return station, true, nil
		}
	}
	return contract.StationView{}, false, nil
}

// InTerminalArea reports whether a point is inside the terminal airspace an
// airport publishes.
func (d *Directory) InTerminalArea(ctx context.Context, airport string, latitude, longitude, altitudeFt float64) (bool, error) {
	if d.terminals == nil {
		return false, nil
	}
	return d.terminals.TerminalCovers(ctx, airport, latitude, longitude, altitudeFt)
}
