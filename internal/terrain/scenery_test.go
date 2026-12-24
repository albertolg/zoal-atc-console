package terrain_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
)

// side is the posts along one side of the tiles made here: two gaps to a cell,
// so a cell has three posts each way and shares the outer ones.
const side = 241

// atom is one atom of a DSF: its name written backwards, its length, and what
// is in it.
func atom(name string, inside ...[]byte) []byte {
	body := bytes.Join(inside, nil)
	out := []byte{name[3], name[2], name[1], name[0]}
	out = binary.LittleEndian.AppendUint32(out, uint32(len(body)+8))
	return append(out, body...)
}

// layer is one raster of a tile.
type layer struct {
	flags         uint16
	bytesEach     uint8
	width, height uint32
	scale, offset float32
	data          []byte
}

func (l *layer) atoms() []byte {
	var header bytes.Buffer
	for _, field := range []any{uint8(1), l.bytesEach, l.flags, l.width, l.height, l.scale, l.offset} {
		_ = binary.Write(&header, binary.LittleEndian, field)
	}
	return append(atom("DEMI", header.Bytes()), atom("DEMD", l.data)...)
}

// metres is the elevation layer of a tile whose ground is this high so far
// north and east of its corner, in degrees.
func metres(height func(north, east float64) int16) layer {
	data := make([]byte, 0, 2*side*side)
	for y := range side {
		for x := range side {
			data = binary.LittleEndian.AppendUint16(data,
				uint16(height(float64(y)/(side-1), float64(x)/(side-1))))
		}
	}
	return layer{flags: 5, bytesEach: 2, width: side, height: side, scale: 1, data: data}
}

// dsf is a whole tile, with the elevation behind another raster as it might be.
func dsf(elevation layer) []byte {
	sea := layer{flags: 5, bytesEach: 2, width: 2, height: 2, data: make([]byte, 8)}
	out := append([]byte("XPLNEDSF"), 1, 0, 0, 0)
	out = append(out, atom("HEAD", atom("PROP", []byte("sim/planet\x00earth\x00")))...)
	out = append(out, atom("DEFN", atom("TERT", []byte("grass\x00")), atom("DEMN", []byte("sea_level\x00elevation\x00")))...)
	out = append(out, atom("GEOD", make([]byte, 1000))...)
	out = append(out, atom("DEMS", sea.atoms(), elevation.atoms())...)
	sum := md5.Sum(out)
	return append(out, sum[:]...)
}

// scenery is a folder of tiles.
type scenery struct {
	t    *testing.T
	root string
}

func newScenery(t *testing.T) scenery {
	t.Helper()
	s := scenery{t: t, root: t.TempDir()}
	require.NoError(t, os.Mkdir(filepath.Join(s.root, "Earth nav data"), 0o755))
	return s
}

func (s *scenery) path(latitude, longitude int) string {
	ten := func(degrees int) int { return int(math.Floor(float64(degrees)/10)) * 10 }
	return filepath.Join(s.root, "Earth nav data", fmt.Sprintf("%+03d%+04d", ten(latitude), ten(longitude)),
		fmt.Sprintf("%+03d%+04d.dsf", latitude, longitude))
}

func (s *scenery) put(latitude, longitude int, contents []byte) {
	s.t.Helper()
	path := s.path(latitude, longitude)
	require.NoError(s.t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(s.t, os.WriteFile(path, contents, 0o644))
}

// flat is a tile all of one height.
func (s *scenery) flat(latitude, longitude int, height int16) {
	s.t.Helper()
	s.put(latitude, longitude, dsf(metres(func(float64, float64) int16 { return height })))
}

// summit is a tile all of one height but for one post so far north and east of
// its corner, in posts.
func (s *scenery) summit(latitude, longitude int, height int16, north, east int, top int16) {
	s.t.Helper()
	s.put(latitude, longitude, dsf(metres(func(y, x float64) int16 {
		if int(math.Round(y*(side-1))) == north && int(math.Round(x*(side-1))) == east {
			return top
		}
		return height
	})))
}

// grid is the published minima by corner.
type grid map[[2]int]int

func (g grid) OffRouteMinimum(_ context.Context, latitude, longitude int) (int, bool, error) {
	feet, found := g[[2]int{latitude, longitude}]
	return feet, found, nil
}

// journal is a log that can be read back.
type journal struct {
	mu   sync.Mutex
	text strings.Builder
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.text.Write(p)
}

func (j *journal) count(words string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return strings.Count(j.text.String(), words)
}

const (
	wasReduced = "terrain tile read from the scenery"
	wasMade    = "a kept terrain tile is made again"
	wasRefused = "level=WARN msg=\"a terrain tile cannot be read"
)

func open(t *testing.T, published terrain.Grid, cfg terrain.GroundConfig) (*terrain.Ground, *journal) {
	t.Helper()
	log := &journal{}
	ground, err := terrain.New(published, cfg, slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	require.NoError(t, err)
	return ground, log
}

// ask is the minimum over one place for a state.
func ask(t *testing.T, ground *terrain.Ground, country string, at ...geo.Point) contract.TerrainMinimum {
	t.Helper()
	minimum, err := ground.Minimum(t.Context(), contract.TerrainQuery{Path: at, Country: country})
	require.NoError(t, err)
	return minimum
}

// clock is a time that is moved by hand.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}
