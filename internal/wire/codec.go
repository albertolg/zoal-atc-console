package wire

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Encode marshals a frame for the wire. It is the only marshal path in the
// repo: encoding/json's HTML escaping is unsafe against this client, so
// json.Marshal must not be called on anything destined for an aircraft.
func Encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("wire: encode: %w", err)
	}
	// Encoder appends a newline, which is not part of the frame.
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// decode reads a frame's type and unmarshals it into the empty frame that
// frameOf gives for that type. A type it gives nothing for is carried as
// Unknown, not refused.
func decode(data []byte, frameOf func(kind string) Frame) (Frame, error) {
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("wire: decode: %w", err)
	}
	if probe.Type == "" {
		return nil, fmt.Errorf("wire: decode: frame has no type")
	}

	frame := frameOf(probe.Type)
	if frame == nil {
		return &Unknown{Type: probe.Type, Raw: append(json.RawMessage(nil), data...)}, nil
	}
	if err := json.Unmarshal(data, frame); err != nil {
		return nil, fmt.Errorf("wire: decode %s: %w", probe.Type, err)
	}
	return frame, nil
}
