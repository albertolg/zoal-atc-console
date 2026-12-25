package contract_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var controllerPackages = []string{
	"delivery", "ground", "tower", "departure", "approach", "center", "oceanic",
}

// Controllers may share the contract and neutral domain facts, but may not
// import another controller or infrastructure.
//
// The allowed list is written out rather than made a prefix rule, so that a new
// shared package under atc/ has to be admitted deliberately.
func TestControllerImportBoundaries(t *testing.T) {
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	atcRoot := filepath.Dir(filepath.Dir(current))

	for _, role := range controllerPackages {
		t.Run(role, func(t *testing.T) {
			files, err := filepath.Glob(filepath.Join(atcRoot, role, "*.go"))
			require.NoError(t, err)
			require.NotEmpty(t, files, "%s must exist as its own package", role)

			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") {
					continue
				}
				parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
				require.NoError(t, err)
				assert.Equal(t, role, parsed.Name.Name, "%s must declare package %s", file, role)
				checkImports(t, role, file, parsed)
			}
		})
	}
}

// No controller treats an AI pilot differently from a real one
// (docs/architecture/traffic.md). Track.Simulated exists for the dashboard
// only.
func TestNoControllerReadsSimulated(t *testing.T) {
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	atcRoot := filepath.Dir(filepath.Dir(current))
	for _, role := range controllerPackages {
		files, err := filepath.Glob(filepath.Join(atcRoot, role, "*.go"))
		require.NoError(t, err)
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			source, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.NotContains(t, string(source), ".Simulated", "%s reads whether a pilot is simulated", file)
		}
	}
}

// allowedByControllers is every internal package a controller may import. A
// shared package qualifies only if it holds no role vocabulary and no policy.
//
// atc/contract is the vocabulary and the ports. atc/readback compares a
// transmission with an instruction and returns a verdict; what follows from the
// verdict stays in the role.
//
// atc/answer picks which of the facts a role offers the pilot asked for. It is
// handed keys and returns keys, so it never learns what a key means, and the
// role looks up the value and says it. It also keeps the bookkeeping around a
// question the pilot was told to stand by for, recorded under the role's own
// event names.
var allowedByControllers = map[string]bool{
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract": true,
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback": true,
	"github.com/x-z7a/zoal-atc-console/internal/atc/answer":   true,
	// geo is a place and the arithmetic between two places.
	"github.com/x-z7a/zoal-atc-console/internal/geo": true,
}

func checkImports(t *testing.T, role, file string, parsed *ast.File) {
	t.Helper()
	const module = "github.com/x-z7a/zoal-atc-console/internal/"
	for _, spec := range parsed.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		require.NoError(t, err)
		if !strings.HasPrefix(path, module) {
			continue
		}
		if allowedByControllers[path] {
			continue
		}
		t.Errorf("%s controller imports forbidden internal package %q in %s", role, path, file)
	}
}

func TestNoRolePackageIsHiddenBySymlink(t *testing.T) {
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	atcRoot := filepath.Dir(filepath.Dir(current))
	for _, role := range controllerPackages {
		info, err := os.Lstat(filepath.Join(atcRoot, role))
		require.NoError(t, err)
		assert.Zero(t, info.Mode()&os.ModeSymlink)
	}
}
