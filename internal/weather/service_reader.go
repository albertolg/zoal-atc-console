package weather

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ServiceManifest is X-Plane's weather service: given a moment, it names the
// files the simulator itself downloads, METAR among them (#1226).
const ServiceManifest = "https://weatherservice.x-plane.com/api/v1/manifest/debug/"

const (
	// serviceEvery is how often the manifest is asked. The service generates
	// a file every fifteen minutes; asking more often than that finds the
	// same checksum and downloads nothing.
	serviceEvery = 15 * time.Minute
	// metarFileLimit bounds one download. The world's file is under half a
	// megabyte; a body many times that is not a METAR file.
	metarFileLimit = 16 << 20
)

// ServiceReaderConfig tunes the reader. The zero value reads X-Plane's own
// service.
type ServiceReaderConfig struct {
	Manifest string
	HTTP     interface {
		Do(*http.Request) (*http.Response, error)
	}
	Every time.Duration
	Now   func() time.Time
}

// ServiceReader keeps the console's weather current from X-Plane's weather service.
//
// The client's own copy of the file is the simulator's, sent every ten
// minutes by whichever pilot is connected, and is as old as that simulator's
// last download — a field nobody near it is flying had no weather at all, and
// one a pilot had loaded hours ago kept that hour's wind. The service is where
// that file comes from, so the console reads it at the source, on its own
// schedule, with nobody connected. The client's copy is still read: the store
// fences on observation time, so whichever report is newer stands.
//
// Nothing is sent but the moment asked about.
type ServiceReader struct {
	store Store
	cfg   ServiceReaderConfig
	log   *slog.Logger

	mu      sync.Mutex
	applied string // checksum of the last file recorded
}

// NewServiceReader reads X-Plane's weather service into store.
func NewServiceReader(store Store, cfg ServiceReaderConfig, log *slog.Logger) (*ServiceReader, error) {
	if store == nil {
		return nil, fmt.Errorf("weather: observation store is required")
	}
	if cfg.Manifest == "" {
		cfg.Manifest = ServiceManifest
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Every <= 0 {
		cfg.Every = serviceEvery
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &ServiceReader{store: store, cfg: cfg, log: log}, nil
}

// manifest is the part of the service's answer read here. The GRIB files
// beside the METAR are winds and clouds aloft, which nothing here reads yet.
type manifest struct {
	Products struct {
		METAR []metarFile `json:"metar"`
	} `json:"products"`
}

type metarFile struct {
	URL       string    `json:"url"`
	Checksum  string    `json:"checksum"`
	CreatedAt time.Time `json:"created_at_datetime"`
}

// Run fetches at once and then on every interval until ctx ends. A failed
// fetch is logged and tried again next time: the observations already stored
// stand until they expire, which is what a controller should be reading in
// the meantime.
func (s *ServiceReader) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.Every)
	defer ticker.Stop()
	for {
		if applied, err := s.Fetch(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			s.log.Warn("weather service fetch failed", "error", err)
		} else if applied >= 0 {
			s.log.Info("weather service file recorded", "newer_stations", applied)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Fetch reads the newest METAR file the service names and records every
// observation in it. It returns how many were newer than what was stored, or
// -1 when the newest file is the one recorded last time.
func (s *ServiceReader) Fetch(ctx context.Context) (int, error) {
	now := s.cfg.Now().UTC()
	var listing manifest
	if err := s.getJSON(ctx, s.cfg.Manifest+now.Format(time.RFC3339), &listing); err != nil {
		return 0, fmt.Errorf("weather service manifest: %w", err)
	}
	newest, found := newestMETAR(listing.Products.METAR)
	if !found {
		return 0, fmt.Errorf("weather service manifest names no METAR file")
	}
	s.mu.Lock()
	seen := newest.Checksum != "" && newest.Checksum == s.applied
	s.mu.Unlock()
	if seen {
		return -1, nil
	}

	body, err := s.get(ctx, newest.URL)
	if err != nil {
		return 0, fmt.Errorf("weather service METAR file: %w", err)
	}
	if want := strings.ToLower(strings.TrimSpace(newest.Checksum)); want != "" {
		sum := md5.Sum(body)
		if got := hex.EncodeToString(sum[:]); got != want {
			return 0, fmt.Errorf("weather service METAR file %s: checksum %s, manifest says %s", newest.URL, got, want)
		}
	}

	applied := 0
	for _, observation := range ParseBundle(string(body), now) {
		if observation.ObservedAt.IsZero() {
			continue
		}
		newer, err := s.store.Record(ctx, observation)
		if err != nil {
			return applied, err
		}
		if newer {
			applied++
		}
	}
	s.mu.Lock()
	s.applied = newest.Checksum
	s.mu.Unlock()
	return applied, nil
}

// newestMETAR is the most recently created file the manifest lists.
func newestMETAR(files []metarFile) (metarFile, bool) {
	var newest metarFile
	found := false
	for _, file := range files {
		if strings.TrimSpace(file.URL) == "" {
			continue
		}
		if !found || file.CreatedAt.After(newest.CreatedAt) {
			newest, found = file, true
		}
	}
	return newest, found
}

func (s *ServiceReader) getJSON(ctx context.Context, url string, into any) error {
	body, err := s.get(ctx, url)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
}

func (s *ServiceReader) get(ctx context.Context, url string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := s.cfg.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, metarFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > metarFileLimit {
		return nil, fmt.Errorf("GET %s: more than %d bytes", url, metarFileLimit)
	}
	return body, nil
}
