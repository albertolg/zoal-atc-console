package surveillance_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// sfo is the area San Francisco International is in, which is where these
// reports are filed.
var sfo = surveillance.Cell(37.6213, -122.3790)

// facility is the fusion worker over a real Redis, with a clock the test moves.
type facility struct {
	t        *testing.T
	worker   *surveillance.Worker
	pictures *redisstore.SurveillancePictureStore
	now      time.Time
}

func newFacility(t *testing.T, cfg surveillance.WorkerConfig) *facility {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	f := &facility{t: t, now: time.Now().UTC().Truncate(time.Millisecond)}
	f.pictures = redisstore.NewSurveillancePictureStore(client, 0)
	cfg.Consumer = "test"
	if cfg.Rebuild == 0 {
		cfg.Rebuild = -1 // every report, so each step of a test is on the picture
	}
	cfg.Now = func() time.Time { return f.now }
	f.worker, err = surveillance.NewWorker(
		redisstore.NewSurveillanceReportStore(client), f.pictures, redisstore.NewStreams(client),
		cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	return f
}

// report feeds one position report straight into the worker, which is the same
// call the stream loop makes.
func (f *facility) report(flightID string, state *wire.TelemetrySnapshot) {
	f.reportObserved(flightID, state, f.now)
}

func (f *facility) reportObserved(flightID string, state *wire.TelemetrySnapshot, observedAt time.Time) {
	f.t.Helper()
	envelope, err := event.New(flightID+":"+observedAt.String(), event.TypePluginTelemetry, observedAt,
		gateway.TelemetryReport{
			FlightID: flightID, Console: "console-a", Epoch: 1,
			ObservedAt: observedAt, State: state,
		})
	require.NoError(f.t, err)
	require.NoError(f.t, f.worker.Process(context.Background(), envelope))
}

func (f *facility) picture(facilityID string) surveillance.Picture {
	f.t.Helper()
	picture, found, err := f.pictures.Picture(context.Background(), facilityID)
	require.NoError(f.t, err)
	require.True(f.t, found, "no picture for %s", facilityID)
	return picture
}

func (f *facility) tick(d time.Duration) { f.now = f.now.Add(d) }

// at is one aircraft's own position report, seeing the given traffic.
func at(lat, lon, alt float64, traffic ...wire.TrafficTarget) *wire.TelemetrySnapshot {
	status := wire.TrafficKnownEmpty
	if len(traffic) > 0 {
		status = wire.TrafficCurrent
	}
	return &wire.TelemetrySnapshot{
		LatitudeDeg: lat, LongitudeDeg: lon, AltitudeFtMSL: alt,
		AirportID: "KSFO", TrafficStatus: status, Traffic: traffic,
	}
}

func trackFor(picture surveillance.Picture, flightID string) (surveillance.Track, bool) {
	for _, track := range picture.Tracks {
		if track.FlightID == flightID {
			return track, true
		}
	}
	return surveillance.Track{}, false
}

// Every aircraft reports itself, so two close together are two tracks.
func TestTwoRealAircraftCloseTogetherAreNotMerged(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	f.report("pilot-one", at(37.6213, -122.3790, 100))
	f.report("pilot-two", at(37.6214, -122.3791, 110))

	picture := f.picture(sfo)
	require.Len(t, picture.Tracks, 2, "two aircraft on a taxiway are two aircraft")
	one, ok := trackFor(picture, "pilot-one")
	require.True(t, ok)
	two, ok := trackFor(picture, "pilot-two")
	require.True(t, ok)
	assert.NotEqual(t, one.ID, two.ID)
}

// A participant that stops reporting is not gone, and is not current either.
func TestAParticipantThatStopsReportingGoesStaleThenLeaves(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{
		ParticipantFreshness: 10 * time.Second, Coast: 30 * time.Second,
	})

	f.report("quiet", at(37.6213, -122.3790, 100))
	f.report("talkative", at(37.70, -122.45, 2500))
	quiet, ok := trackFor(f.picture(sfo), "quiet")
	require.True(t, ok)
	assert.Equal(t, contract.TrackParticipant, quiet.Class)
	assert.True(t, quiet.Connected)

	// One keeps reporting; the other has gone silent.
	f.tick(15 * time.Second)
	f.report("talkative", at(37.71, -122.46, 2600))
	quiet, ok = trackFor(f.picture(sfo), "quiet")
	require.True(t, ok)
	assert.Equal(t, contract.TrackStaleParticipant, quiet.Class,
		"still on the picture, no longer presented as current")
	assert.False(t, quiet.Connected)

	f.tick(30 * time.Second)
	f.report("talkative", at(37.72, -122.47, 2700))
	_, ok = trackFor(f.picture(sfo), "quiet")
	assert.False(t, ok, "past the coast window a track is dropped rather than shown forever")
}

// Everything the plugin reports about how an aircraft is moving has to survive
// Redis and the coast window, because a conflict on a taxiway turns on which way
// somebody is going rather than only on where.
func TestMotionAndWeightOnWheelsReachTheStoredPicture(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	rolling := at(37.60, -122.36, 12)
	rolling.GroundspeedKts = 15
	rolling.HeadingTrueDeg = 283
	rolling.OnGround = true
	f.report("pilot-one", rolling)

	picture := f.picture(sfo)
	own, found := trackFor(picture, "pilot-one")
	require.True(t, found)
	assert.Equal(t, contract.MotionMoving, own.Motion)
	assert.Equal(t, 283.0, own.GroundTrackDeg, "the sim reports a heading, which on the surface is the track")
	assert.True(t, own.OnGround)
	assert.Equal(t, contract.AccuracyPrecise, own.Accuracy)
	assert.Equal(t, f.now, own.ObservedAt)

	parked := at(37.615, -122.375, 14)
	parked.OnGround = true
	f.report("pilot-two", parked)
	stopped, found := trackFor(f.picture(sfo), "pilot-two")
	require.True(t, found)
	assert.Equal(t, contract.MotionStopped, stopped.Motion, "reported stationary, not merely unmeasured")
	assert.True(t, stopped.OnGround)
}

// A climb rate reaches the picture, each aircraft's own, because it is what tells
// a departure on the extended centreline from an arrival on a downwind: into
// Montreal an A319 climbing out at 2,000 feet a minute was taken for the
// arrival ahead (A58).
func TestClimbRatesReachTheStoredPicture(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	descending := at(37.70, -122.30, 3000)
	descending.GroundspeedKts = 210
	descending.VerticalSpeedFPM = -800
	f.report("pilot-one", descending)

	picture := f.picture(sfo)
	own, found := trackFor(picture, "pilot-one")
	require.True(t, found)
	assert.Equal(t, -800.0, own.VerticalSpeedFpm)

	climbing := at(37.66, -122.33, 5600)
	climbing.GroundspeedKts, climbing.VerticalSpeedFPM = 250, 2000
	f.report("pilot-two", climbing)
	departure, found := trackFor(f.picture(sfo), "pilot-two")
	require.True(t, found)
	assert.Equal(t, 2000.0, departure.VerticalSpeedFpm)
}

// A participant that has gone quiet is still there and is still that aircraft.
// What it stops being is current, and the track's own observation time is how
// a controller finds that out.
func TestAStaleParticipantKeepsItsIdentityAndShowsItsAge(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{
		ParticipantFreshness: 5 * time.Second, Coast: time.Minute,
	})

	reported := f.now
	f.report("pilot-one", at(37.60, -122.36, 500))
	f.tick(30 * time.Second)
	f.report("pilot-two", at(37.61, -122.37, 500))

	picture := f.picture(sfo)
	quiet, found := trackFor(picture, "pilot-one")
	require.True(t, found, "gone and silent are different")
	assert.Equal(t, contract.TrackStaleParticipant, quiet.Class)
	assert.True(t, quiet.Identified(), "it is still the aeroplane it said it was")
	assert.Equal(t, reported, quiet.ObservedAt)
	assert.Equal(t, 30*time.Second, quiet.Age(f.now))
	assert.False(t, quiet.Fresh(f.now, 5*time.Second))
}

func TestAnOutOfOrderReportCannotReplaceNewerOwnship(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	olderAt := f.now
	f.report("pilot-one", at(37.60, -122.36, 500))
	f.tick(2 * time.Second)
	f.report("pilot-one", at(37.70, -122.46, 2500))

	// A slower HA worker finishes the earlier stream delivery after the newer
	// position is already authoritative.
	f.reportObserved("pilot-one", at(37.61, -122.37, 600), olderAt)

	track, found := trackFor(f.picture(sfo), "pilot-one")
	require.True(t, found)
	assert.InDelta(t, 37.70, track.LatitudeDeg, 1e-9)
	assert.InDelta(t, 2500, track.AltitudeFtMSL, 1e-9)
}

// A target keeps one identity as the pilots who can see it change. Without
// that, a controller watching a track sees it vanish and a new one appear in
// the same square of sky.
func TestARevisionMovesWithEveryPicture(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	f.report("pilot-one", at(37.6213, -122.3790, 100))
	first := f.picture(sfo).Revision
	f.tick(time.Second)
	f.report("pilot-one", at(37.6214, -122.3791, 110))
	assert.Greater(t, f.picture(sfo).Revision, first,
		"a slow writer's picture has to be recognisable as the older one")
}

// The picture is filed by area. A pilot at cruise has no nearest airport and
// used to be in no picture at all; an arrival over a small field was in that
// field's and nobody else's (A32).
func TestAReportIsFiledByWhereTheAircraftIsNotItsNearestAirport(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	state := at(37.6213, -122.3790, 35000)
	state.AirportID = ""
	f.report("enroute", state)

	_, found := trackFor(f.picture(sfo), "enroute")
	assert.True(t, found, "in the area it is over, with no airport at all")
	_, found, err := f.pictures.Picture(context.Background(), "")
	require.NoError(t, err)
	assert.False(t, found, "and never under an empty key")
}

// A reporter near the edge of an area is in the next one's picture too, so an
// aircraft just across the line still sees it.
func TestAReporterNearAnEdgeIsInTheNeighbouringPicture(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	// Ten miles south of 38N; the area to the north starts at 38N.
	f.report("near-edge", at(37.84, -123.0, 5000))
	_, found := trackFor(f.picture(surveillance.Cell(38.1, -123.0)), "near-edge")
	assert.True(t, found, "ten miles across the line is still in reach")

	// Far from any edge, it is filed only where it is.
	f.report("middle", at(35.0, -125.0, 5000))
	_, found, err := f.pictures.Picture(context.Background(), surveillance.Cell(37.5, -125.0))
	require.NoError(t, err)
	assert.False(t, found, "two cells away is nobody's business")
}

// What a plugin's TCAS saw is not read from any client: the picture is the
// aircraft reporting themselves. A null-island ownship is no position at all.
func TestOnlyTheAircraftThemselvesAreOnThePicture(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	f.report("participant", at(43.6845, -79.6242, 562,
		wire.TrafficTarget{ID: 0xC01234, Callsign: "GHOST1", LatDeg: 43.6846, LonDeg: -79.6243, AltFtMSL: 562},
		wire.TrafficTarget{}))
	f.report("nowhere", at(0, 0, 0))
	picture := f.picture(surveillance.Cell(43.6845, -79.6242))
	require.Len(t, picture.Tracks, 1)
	assert.Equal(t, "participant", picture.Tracks[0].FlightID)
}

// A burst of reports is recorded as it arrives and assembled into the
// picture at most once an interval: the second report inside it waits for
// the next rebuild rather than costing one of its own.
func TestAnAreaIsRebuiltAtMostOnceAnInterval(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{Rebuild: time.Hour})

	f.report("first", at(37.6213, -122.3790, 100))
	f.report("second", at(37.6214, -122.3791, 110))
	picture := f.picture(sfo)
	require.Len(t, picture.Tracks, 1, "rebuilt once in the interval")
	assert.Equal(t, "first", picture.Tracks[0].FlightID)
}
