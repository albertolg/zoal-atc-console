package fleet

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// captureSky is what deciding a captured flight's channel asks of the
// published airspace.
type captureSky interface {
	CoveringFacilities(ctx context.Context, latitude, longitude, altitudeFt float64) ([]navdata.Facility, error)
	TerminalCovers(ctx context.Context, airport string, latitude, longitude, altitudeFt float64) (bool, error)
}

// capturePositions is the airport positions a captured flight may be tuned
// to: routing.Directory, whose answer includes a seat bound to another
// position's channel where the field publishes none of its own.
type capturePositions interface {
	Resolve(ctx context.Context, facility string, role contract.Role, tunedTo contract.FrequencyHz) (contract.StationView, bool, error)
}

// captureLeg is which end of its flight a captured aircraft is working
// toward.
type captureLeg int

const (
	legDeparting captureLeg = iota
	legArriving
)

func (l captureLeg) String() string {
	if l == legArriving {
		return "arriving"
	}
	return "departing"
}

// captureVerticalFPM is the vertical speed that says on its own which way a
// flight is going. Slower than this, level or nearly, where along the route it
// is decides.
const captureVerticalFPM = 500

// captured is the position a flight caught aloft is tuned to, and why.
type captured struct {
	ID      string
	Role    contract.Role
	Channel contract.FrequencyHz
	Leg     captureLeg
}

// leg is which end of its flight an aircraft is working toward. A climb is a
// departure and a descent an arrival, whatever the route says. Level, it is
// the end it is nearer along the route it filed, origin through each filed
// place to destination: an arrival flying a dogleg through its STAR is
// further from home than the great circle says.
func leg(path []motion.Point, at motion.Point, verticalFPM *int) captureLeg {
	if verticalFPM != nil {
		switch {
		case *verticalFPM >= captureVerticalFPM:
			return legDeparting
		case *verticalFPM <= -captureVerticalFPM:
			return legArriving
		}
	}
	flown, remaining := progressNM(path, at)
	if flown > remaining {
		return legArriving
	}
	return legDeparting
}

// progressNM is how far along a path the point abeam a position is, and how
// much of the path is left after it. The position is placed on the leg it is
// nearest, as motion.Flight joins a route.
func progressNM(path []motion.Point, at motion.Point) (flown, remaining float64) {
	if len(path) < 2 {
		return 0, 0
	}
	legs := make([]float64, len(path)-1)
	total := 0.0
	for i := range legs {
		legs[i] = motion.DistanceNM(path[i], path[i+1])
		total += legs[i]
	}
	best, bestAway, bestAlong := 0, math.Inf(1), 0.0
	for i, length := range legs {
		along := motion.AlongTrackNM(path[i], path[i+1], at)
		var away float64
		switch {
		case length == 0 || along <= 0:
			along, away = 0, motion.DistanceNM(path[i], at)
		case along >= length:
			along, away = length, motion.DistanceNM(path[i+1], at)
		default:
			away = math.Abs(motion.CrossTrackNM(path[i], path[i+1], at))
		}
		if away < bestAway {
			best, bestAway, bestAlong = i, away, along
		}
	}
	for i := range best {
		flown += legs[i]
	}
	flown += bestAlong
	return flown, total - flown
}

// capturePath is the route a flight filed as points: its origin, each filed
// place, its destination. An end navdata does not know is left off.
func capturePath(origin, destination *motion.Point, fixes []flightplan.Fix) []motion.Point {
	path := make([]motion.Point, 0, len(fixes)+2)
	if origin != nil {
		path = append(path, *origin)
	}
	path = append(path, routePoints(fixes)...)
	if destination != nil {
		path = append(path, *destination)
	}
	return path
}

// captureStation is the channel a flight caught aloft is tuned to: the one
// its own pilot would be on at that point of that flight, not the smallest
// volume it happens to be in (#1181).
//
//   - Arriving inside its destination's tower zone, that tower. Any other
//     tower's zone is not caught, because the only call an airborne aircraft
//     makes to a tower it was not handed to is "inbound" (#1184).
//   - Arriving inside its destination's terminal area, that field's Approach.
//   - Departing inside its origin's terminal area, that field's Departure.
//   - Otherwise the centre or oceanic position over it. A third field's
//     terminal area on the way is overflown on the centre's channel: its
//     Approach takes a check-in as an arrival, as Ottawa Tower took POE2331's.
//     Only where no centre's sky is published there is the smallest volume
//     over it taken.
func captureStation(ctx context.Context, sky captureSky, positions capturePositions, f timetable.Flight,
	at motion.Point, altitudeFt float64, toward captureLeg) (captured, bool, error) {
	covering, err := sky.CoveringFacilities(ctx, at.LatitudeDeg, at.LongitudeDeg, altitudeFt)
	if err != nil || len(covering) == 0 {
		return captured{}, false, err
	}
	origin, destination := airportID(f.Origin), airportID(f.Destination)
	if smallest := covering[0]; smallest.Role == contract.RoleTower {
		if toward != legArriving || airportID(smallest.ICAO) != destination || smallest.Channel() == 0 {
			return captured{}, false, nil
		}
		return captured{ID: smallest.ID(), Role: smallest.Role, Channel: smallest.Channel(), Leg: toward}, true, nil
	}
	field, role := origin, contract.RoleDeparture
	if toward == legArriving {
		field, role = destination, contract.RoleApproach
	}
	if field != "" {
		inside, err := sky.TerminalCovers(ctx, field, at.LatitudeDeg, at.LongitudeDeg, altitudeFt)
		if err != nil {
			return captured{}, false, err
		}
		if inside {
			station, found, err := positions.Resolve(ctx, field, role, 0)
			if err != nil {
				return captured{}, false, err
			}
			if found && station.FrequencyHz != 0 {
				return captured{ID: station.ID, Role: role, Channel: station.FrequencyHz, Leg: toward}, true, nil
			}
		}
	}
	for _, facility := range covering {
		if facility.Role == contract.RoleCenter || facility.Role == contract.RoleOceanic {
			// The sector working the point, where the centre's fields publish
			// its channels.
			if id, channel := facility.PositionAt(at.LatitudeDeg, at.LongitudeDeg, altitudeFt); channel != 0 {
				return captured{ID: id, Role: facility.Role, Channel: channel, Leg: toward}, true, nil
			}
		}
	}
	for _, facility := range covering {
		if facility.Role != contract.RoleTower && facility.Channel() != 0 {
			return captured{ID: facility.ID(), Role: facility.Role, Channel: facility.Channel(), Leg: toward}, true, nil
		}
	}
	return captured{}, false, nil
}

func airportID(icao string) string { return strings.ToUpper(strings.TrimSpace(icao)) }
