package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// ErrNotPublished is a day adsb.lol has no recording of, or not yet: a day is
// published the day after it ends.
var ErrNotPublished = errors.New("not published by adsb.lol")

// Recording is one recorded day, still packed.
type Recording struct {
	// Tar is the archive, read once from start to end.
	Tar io.ReadCloser
	// Bytes is how long it is.
	Bytes int64
}

const (
	// githubAPI is where adsb.lol's days are listed. A day is a release of the
	// repository for its year, and its archive is split between the assets.
	githubAPI = "https://api.github.com"
	userAgent = "zoal-atc-console"
	// stalledFor is how long a download may bring nothing before it is
	// asked for again from where it stopped.
	stalledFor = time.Minute
	// attempts is how many times in a row a download may bring nothing at all
	// before the day is given up.
	attempts = 6
)

// AdsbLol is adsb.lol's daily history (ODbL 1.0), read from its GitHub
// releases. A day is some 3.5 GB and is never written to disk.
type AdsbLol struct {
	// API is the GitHub API; empty is GitHub's own.
	API string
	// Client makes the requests; nil is http.DefaultClient.
	Client *http.Client
	// Wait is the pause before asking again; zero is a second, and it doubles.
	Wait time.Duration
}

type asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

// Open starts reading one day, or answers ErrNotPublished.
func (a *AdsbLol) Open(ctx context.Context, day time.Time) (Recording, error) {
	api := a.API
	if api == "" {
		api = githubAPI
	}
	url := fmt.Sprintf("%s/repos/adsblol/globe_history_%d/releases/tags/v%s-planes-readsb-prod-0",
		api, day.Year(), day.Format("2006.01.02"))
	asking, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	response, err := a.get(asking, url, 0)
	if err != nil {
		return Recording{}, fmt.Errorf("find %s: %w", day.Format(time.DateOnly), err)
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Recording{}, fmt.Errorf("%s: %w", day.Format(time.DateOnly), ErrNotPublished)
	default:
		return Recording{}, fmt.Errorf("find %s: GitHub answered %s", day.Format(time.DateOnly), response.Status)
	}
	var release struct {
		Assets []asset `json:"assets"`
	}
	if err := json.NewDecoder(response.Body).Decode(&release); err != nil {
		return Recording{}, fmt.Errorf("find %s: %w", day.Format(time.DateOnly), err)
	}
	var parts []asset
	var size int64
	for _, part := range release.Assets {
		if strings.Contains(part.Name, ".tar") {
			parts = append(parts, part)
			size += part.Size
		}
	}
	if len(parts) == 0 {
		return Recording{}, fmt.Errorf("%s: %w", day.Format(time.DateOnly), ErrNotPublished)
	}
	// .tar.aa, .tar.ab: the archive in order.
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })
	return Recording{Tar: &download{ctx: ctx, from: a, parts: parts}, Bytes: size}, nil
}

func (a *AdsbLol) get(ctx context.Context, url string, offset int64) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", userAgent)
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(request)
}

// download reads an archive's parts end to end as one, going on from the byte
// it had reached whenever the connection is lost.
type download struct {
	ctx   context.Context
	from  *AdsbLol
	parts []asset
	// at is how much of the first of parts has been read.
	at     int64
	body   io.ReadCloser
	stall  *time.Timer
	cancel context.CancelFunc
	failed int
}

// Read reads on, across parts and lost connections.
func (d *download) Read(p []byte) (int, error) {
	for {
		if err := d.ctx.Err(); err != nil {
			return 0, err
		}
		if len(d.parts) == 0 {
			return 0, io.EOF
		}
		if d.at >= d.parts[0].Size {
			d.hangUp()
			d.parts, d.at = d.parts[1:], 0
			continue
		}
		err := d.dial()
		if err == nil {
			d.stall.Reset(stalledFor)
			var n int
			left := d.parts[0].Size - d.at
			n, err = d.body.Read(p[:min(int64(len(p)), left)])
			if n > 0 {
				d.at += int64(n)
				d.failed = 0
				return n, nil
			}
			if err == nil {
				continue
			}
		}
		d.hangUp()
		if d.failed++; d.failed >= attempts {
			return 0, fmt.Errorf("download %s: %w", d.parts[0].Name, err)
		}
		wait := d.from.Wait
		if wait <= 0 {
			wait = time.Second
		}
		select {
		case <-d.ctx.Done():
			return 0, d.ctx.Err()
		case <-time.After(wait << (d.failed - 1)):
		}
	}
}

// dial asks for the part being read from the byte reached, unless it is
// already being read.
func (d *download) dial() error {
	if d.body != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(d.ctx)
	d.cancel, d.stall = cancel, time.AfterFunc(stalledFor, cancel)
	response, err := d.from.get(ctx, d.parts[0].URL, d.at)
	if err != nil {
		return err
	}
	d.body = response.Body
	switch {
	case response.StatusCode == http.StatusPartialContent:
	case response.StatusCode == http.StatusOK && d.at == 0:
	case response.StatusCode == http.StatusOK:
		return errors.New("the server does not go on from where a download stopped")
	default:
		return fmt.Errorf("the server answered %s", response.Status)
	}
	return nil
}

func (d *download) hangUp() {
	if d.stall != nil {
		d.stall.Stop()
		d.cancel()
		d.stall, d.cancel = nil, nil
	}
	if d.body != nil {
		_ = d.body.Close()
		d.body = nil
	}
}

// Close stops the download.
func (d *download) Close() error {
	d.hangUp()
	d.parts = nil
	return nil
}
