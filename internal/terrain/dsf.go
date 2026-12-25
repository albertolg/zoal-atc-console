package terrain

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/bodgit/sevenzip"
)

// The simulator's tiles are DSF files: "XPLNEDSF", a version, and then atoms,
// each a four-letter name written backwards and a length, some holding atoms
// of their own, with an MD5 of it all at the end. The elevation is one raster
// of several in the DEMS atom, and which one is said by the list of names in
// DEFN (developer.x-plane.com, "DSF File Format Specification"). The ones in
// the global scenery are each inside a 7z archive, under the same file name.

const (
	dsfMagic        = "XPLNEDSF"
	dsfVersion      = 1
	dsfFooterBytes  = md5.Size
	sevenZipMagic   = "7z\xBC\xAF\x27\x1C"
	elevationRaster = "elevation"

	// rasterFormat is the part of a raster's flags that says what its numbers
	// are, and rasterPosts the one that says they are points and not areas.
	rasterFormat  = 3
	rasterFloat   = 0
	rasterSigned  = 1
	rasterPosts   = 4
	maxRasterSide = 1 << 14

	// No ground on the earth is outside these, in metres. A raster that says
	// otherwise is not being read as it was written, or has holes in it.
	lowestGround  = -500
	highestGround = 9000
)

// readScenery reads one tile of the simulator's scenery, packed or not.
func readScenery(file *os.File, size int64) (*tile, error) {
	magic := make([]byte, len(dsfMagic))
	if _, err := file.ReadAt(magic, 0); err != nil {
		return nil, fmt.Errorf("read the start of it: %w", err)
	}
	if !strings.HasPrefix(string(magic), sevenZipMagic) {
		return readDSF(file, size)
	}
	archive, err := sevenzip.NewReader(file, size)
	if err != nil {
		return nil, fmt.Errorf("open the archive: %w", err)
	}
	for _, packed := range archive.File {
		if packed.FileInfo().IsDir() {
			continue
		}
		return readPacked(packed)
	}
	return nil, errors.New("the archive is empty")
}

// readPacked reads the tile that is one file of an archive.
func readPacked(packed *sevenzip.File) (*tile, error) {
	contents, err := packed.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s in the archive: %w", packed.Name, err)
	}
	defer func() { _ = contents.Close() }()
	return readDSF(contents, int64(packed.UncompressedSize))
}

// readDSF reads the elevation out of a tile and reduces it. The whole file is
// read even though the elevation is only part of it, so that the MD5 can be
// checked: a bad disk block would otherwise read as ground of the wrong height.
func readDSF(from io.Reader, size int64) (*tile, error) {
	if size < int64(len(dsfMagic))+4+dsfFooterBytes {
		return nil, fmt.Errorf("%d bytes is too short for a DSF", size)
	}
	buffered := bufio.NewReaderSize(from, 1<<16)
	sum := md5.New()
	body := io.TeeReader(io.LimitReader(buffered, size-dsfFooterBytes), sum)

	var start struct {
		Magic   [len(dsfMagic)]byte
		Version int32
	}
	if err := binary.Read(body, binary.LittleEndian, &start); err != nil {
		return nil, fmt.Errorf("read the header: %w", err)
	}
	if string(start.Magic[:]) != dsfMagic || start.Version != dsfVersion {
		return nil, fmt.Errorf("%q version %d is not a DSF this reads", start.Magic, start.Version)
	}
	var found *tile
	elevation := -1
	err := atoms(body, func(name string, inside io.Reader, _ uint32) error {
		switch name {
		case "DEFN":
			return atoms(inside, func(name string, inside io.Reader, _ uint32) error {
				if name != "DEMN" {
					return nil
				}
				names, err := io.ReadAll(inside)
				for i, raster := range bytes.Split(names, []byte{0}) {
					if string(raster) == elevationRaster {
						elevation = i
					}
				}
				return err
			})
		case "DEMS":
			var err error
			found, err = readElevation(inside, elevation)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	footer := make([]byte, dsfFooterBytes)
	if _, err := io.ReadFull(buffered, footer); err != nil {
		return nil, fmt.Errorf("read the checksum: %w", err)
	}
	if !bytes.Equal(footer, sum.Sum(nil)) {
		return nil, errors.New("the checksum does not match: the file is damaged")
	}
	if found == nil {
		return nil, errors.New("there is no elevation in it")
	}
	return found, nil
}

// atoms reads a run of atoms to its end. What visit leaves of one is skipped.
func atoms(from io.Reader, visit func(name string, inside io.Reader, size uint32) error) error {
	for {
		var header [8]byte
		if _, err := io.ReadFull(from, header[:]); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("read an atom: %w", err)
		}
		name := string([]byte{header[3], header[2], header[1], header[0]})
		length := binary.LittleEndian.Uint32(header[4:])
		if length < uint32(len(header)) {
			return fmt.Errorf("atom %q is %d bytes long", name, length)
		}
		inside := &io.LimitedReader{R: from, N: int64(length) - int64(len(header))}
		if err := visit(name, inside, length-uint32(len(header))); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := io.Copy(io.Discard, inside); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if inside.N > 0 {
			return fmt.Errorf("%s: %w", name, io.ErrUnexpectedEOF)
		}
	}
}

// rasterHeader is a DEMI atom: what the numbers in the DEMD after it are.
type rasterHeader struct {
	Version, BytesEach uint8
	Flags              uint16
	Width, Height      uint32
	Scale, Offset      float32
}

// readElevation reads the raster the list of names puts the elevation at.
func readElevation(from io.Reader, wanted int) (*tile, error) {
	if wanted < 0 {
		return nil, errors.New("no raster before it is named elevation")
	}
	var found *tile
	var header rasterHeader
	at := -1
	err := atoms(from, func(name string, inside io.Reader, size uint32) error {
		switch name {
		case "DEMI":
			at++
			return binary.Read(inside, binary.LittleEndian, &header)
		case "DEMD":
			if at != wanted {
				return nil
			}
			var err error
			found, err = header.read(inside, size)
			return err
		}
		return nil
	})
	return found, err
}

// read reduces the numbers the header describes.
func (h *rasterHeader) read(from io.Reader, size uint32) (*tile, error) {
	if h.Width < 2 || h.Height < 2 || h.Width > maxRasterSide || h.Height > maxRasterSide ||
		uint64(h.Width)*uint64(h.Height)*uint64(h.BytesEach) != uint64(size) {
		return nil, fmt.Errorf("a raster of %d by %d, %d bytes each, does not fill %d bytes", h.Width, h.Height, h.BytesEach, size)
	}
	var numbers bytes.Buffer
	if _, err := io.Copy(&numbers, from); err != nil {
		return nil, err
	}
	if numbers.Len() != int(size) {
		return nil, io.ErrUnexpectedEOF
	}
	number, err := h.number(numbers.Bytes())
	if err != nil {
		return nil, err
	}
	scale, offset := float64(h.Scale), float64(h.Offset)
	if scale == 0 {
		scale = 1 // the specification's word for none
	}
	metres := func(index int) float64 { return number(index)*scale + offset }
	for index := range int(h.Width * h.Height) {
		if at := metres(index); !(at >= lowestGround && at <= highestGround) {
			return nil, fmt.Errorf("an elevation of %v metres is not ground", at)
		}
	}
	return (&raster{width: int(h.Width), height: int(h.Height), posts: h.Flags&rasterPosts != 0, metres: metres}).reduce(), nil
}

// number reads one of the raster's numbers as it was written.
func (h *rasterHeader) number(raw []byte) (func(index int) float64, error) {
	signed := h.Flags&rasterFormat == rasterSigned
	switch {
	case h.Flags&rasterFormat == rasterFloat && h.BytesEach == 4:
		return func(i int) float64 {
			return float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:])))
		}, nil
	case h.Flags&rasterFormat > 2 || h.Flags&rasterFormat == rasterFloat:
	case h.BytesEach == 1 && signed:
		return func(i int) float64 { return float64(int8(raw[i])) }, nil
	case h.BytesEach == 1:
		return func(i int) float64 { return float64(raw[i]) }, nil
	case h.BytesEach == 2 && signed:
		return func(i int) float64 { return float64(int16(binary.LittleEndian.Uint16(raw[2*i:]))) }, nil
	case h.BytesEach == 2:
		return func(i int) float64 { return float64(binary.LittleEndian.Uint16(raw[2*i:])) }, nil
	case h.BytesEach == 4 && signed:
		return func(i int) float64 { return float64(int32(binary.LittleEndian.Uint32(raw[4*i:]))) }, nil
	case h.BytesEach == 4:
		return func(i int) float64 { return float64(binary.LittleEndian.Uint32(raw[4*i:])) }, nil
	}
	return nil, fmt.Errorf("a raster of %d-byte numbers with flags %d is not one this reads", h.BytesEach, h.Flags)
}
