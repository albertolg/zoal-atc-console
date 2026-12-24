package wire

// The taxi_route frame: the route Ground cleared an aircraft along, for the
// cockpit to light as green lead-on lights with a red stop bar at the hold
// short (#1041). Contract in ~/git/zoal-atc/docs/protocol.md.
//
// It nests, as the traffic frame does, and for the same reason it may: it is
// sent only to a client that declared CapabilityTaxiRoute, and such a client
// reads the points array element by element and never looks for a point's key
// in the envelope. The envelope leads with "type", its scalars come before the
// arrays, and the free text — the destination as said and the scenery
// package's folder name — goes last.
const (
	TypeTaxiRoute = "taxi_route"

	// CapabilityTaxiRoute is a client that lights a taxi route.
	CapabilityTaxiRoute = "taxi_route_v1"
)

// TaxiRoute is the frame. A route with no points takes down whatever the same
// station lit before; a route from another station replaces it.
//
// Rev is the station's state version the route was read from, so a cockpit
// drops a frame from the same station older than the one it is showing:
// carriers on two consoles can deliver two projections out of order.
type TaxiRoute struct {
	Type              string           `json:"type"`
	Rev               uint64           `json:"rev"`
	Station           string           `json:"station"`
	RouteID           string           `json:"route_id"`
	Airport           string           `json:"airport"`
	DestinationRunway bool             `json:"destination_runway"`
	Points            []TaxiRoutePoint `json:"points"`
	Taxiways          []string         `json:"taxiways"`
	Destination       string           `json:"destination"`
	Scenery           string           `json:"scenery"`
}

func (*TaxiRoute) FrameType() string { return TypeTaxiRoute }

// TaxiRoutePoint is one place on the route. HoldShort, where it is set, is the
// runway the aircraft stops before here: a stop bar, and the route's end.
type TaxiRoutePoint struct {
	LatDeg    float64 `json:"lat_deg"`
	LonDeg    float64 `json:"lon_deg"`
	HoldShort string  `json:"hold_short,omitempty"`
}

// NewTaxiRoute fills the type and never leaves an array nil, so the client
// sees [] rather than null.
func NewTaxiRoute(route TaxiRoute) *TaxiRoute {
	route.Type = TypeTaxiRoute
	if route.Points == nil {
		route.Points = []TaxiRoutePoint{}
	}
	if route.Taxiways == nil {
		route.Taxiways = []string{}
	}
	return &route
}
