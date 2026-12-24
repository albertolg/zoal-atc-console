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
// import another controller or infrastructure. This makes package independence
// a build invariant rather than a review convention.
//
// The allowed list is written out rather than made a prefix rule. A prefix rule
// under atc/ would let the next shared package in without anybody deciding to
// admit it, which is how atc/common gets built one useful function at a time.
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
// (docs/architecture/traffic.md, D1). Track.Simulated exists for the
// dashboard's ink; a controller reading it would be worked against a pilot
// nobody flies.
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

// allowedByControllers is every internal package a controller may import.
//
// atc/contract is the vocabulary and the ports. atc/readback is the one
// question that is the same for all seven — whether a transmission repeats an
// instruction — and it is here because it holds no role vocabulary and no
// policy: it compares two pieces of text and returns a verdict, and what each
// role does about that verdict stays in the role.
//
// atc/answer is the third and was admitted on the same argument, deliberately
// tested against the same criterion rather than against family resemblance.
// The question it asks is "of these facts, which was the pilot asking for". It
// is handed an enumeration of keys by the role and returns keys from it, so it
// holds no role vocabulary: it never learns what a key means, which position
// offered it, or what it sounds like on a radio. It authorizes nothing, because
// a key is all it can return — the role looks the value up itself, so nothing
// the model wrote is read onto a radio. And what to do about the answer is the
// role's: which facts to offer, what each one sounds like, and what to say when
// the console does not know all stay in the role's own package.
//
// It also keeps the bookkeeping around that question — the question a pilot was
// stood by for, the timer that brings it back, the answer held one activation —
// because seven roles kept it identically. answer.Desk records under the role's
// own event names and returns a verdict; the role still says every word.
//
// The alternative was seven prompts, seven parsers and seven confidence gates
// for one question, which is the shape that produced the readback move: each
// role grew its own version and each grew its own way of being wrong.
//
// Nothing else goes on this list without the same argument being made and
// won. A package that knows what any role says, or decides what any role does,
// is not shared infrastructure; it is a second controller.
var allowedByControllers = map[string]bool{
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract": true,
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback": true,
	"github.com/x-z7a/zoal-atc-console/internal/atc/answer":   true,
	// geo is a place and the arithmetic between two places: it knows no role
	// vocabulary or phraseology and decides nothing, the same test contract passes.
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
