package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// recordedField is Ground at a whole airport, for an aircraft taxiing in to a stand.
func recordedField(t *testing.T, airport, runway, stand string, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	surface := recordedSurface(t, airport)
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": stand}), Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	return h.Station(contract.StationView{ID: "GND", Facility: surface.AirportID, FrequencyHz: groundChannel}).Tune(groundChannel)
}

func recordedSurface(t *testing.T, airport string) contract.Surface {
	t.Helper()
	body, err := os.ReadFile("testdata/" + airport + "_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return surface
}

// onStand is an aircraft standing on one of the stands of a recorded field.
func onStand(t *testing.T, airport, name string) contract.WorldView {
	t.Helper()
	surface := recordedSurface(t, airport)
	at := slices.IndexFunc(surface.Nodes, func(node contract.SurfaceNode) bool {
		return node.Kind == contract.SurfaceParking && node.Name == name
	})
	require.GreaterOrEqual(t, at, 0)
	return standingAt(surface.Nodes[at].LatitudeDeg, surface.Nodes[at].LongitudeDeg)
}

// taxiingAt is an aircraft on the ground there, going that fast.
func taxiingAt(latitude, longitude, heading, knots float64) contract.WorldView {
	world := standingAt(latitude, longitude)
	world.Ownship.HeadingDeg, world.Ownship.GroundspeedKts = heading, knots
	return world
}

var (
	// Where ENY3858 waited between the parallels at Miami, just over the line for 08R,
	// and where it was when it was told to hold position.
	betweenTheParallels = taxiingAt(25.802063, -80.282111, 165.6, 0)
	goingOnto08R        = taxiingAt(25.801902, -80.282065, 165.4, 14.3)
	stoppedShortOf08R   = taxiingAt(25.80185, -80.28205, 165.4, 0)
)

// alertedAtMiami is ENY3858 given its taxi to D42 and told to hold position. It is the
// taxi's transmission and the alert's.
func alertedAtMiami(t *testing.T, zones contract.SurfaceZones, hasHeard bool) (h *scenario.Harness, taxi, alert string) {
	t.Helper()
	h = recordedField(t, "kmia", "08R", "D42", zones)
	taxi = issuedTaxi(t, h, betweenTheParallels).ID
	if hasHeard {
		heard(t, h, taxi)
	}
	said := reports(t, h, goingOnto08R).Transmission
	require.NotNil(t, said)
	require.Equal(t, "TEST123, hold position. Hold short of runway zero eight right.", said.Text)
	require.Equal(t, contract.CategorySafetyAlert, said.Category)
	assert.Equal(t, []contract.Element{contract.Actionless(contract.ElementHoldPosition)}, said.Elements)
	return h, taxi, said.ID
}

// ENY3858 and twelve others at Miami were told to hold position with nothing in the
// call a cockpit could act on, and taxied on over 08R. Stopped, it is Tower's to let across.
func TestAnAircraftStoppedByTheRunwayAlertIsOfferedForTheCrossing(t *testing.T) {
	h, _, alert := alertedAtMiami(t, newAuthority(), true)
	heard(t, h, alert)
	assert.Equal(t, "8R", report(t, h, stoppedShortOf08R))
	assert.Equal(t, "crossing", groundState(t, h).OfferedPurpose)
}

// One that did not hear the alert is still going there.
func TestARunwayAlertNobodyHeardIsSaidAgain(t *testing.T) {
	h, _, alert := alertedAtMiami(t, newAuthority(), true)
	require.Nil(t, reports(t, h, goingOnto08R).Transmission, "once")
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: alert, Reason: "not_heard"})
	require.NoError(t, err)
	again := reports(t, h, goingOnto08R).Transmission
	require.NotNil(t, again)
	assert.Equal(t, contract.CategorySafetyAlert, again.Category)
}

// taken is how many pieces of pavement are reserved.
func taken(zones *authority) int {
	count := 0
	for _, held := range zones.held {
		count += len(held)
	}
	return count
}

// SKW5250 at Springfield was told to hold position with its taxi still in line, and
// heard the taxi after it. Dropped from the line, the taxi was never given: its pavement
// goes back, and the aircraft gets another from where it stopped.
func TestATaxiTheAlertOverruledIsGivenAgainOnceStopped(t *testing.T) {
	zones := newAuthority()
	h, taxi, alert := alertedAtMiami(t, zones, false)
	require.NotZero(t, taken(zones))
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: taxi, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	state := groundState(t, h)
	assert.Nil(t, state.Taxi)
	assert.Zero(t, taken(zones), "nothing is reserved for a taxi nobody heard")
	heard(t, h, alert)

	assert.Nil(t, reports(t, h, goingOnto08R).Transmission, "still rolling")
	again := reports(t, h, stoppedShortOf08R).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "taxi to D42")
	assert.Contains(t, again.Text, "hold short of runway zero eight right")
	assert.NotZero(t, taken(zones))

	assert.NotEmpty(t, report(t, h, stoppedShortOf08R), "and is offered to Tower from there")
	assert.Equal(t, "crossing", groundState(t, h).OfferedPurpose)
}

// "Contact Tower" dropped the same way is said again at once: only Tower can let the
// aircraft go on.
func TestContactTowerTheAlertOverruledIsSaidAgain(t *testing.T) {
	h := recordedField(t, "kmia", "08R", "D42", newAuthority())
	heard(t, h, issuedTaxi(t, h, betweenTheParallels).ID)
	runway := report(t, h, betweenTheParallels)
	require.NotEmpty(t, runway)
	sent, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", runway))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	alert := reports(t, h, goingOnto08R).Transmission
	require.NotNil(t, alert)
	require.Equal(t, contract.CategorySafetyAlert, alert.Category)

	_, err = h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: sent.Transmission.ID, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	again := reports(t, h, stoppedShortOf08R).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "contact Tower")
	assert.Equal(t, runway, groundState(t, h).AwayAtTower, "still lent")
}

// AAL461 at Washington stood at the line for 15 with its taxi in line, and the alert went
// out ahead of it. Standing with nothing heard, it is going nowhere.
func TestAnAircraftWaitingForItsTaxiIsNotToldToHoldPosition(t *testing.T) {
	h := recordedField(t, "kdca", "01", "C43", newAuthority())
	atTheLine := taxiingAt(38.858462, -77.039842, 177.1, 0)
	taxi := issuedTaxi(t, h, atTheLine)
	require.Equal(t, "15", taxi.HoldShort)
	assert.Nil(t, reports(t, h, atTheLine).Transmission)

	rolling := reports(t, h, taxiingAt(38.858443, -77.039841, 176.2, 4.6)).Transmission
	require.NotNil(t, rolling, "moving, it is stopped as any other")
	assert.Equal(t, contract.CategorySafetyAlert, rolling.Category)
}

// besideTheRunway is Ground at a small field whose taxiway runs 45 metres from runway 09,
// to a line 600 metres on, with an aircraft alerted on it while it points this way.
func besideTheRunway(t *testing.T, heading float64) *scenario.Harness {
	t.Helper()
	node := func(id string, kind contract.SurfaceNodeKind, runway string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	surface := contract.Surface{
		AirportID: "KXYZ",
		Runways: []contract.Runway{{WidthFt: 60, Ends: []contract.RunwayEnd{
			{Ident: "09", LongitudeDeg: -90.010}, {Ident: "27", LongitudeDeg: -89.990},
		}}},
		Nodes: []contract.SurfaceNode{
			node("a", contract.SurfaceTaxiway, "", 0.0004, -90.001), node("b", contract.SurfaceTaxiway, "", 0.0004, -90.004),
			node("line", contract.SurfaceRunwayHold, "09", 0.0004, -90.0095),
		},
		Edges: []contract.SurfaceEdge{{From: "a", To: "b", Taxiway: "A"}, {From: "b", To: "line", Taxiway: "A"}},
	}
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": "runway 09"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "GND", Facility: "KXYZ", FrequencyHz: groundChannel}).Tune(groundChannel)
	heard(t, h, issuedTaxi(t, h, taxiingAt(0.0004, -90.001, 270, 0)).ID)
	said := reports(t, h, taxiingAt(0.0004, -90.002, heading, 10)).Transmission
	require.NotNil(t, said)
	require.Equal(t, contract.CategorySafetyAlert, said.Category)
	heard(t, h, said.ID)
	return h
}

// The hold ends for one stopped far from any line. Beside the runway with its line ahead
// it is sent on by Ground, once.
func TestAnAircraftStoppedBesideTheRunwayIsSentOn(t *testing.T) {
	h := besideTheRunway(t, 270)
	stopped := taxiingAt(0.0004, -90.0021, 270, 0)
	going := reports(t, h, stopped).Transmission
	require.NotNil(t, going)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway zero niner.", going.Text)
	assert.Nil(t, reports(t, h, stopped).Transmission, "once")
}

// Pointing at the runway, it is for Tower to say.
func TestAnAircraftStoppedPointingAtTheRunwayIsOfferedToTower(t *testing.T) {
	h := besideTheRunway(t, 180)
	stopped := reports(t, h, taxiingAt(0.0004, -90.0021, 180, 0))
	assert.Nil(t, stopped.Transmission, "not sent on")
	assert.Equal(t, [2]string{"09", "crossing"}, [2]string{groundState(t, h).OfferedToTower, groundState(t, h).OfferedPurpose})
}
