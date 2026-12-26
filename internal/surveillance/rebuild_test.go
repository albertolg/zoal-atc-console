package surveillance_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const (
	soon  = 5 * time.Second
	again = 5 * time.Millisecond
)

// slowPictures saves a picture slowly, and says how often it did and whether it
// was ever asked for two of one area at once.
type slowPictures struct {
	surveillance.PictureStore
	takes        time.Duration
	saving       sync.Map // the areas being saved now
	saves        atomic.Int32
	twice        atomic.Bool
	failuresLeft atomic.Int32
}

func (s *slowPictures) SavePicture(ctx context.Context, picture surveillance.Picture) (bool, error) {
	if _, busy := s.saving.LoadOrStore(picture.FacilityID, true); busy {
		s.twice.Store(true)
	}
	defer s.saving.Delete(picture.FacilityID)
	time.Sleep(s.takes)
	if s.failuresLeft.Add(-1) >= 0 {
		return false, context.DeadlineExceeded
	}
	s.saves.Add(1)
	return s.PictureStore.SavePicture(ctx, picture)
}

// sky is shared state that running consoles keep pictures in.
type sky struct {
	t       *testing.T
	client  *redisstore.Client
	streams *redisstore.Streams
	saved   *redisstore.SurveillancePictureStore
}

func newSky(t *testing.T) *sky {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return &sky{t: t, client: client, streams: redisstore.NewStreams(client),
		saved: redisstore.NewSurveillancePictureStore(client, 0)}
}

func (s *sky) start(consumer string, rebuild time.Duration, pictures surveillance.PictureStore) {
	s.t.Helper()
	worker, err := surveillance.NewWorker(redisstore.NewSurveillanceReportStore(s.client), pictures, s.streams,
		surveillance.WorkerConfig{Consumer: consumer, Rebuild: rebuild, ReadBlock: 20 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(s.t, err)
	ctx, cancel := context.WithCancel(s.t.Context())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	s.t.Cleanup(func() { cancel(); assert.NoError(s.t, <-done) })
}

func (s *sky) report(flightID string, altitude float64) {
	s.t.Helper()
	now := time.Now().UTC()
	envelope, err := event.New(fmt.Sprintf("%s:%v", flightID, altitude), event.TypePluginTelemetry, now,
		gateway.TelemetryReport{FlightID: flightID, ObservedAt: now, State: at(37.6213, -122.3790, altitude)})
	require.NoError(s.t, err)
	_, err = s.streams.Publish(s.t.Context(), gateway.TelemetryStream, envelope)
	require.NoError(s.t, err)
}

func (s *sky) shows(want map[string]float64) func() bool {
	return func() bool {
		picture, found, err := s.saved.Picture(s.t.Context(), sfo)
		if err != nil || !found || len(picture.Tracks) != len(want) {
			return false
		}
		for _, track := range picture.Tracks {
			if track.AltitudeFtMSL != want[track.FlightID] {
				return false
			}
		}
		return true
	}
}

// Everybody's last word is on the picture once they have all reported, with
// nobody having to report again: two consoles, many aircraft in one area at
// once, and a picture slower to save than reports are to arrive.
func TestEveryAircraftsLastReportReachesThePicture(t *testing.T) {
	s := newSky(t)
	first := &slowPictures{PictureStore: s.saved, takes: 15 * time.Millisecond}
	second := &slowPictures{PictureStore: s.saved, takes: 10 * time.Millisecond}
	s.start("console-a", 40*time.Millisecond, first)
	s.start("console-b", 40*time.Millisecond, second)

	const aircraft, reports = 20, 10
	want := map[string]float64{}
	var flying sync.WaitGroup
	for i := range aircraft {
		id := fmt.Sprintf("flight-%d", i)
		want[id] = 1000 + reports
		flying.Go(func() {
			for n := range reports {
				s.report(id, float64(1000+n+1))
				time.Sleep(2 * time.Millisecond)
			}
		})
	}
	flying.Wait()

	require.Eventually(t, s.shows(want), soon, again)
	assert.False(t, first.twice.Load(), "one console assembled an area twice at once")
	assert.False(t, second.twice.Load(), "one console assembled an area twice at once")
	assert.Less(t, first.saves.Load()+second.saves.Load(), int32(aircraft*reports/2),
		"reports filed while a picture is being made share the next one")
}

// A report that arrives when the area is not due waits for its next picture,
// and does not need another report to bring that about.
func TestAReportInsideTheIntervalIsShownWhenTheAreaIsNextDue(t *testing.T) {
	s := newSky(t)
	s.start("console-a", 200*time.Millisecond, s.saved)
	s.report("first", 100)
	require.Eventually(t, s.shows(map[string]float64{"first": 100}), soon, again)
	s.report("second", 200)
	assert.Eventually(t, s.shows(map[string]float64{"first": 100, "second": 200}), soon, again)
}

func TestAPictureThatCouldNotBeSavedIsTriedAgain(t *testing.T) {
	s := newSky(t)
	pictures := &slowPictures{PictureStore: s.saved}
	pictures.failuresLeft.Store(2)
	s.start("console-a", 30*time.Millisecond, pictures)
	s.report("only", 100)
	assert.Eventually(t, s.shows(map[string]float64{"only": 100}), soon, again)
}
