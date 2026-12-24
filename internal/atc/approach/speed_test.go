package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func characteristics() contract.AircraftSizes {
	return contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		switch designator {
		case "A319":
			return contract.AircraftSize{WingspanFt: 112, Engine: "jet"}, true
		case "DH8D":
			return contract.AircraftSize{WingspanFt: 93, Engine: "turboprop"}, true
		}
		return contract.AircraftSize{}, false
	})
}

// flying sets what the aircraft is and how fast it says it is going.
func flying(view contract.WorldView, designator string, airspeedKts float64) contract.WorldView {
	view.Ownship.AircraftType = designator
	view.Ownship.IndicatedAirspeedKts = airspeedKts
	return view
}

// withLeader puts an arrival on 08R's final, a number of miles out, flying it.
func withLeader(view contract.WorldView, outboundNM float64) contract.WorldView {
	leader := relativeTo(outboundNM, 0, trueCourse08R, 2000).Ownship
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "leader", Callsign: "JZA123", AircraftType: "DH8D", Class: contract.TrackParticipant,
		LatitudeDeg: leader.LatitudeDeg, LongitudeDeg: leader.LongitudeDeg, AltitudeFtMSL: 2000,
		GroundTrackDeg: trueCourse08R, GroundspeedKts: 140, Motion: contract.MotionMoving,
	})
	return view
}

// Nobody ahead on final: a vector and an approach clearance, and no speed at
// all. Speed control is for spacing (FAA JO 7110.65 5-7-1), and an aircraft is
// left clean as long as circumstances permit.
func TestNoSpeedIsAssignedWithNobodyAhead(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(), flying(relativeTo(-10, 4, 250, 8000), "A319", 250),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
	assert.NotContains(t, result.Transmission.Text, "knots")
}

// withArrival puts an arrival somewhere around 08R's final, flying a track.
func withArrival(view contract.WorldView, id string, outboundNM, leftNM, trackDeg, altitudeFt float64) contract.WorldView {
	at := relativeTo(outboundNM, leftNM, trackDeg, altitudeFt).Ownship
	view.Tracks = append(view.Tracks, contract.Track{
		ID: id, Callsign: "JZA" + id, AircraftType: "B738", Class: contract.TrackParticipant,
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: altitudeFt,
		GroundTrackDeg: trackDeg, GroundspeedKts: 220, Motion: contract.MotionMoving,
	})
	return view
}

// A turbojet with an arrival ahead of it in the sequence is slowed to two one
// zero with its vector, and held at one seven zero to five miles with the
// approach clearance, after it because the clearance cancels a speed said
// before it (5-7-1, 5-7-3). The one ahead is on the same downwind, not yet on
// any final, which is where a sequence is built (A55).
func TestAJetBehindAnArrivalIsSlowedForSpacing(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withArrival(flying(relativeTo(-10, 4, 250, 8000), "A319", 250), "ahead", -6, 4.5, 279, 5000),
		nil, characteristics(), ils08R)

	vectors, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, vectors.Transmission)
	assert.Contains(t, vectors.Transmission.Text, "reduce speed to two one zero, vectors ILS")

	_, err = h.Advance(flown).World(withLeader(flying(relativeTo(15, 4, 279, 3000), "A319", 210), 6)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	turned, err := h.Advance(flown).World(withLeader(flying(relativeTo(15, 2, trueCourse08R+90, 3000), "A319", 210), 6)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission)
	assert.Contains(t, turned.Transmission.Text,
		"cleared ILS runway zero eight right approach, maintain one seven zero knots until five mile final.")
	require.NotNil(t, approachState(t, h).Approach)
	assert.Equal(t, 170, approachState(t, h).Approach.SpeedKts)
}

// A turboprop twenty-odd flying miles behind gains nothing by being slowed,
// as a jet does not.
func TestATurbopropFarBehindIsNotSlowed(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withLeader(flying(relativeTo(-10, 4, 250, 8000), "DH8D", 220), 6),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
}

// A jet already at the speed is not told to fly it, where the same jet at 250
// is (TestAJetBehindAnArrivalOnItsBaseIsSlowed).
func TestAJetAlreadySlowIsNotToldToSlow(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withArrival(flying(relativeTo(15, 4, 279, 3000), "A319", 210), "base", 12, -5, 9, 3000),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
	assert.NotContains(t, result.Transmission.Text, "knots")
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// Into Toronto AC21 was turned onto the final 13.8 miles behind a B738 at 260
// knots indicated, closing on it, and heard no speed (A20).
func TestAJetThirteenMilesBehindIsHeldToOneSeventyOnTheTurnOn(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(),
		withLeader(flying(relativeTo(17, -3, 99, 4000), "A319", 260), 4),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared ILS runway zero eight right approach")
	assert.Contains(t, result.Transmission.Text, "maintain one seven zero knots until five mile final")
}

// The arrival ahead can reach the final after the first vector. The speed is
// asked about again on the next heading, once (A20).
func TestASpeedComesWithALaterVectorWhenTheLeaderReachesFinal(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(), flying(relativeTo(-10, 4, 250, 8000), "A319", 260),
		nil, characteristics(), ils08R)
	first, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.NotContains(t, first.Transmission.Text, "speed", "nobody on final yet")

	base, err := h.Advance(flown).World(withLeader(flying(relativeTo(15, 4, 279, 3000), "A319", 250), 6)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, base.Transmission)
	assert.Contains(t, base.Transmission.Text, "reduce speed to two one zero")
	assert.Equal(t, 210, approachState(t, h).SpeedKts)
}
