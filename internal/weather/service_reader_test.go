package weather

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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
