package terrain

import (
	"os"
	"path/filepath"
)

// tilesFolder is where a scenery package keeps its one-degree tiles.
const tilesFolder = "Earth nav data"

// SceneryUnder is the global scenery of an X-Plane installation: the whole
// world's, and the demonstration areas beside it. Hawaii, Portland and Juneau
// are only in the second, 35 tiles the first does not have. In many
// installations the first is a link to another disk, because it is sixty
// gigabytes.
func SceneryUnder(installation string) []string {
	if installation == "" {
		return nil
	}
	return []string{
		filepath.Join(installation, "Global Scenery", "X-Plane 12 Global Scenery"),
		filepath.Join(installation, "Global Scenery", "X-Plane 12 Demo Areas"),
	}
}

// HasScenery reports whether a folder holds tiles that can be read. A link to
// a disk that is not mounted, which is what a container sees of one, is no.
func HasScenery(folder string) bool {
	if folder == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(folder, tilesFolder))
	return err == nil && info.IsDir()
}

// DefaultCache is where reduced tiles are kept for one person's console, or
// nowhere on a machine that has no such place.
func DefaultCache() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "zoal-atc", "terrain")
}
