package scenario

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// HUD scenes: what a pilot's HUD would show at one moment of a scenario, written
// for the plugin's preview tool to draw (zoal-atc tools/panel_preview, mode
// hud). Off unless ZOAL_ATC_HUD_SCENES names a directory, so the gate writes
// nothing; with it, a test that calls Scene leaves name.json there.

// SceneLine is one line of the radio log the HUD shows.
type SceneLine struct {
	Kind     string `json:"kind"` // "pilot" or "atc"
	Text     string `json:"text"`
	SpokenBy string `json:"spokenBy,omitempty"`
}

// Scene is the HUD's input at one moment: the callsign, the channel and its
// position, the last few lines, and the menu that position offers.
type Scene struct {
	Callsign    string               `json:"callsign"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz"`
	Role        contract.Role        `json:"role"`
	Station     string               `json:"station"`
	StationName string               `json:"stationName,omitempty"`
	Lines       []SceneLine          `json:"lines"`
	Menu        contract.Menu        `json:"menu"`
}

// said records a line of the scenario's radio log, kept to the last few.
func (h *Harness) said(line SceneLine) {
	if strings.TrimSpace(line.Text) == "" {
		return
	}
	h.lines = append(h.lines, line)
	if len(h.lines) > 3 {
		h.lines = h.lines[len(h.lines)-3:]
	}
}

// Scene writes the HUD's input as it stands now, under name, when
// ZOAL_ATC_HUD_SCENES is set. It never fails a test: a scene is a picture.
func (h *Harness) Scene(ctx context.Context, name string) {
	dir := strings.TrimSpace(os.Getenv("ZOAL_ATC_HUD_SCENES"))
	if dir == "" {
		return
	}
	menu, _, err := h.Menu(ctx)
	if err != nil {
		return
	}
	scene := Scene{
		Callsign: h.flight.Callsign, FrequencyHz: h.station.FrequencyHz,
		Role: h.module.Definition().Role, Station: h.station.ID, StationName: h.station.Name,
		Lines: append([]SceneLine(nil), h.lines...), Menu: menu,
	}
	body, err := json.MarshalIndent(scene, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, name+".json"), body, 0o644)
}
