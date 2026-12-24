package weather

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

type memoryStore struct {
	mu   sync.Mutex
	seen map[string]contract.Observation
}

func (m *memoryStore) Record(_ context.Context, o contract.Observation) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[string]contract.Observation{}
	}
	if prev, ok := m.seen[o.Station]; ok && !o.ObservedAt.After(prev.ObservedAt) {
		return false, nil
	}
	m.seen[o.Station] = o
	return true, nil
}

const serviceFile = `2026/11/27 23:00
CYUL 272300Z 24012KT 15SM FEW040 M02/M08 A2992

2026/11/27 23:00
KJFK 272251Z 31015G22KT 10SM FEW050 07/M04 A3001
`

// The manifest names two files; the newer is downloaded once, checked
// against the checksum the manifest gives, and recorded station by station.
func TestServerRecordsTheNewestMETARFile(t *testing.T) {
	sum := md5.Sum([]byte(serviceFile))
	var asked []string
	var mu sync.Mutex
	var service *httptest.Server
	service = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/manifest/"):
			_, _ = fmt.Fprintf(w, `{"products":{"metar":[
				{"url":"%[1]s/old.txt","checksum":"x","created_at_datetime":"2026-11-27T22:45:04+00:00"},
				{"url":"%[1]s/new.txt","checksum":"%[2]s","created_at_datetime":"2026-11-27T23:15:04+00:00"}],
				"nomads":[]}}`, service.URL, hex.EncodeToString(sum[:]))
		case r.URL.Path == "/new.txt":
			_, _ = fmt.Fprint(w, serviceFile)
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()

	store := &memoryStore{}
	reader, err := NewServiceReader(store, ServiceReaderConfig{
		Manifest: service.URL + "/manifest/",
		HTTP:     service.Client(),
		Now:      func() time.Time { return time.Date(2026, 11, 27, 23, 20, 0, 0, time.UTC) },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	applied, err := reader.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if applied != 2 {
		t.Fatalf("recorded %d stations, want 2", applied)
	}
	if got := store.seen["CYUL"].Wind.DirectionDeg; got != 240 {
		t.Fatalf("CYUL wind from %v, want 240", got)
	}
	if asked[0] != "/manifest/2026-11-27T23:20:00Z" {
		t.Fatalf("manifest asked as %q", asked[0])
	}

	// The same file again is not downloaded again.
	again, err := reader.Fetch(context.Background())
	if err != nil || again != -1 {
		t.Fatalf("second fetch = %d, %v; want -1 (unchanged)", again, err)
	}
	downloads := 0
	for _, path := range asked {
		if path == "/new.txt" {
			downloads++
		}
	}
	if downloads != 1 {
		t.Fatalf("downloaded the file %d times, want 1", downloads)
	}
}

// A file that does not match the manifest's checksum records nothing.
func TestServerRefusesAFileThatFailsItsChecksum(t *testing.T) {
	var service *httptest.Server
	service = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/manifest/") {
			_, _ = fmt.Fprintf(w, `{"products":{"metar":[{"url":"%s/f.txt","checksum":"00000000000000000000000000000000","created_at_datetime":"2026-11-27T23:15:04+00:00"}]}}`, service.URL)
			return
		}
		_, _ = fmt.Fprint(w, serviceFile)
	}))
	defer service.Close()

	store := &memoryStore{}
	reader, err := NewServiceReader(store, ServiceReaderConfig{Manifest: service.URL + "/manifest/", HTTP: service.Client()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Fetch(context.Background()); err == nil {
		t.Fatal("a file failing its checksum was accepted")
	}
	if len(store.seen) != 0 {
		t.Fatalf("recorded %d stations from a corrupt file", len(store.seen))
	}
}

// web answers the reader's requests from memory, by URL.
type web struct {
	answer func(*http.Request) (status int, body string, err error)
}

func (w *web) Do(request *http.Request) (*http.Response, error) {
	status, body, err := w.answer(request)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body)),
	}, nil
}

const oneFile = `{"products":{"metar":[
	{"url":"","checksum":"blank","created_at_datetime":"2026-11-27T23:30:04+00:00"},
	{"url":"https://weather.test/new.txt","checksum":"","created_at_datetime":"2026-11-27T23:15:04+00:00"}]}}`

// published is a service with that manifest and that file.
func published(listing, file string) *web {
	return &web{answer: func(request *http.Request) (int, string, error) {
		if strings.HasSuffix(request.URL.Path, "/new.txt") {
			return http.StatusOK, file, nil
		}
		return http.StatusOK, listing, nil
	}}
}

func readerOf(t *testing.T, store Store, service *web) *ServiceReader {
	t.Helper()
	reader, err := NewServiceReader(store, ServiceReaderConfig{
		Manifest: "https://weather.test/manifest/", HTTP: service, Every: time.Millisecond,
		Now: func() time.Time { return time.Date(2026, 11, 27, 23, 20, 0, 0, time.UTC) },
	}, nil)
	require.NoError(t, err)
	return reader
}

func TestAServiceThatCannotBeReadRecordsNothing(t *testing.T) {
	away := errors.New("no route to host")
	for name, service := range map[string]*web{
		"unreachable": {answer: func(*http.Request) (int, string, error) { return 0, "", away }},
		"the manifest is refused": {answer: func(*http.Request) (int, string, error) {
			return http.StatusServiceUnavailable, oneFile, nil
		}},
		"the file is gone": {answer: func(request *http.Request) (int, string, error) {
			if strings.HasSuffix(request.URL.Path, "/new.txt") {
				return http.StatusNotFound, serviceFile, nil
			}
			return http.StatusOK, oneFile, nil
		}},
		"the manifest is not JSON":    published("<html>", serviceFile),
		"the manifest names no METAR": published(`{"products":{"nomads":[]}}`, serviceFile),
		"the file is far too large":   published(oneFile, serviceFile+strings.Repeat("\n", metarFileLimit)),
	} {
		t.Run(name, func(t *testing.T) {
			store := &memoryStore{}
			applied, err := readerOf(t, store, service).Fetch(t.Context())
			require.Error(t, err)
			assert.Zero(t, applied)
			assert.Empty(t, store.seen)
		})
	}
}

// brittleStore refuses the first observation it is given.
type brittleStore struct {
	memoryStore
	refused error
}

func (b *brittleStore) Record(ctx context.Context, observation contract.Observation) (bool, error) {
	if err := b.refused; err != nil {
		b.refused = nil
		return false, err
	}
	return b.memoryStore.Record(ctx, observation)
}

// A file counts as read once all of it is stored. Marked any earlier, the
// stations that were not would wait for the next file.
func TestAFileTheStoreRefusedIsReadAgain(t *testing.T) {
	sum := md5.Sum([]byte(serviceFile))
	listing := strings.Replace(oneFile, `"checksum":""`, `"checksum":"`+hex.EncodeToString(sum[:])+`"`, 1)
	away := errors.New("redis is away")
	store := &brittleStore{refused: away}
	reader := readerOf(t, store, published(listing, serviceFile))

	_, err := reader.Fetch(t.Context())
	require.ErrorIs(t, err, away)
	applied, err := reader.Fetch(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, applied)
	applied, err = reader.Fetch(t.Context())
	require.NoError(t, err)
	assert.Equal(t, -1, applied, "and now it has been read")
}

// One bad answer from the service is not the end of the weather, and the
// console stopping is not a failure.
func TestTheReaderKeepsAskingUntilTheConsoleStops(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	good := published(oneFile, serviceFile)
	asked := 0
	waiting := make(chan struct{})
	store := &memoryStore{}
	reader := readerOf(t, store, &web{answer: func(request *http.Request) (int, string, error) {
		asked++
		switch asked {
		case 1:
			return http.StatusBadGateway, "", nil
		case 2, 3:
			return good.answer(request)
		default:
			// The console stops in the middle of this request.
			close(waiting)
			<-request.Context().Done()
			return 0, "", request.Context().Err()
		}
	}})

	done := make(chan error, 1)
	go func() { done <- reader.Run(ctx) }()
	select {
	case <-waiting:
	case <-time.After(10 * time.Second):
		t.Fatal("the reader stopped asking")
	}
	assert.Equal(t, 240, store.seen["CYUL"].Wind.DirectionDeg, "the answer after the bad one was recorded")
	assert.Contains(t, store.seen, "KJFK")

	stop()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the reader did not stop with its context")
	}
}

func TestAReaderWithNowhereToRecordIsRefused(t *testing.T) {
	reader, err := NewServiceReader(nil, ServiceReaderConfig{}, nil)
	require.Error(t, err)
	assert.Nil(t, reader)
}
