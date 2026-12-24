package terrain

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// keptMagic opens a reduced tile on disk. Its last two figures are the
// version: a change to what is kept, or to how a tile is reduced, is a new one,
// and the old files are then made again.
const keptMagic = "ZOALTR01"

// source is the scenery file a reduced tile was made from. Another size or
// time is another file, and what was kept of the old one is not used.
type source struct {
	Size     int64
	Modified int64
}

func sourceOf(info fs.FileInfo) source {
	return source{Size: info.Size(), Modified: info.ModTime().UnixNano()}
}

// keptTile is the file's layout, less the CRC-32 of it all at the end.
type keptTile struct {
	Magic           [len(keptMagic)]byte
	Source          source
	Highest, Lowest [cellsPerTile]int16
}

// cache is reduced tiles in a folder that several consoles may share. The
// empty one keeps nothing.
type cache string

func (c cache) path(s square) string { return filepath.Join(string(c), s.String()+".terrain") }

// read is what was kept of a tile. fs.ErrNotExist is nothing kept, and any
// other error a file that cannot be used and should be made again.
func (c cache) read(s square, from source) (*tile, error) {
	if c == "" {
		return nil, fs.ErrNotExist
	}
	raw, err := os.ReadFile(c.path(s))
	if err != nil {
		return nil, err
	}
	var kept keptTile
	body := len(raw) - crc32.Size
	if body != binary.Size(kept) || crc32.ChecksumIEEE(raw[:body]) != binary.LittleEndian.Uint32(raw[body:]) {
		return nil, errors.New("it is damaged")
	}
	if _, err := binary.Decode(raw[:body], binary.LittleEndian, &kept); err != nil {
		return nil, err
	}
	if string(kept.Magic[:]) != keptMagic {
		return nil, fmt.Errorf("it is version %q and this is %q", kept.Magic, keptMagic)
	}
	if kept.Source != from {
		return nil, fmt.Errorf("it was made from a file of %d bytes of %s, and the scenery's is now %d of %s",
			kept.Source.Size, time.Unix(0, kept.Source.Modified).UTC().Format(time.RFC3339),
			from.Size, time.Unix(0, from.Modified).UTC().Format(time.RFC3339))
	}
	return (&tile{highest: kept.Highest, lowest: kept.Lowest}).measure(), nil
}

// write keeps a tile. It is written beside its place and moved there, so
// another console reads the old file or the new one and never half of either.
func (c cache) write(s square, from source, t *tile) error {
	if c == "" {
		return nil
	}
	kept := keptTile{Source: from, Highest: t.highest, Lowest: t.lowest}
	copy(kept.Magic[:], keptMagic)
	var out bytes.Buffer
	if err := binary.Write(&out, binary.LittleEndian, kept); err != nil {
		return err
	}
	raw := binary.LittleEndian.AppendUint32(out.Bytes(), crc32.ChecksumIEEE(out.Bytes()))

	file, err := os.CreateTemp(string(c), s.String()+".*.new")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }() // nothing is there once it has been moved
	_, err = file.Write(raw)
	// The other consoles may run as somebody else.
	err = errors.Join(err, file.Chmod(0o644), file.Close())
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), c.path(s))
}
