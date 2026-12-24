package contract

import "context"

// Settings are the switches a console is started with, read by a controller
// through a port so a test can turn one per role.
//
// The open tier of answering is the one place the model's words reach a radio
// (docs/architecture/lookups.md). Off is the console as it was before that
// tier existed, byte for byte.
type Settings interface {
	Enabled(ctx context.Context, setting string, role Role) (bool, error)
}

// SettingOpenLookups switches the open tier of answering.
const SettingOpenLookups = "answer.open_lookups"

// SettingPilotsHearPilots lets real pilots hear each other's calls, spoken in
// a pilot's voice, as they already hear AI pilots'
// (docs/architecture/traffic.md, "The frequency"). Off by default: a real
// pilot's call is their own words through their own recogniser, and whether
// the others hear that is the operator's choice. It is one setting for every
// role.
const SettingPilotsHearPilots = "radio.pilots_hear_pilots"

// SettingsFunc adapts a function to the port.
type SettingsFunc func(ctx context.Context, setting string, role Role) (bool, error)

func (f SettingsFunc) Enabled(ctx context.Context, setting string, role Role) (bool, error) {
	return f(ctx, setting, role)
}

// FixedSettings are switches set once, when the console starts, the same for
// every role. A setting not in the map is off.
type FixedSettings map[string]bool

func (f FixedSettings) Enabled(_ context.Context, setting string, _ Role) (bool, error) {
	return f[setting], nil
}
