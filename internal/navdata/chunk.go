package navdata

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/klauspost/compress/zstd"
)

// Chunks are JSON compressed with zstd.
//
// The design asked for a stable schema and explicitly not Go gob, because a
// dataset outlives the binary that wrote it and must be readable by something
// that is not this Go program. JSON is the most stable schema there is and
// costs nothing here: a chunk is written once per build and read into a
// process-local cache, and zstd removes the verbosity that would otherwise be
// the argument against it.
var (
	encoder, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	decoder, _ = zstd.NewReader(nil)
)

// EncodeChunk renders one chunk and the reference that proves what it is.
func EncodeChunk(kind Kind, key string, value any) ([]byte, ChunkRef, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, ChunkRef{}, fmt.Errorf("navdata: encode %s chunk %s: %w", kind, key, err)
	}
	packed := encoder.EncodeAll(body, nil)
	sum := sha256.Sum256(packed)
	return packed, ChunkRef{
		Kind: kind, Key: key, SHA256: hex.EncodeToString(sum[:]), Bytes: len(packed),
	}, nil
}

// DecodeChunk reads a chunk back, refusing one whose bytes are not what the
// manifest said they would be.
//
// The check is the point of a content-addressed dataset. A chunk that arrived
// truncated, or from a build that was rolled back, must not become an airport
// diagram a controller taxis aircraft across.
func DecodeChunk(ref ChunkRef, packed []byte, into any) error {
	sum := sha256.Sum256(packed)
	if got := hex.EncodeToString(sum[:]); got != ref.SHA256 {
		return fmt.Errorf("navdata: %s chunk %s is not the one the manifest describes", ref.Kind, ref.Key)
	}
	body, err := decoder.DecodeAll(packed, nil)
	if err != nil {
		return fmt.Errorf("navdata: decompress %s chunk %s: %w", ref.Kind, ref.Key, err)
	}
	reader := json.NewDecoder(bytes.NewReader(body))
	reader.DisallowUnknownFields()
	if err := reader.Decode(into); err != nil {
		return fmt.Errorf("navdata: decode %s chunk %s: %w", ref.Kind, ref.Key, err)
	}
	return nil
}
