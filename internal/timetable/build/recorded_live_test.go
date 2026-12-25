package build_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/timetable/build"
)

// folder is an archive of days already downloaded, as adsb.lol names them.
type folder string

func (f folder) Open(_ context.Context, day time.Time) (build.Recording, error) {
	parts, err := filepath.Glob(filepath.Join(string(f), "v"+day.Format("2006.01.02")+"-*.tar.*"))
	if err != nil || len(parts) == 0 {
		return build.Recording{}, build.ErrNotPublished
	}
	var readers []io.Reader
	var size int64
	for _, part := range parts { // Glob sorts them
		file, err := os.Open(part)
		if err != nil {
			return build.Recording{}, err
		}
		info, err := file.Stat()
		if err != nil {
			return build.Recording{}, err
		}
		size += info.Size()
		readers = append(readers, file)
	}
	return build.Recording{Tar: io.NopCloser(io.MultiReader(readers...)), Bytes: size}, nil
}

// A whole recorded day against a real installation. ZOAL_ATC_ADSB is a folder
// of adsb.lol's archives, ZOAL_ATC_ADSB_DAY the day to read, ZOAL_ATC_XPLANE
// the installation, and ZOAL_ATC_TIMETABLE_OUT where to leave the result.
func TestARecordedDayBuilds(t *testing.T) {
	archives, day, xplane := os.Getenv("ZOAL_ATC_ADSB"), os.Getenv("ZOAL_ATC_ADSB_DAY"), os.Getenv("ZOAL_ATC_XPLANE")
	if archives == "" || day == "" || xplane == "" {
		t.Skip("ZOAL_ATC_ADSB, ZOAL_ATC_ADSB_DAY and ZOAL_ATC_XPLANE are not all set")
	}
	path := os.Getenv("ZOAL_ATC_TIMETABLE_OUT")
	if path == "" {
		path = filepath.Join(t.TempDir(), "timetable.sqlite")
	}
	builder, err := build.New(xplane, path, folder(archives), build.Config{}, nil)
	require.NoError(t, err)
	started := time.Now()
	require.NoError(t, builder.Build(t.Context(), build.Request{Date: day}))
	built, err := timetable.Open(path)
	require.NoError(t, err)
	defer func() { _ = built.Close() }()
	meta := built.Meta()
	t.Logf("%d flights, %d routed, in %s", meta.Flights, meta.Routed, time.Since(started).Round(time.Second))
	require.Greater(t, meta.Routed, 10_000)
}
