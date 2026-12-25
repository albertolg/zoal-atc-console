package contract

import "context"

// Settings are the switches a console is started with, read by a controller
// through a port so a test can turn one per role.
type Settings interface {
	Enabled(ctx context.Context, setting string, role Role) (bool, error)
}

// SettingOpenLookups switches the open tier of answering, the one place the
// model's own words reach a radio (docs/architecture/lookups.md).
const SettingOpenLookups = "answer.open_lookups"

// SettingPilotsHearPilots lets real pilots hear each other's calls, spoken in a
// pilot's voice, as they already hear AI pilots' (docs/architecture/traffic.md,
// "The frequency"). Off by default: the call is the pilot's own words, and
// whether others hear them is the operator's choice. It is one setting for
// every role.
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
