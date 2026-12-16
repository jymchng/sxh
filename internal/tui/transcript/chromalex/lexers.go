package chromalex

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/alecthomas/chroma/v2"
)

//go:embed embedded
var embedded embed.FS

// This package is chroma v2.27.0's lexers package (MIT, see LICENSE)
// with one change for sxh (PERF-BOOT-09): the registry is built on first
// use instead of at package init, so the 279 embedded lexer definitions
// are not parsed when sxh starts. The registration order is the
// original's: the embedded lexers (sorted), then the lexers of the Go
// files in package initialisation order, then the analysers the init
// functions of dns.go, mysql.go and zed.go set (in that file order).
// TestLazyRegistryMatchesChroma checks it against chroma's own.

var (
	registryOnce sync.Once
	registry     *chroma.LexerRegistry
	// pending are the lexers registered by the package's Go files,
	// added to the registry when it is built; afterBuild are the init
	// functions that need the registry.
	pending    []chroma.Lexer
	afterBuild []func()
)

// globalRegistry is the registry of every lexer, built on first use.
func globalRegistry() *chroma.LexerRegistry {
	registryOnce.Do(func() {
		reg := chroma.NewLexerRegistry()
		paths, err := fs.Glob(embedded, "embedded/*.xml")
		if err != nil {
			panic(err)
		}
		for _, path := range paths {
			reg.Register(chroma.MustNewXMLLexer(embedded, path))
		}
		for _, l := range pending {
			reg.Register(l)
		}
		pending = nil
		registry = reg
		for _, f := range afterBuild {
			f()
		}
	})
	return registry
}

// whenBuilt runs f once the registry is built (an init function of the
// original package); f uses registry directly, as it runs while the
// registry is being built.
func whenBuilt(f func()) { afterBuild = append(afterBuild, f) }

// Names of all lexers, optionally including aliases.
func Names(withAliases bool) []string {
	return globalRegistry().Names(withAliases)
}

// Aliases of all the lexers, and skip those lexers who do not have any aliases,
// or show their name instead
func Aliases(skipWithoutAliases bool) []string {
	return globalRegistry().Aliases(skipWithoutAliases)
}

// Get a Lexer by name, alias or file extension.
//
// Note that this if there isn't an exact match on name or alias, this will
// call Match(), so it is not efficient.
func Get(name string) chroma.Lexer {
	return globalRegistry().Get(name)
}

// MatchMimeType attempts to find a lexer for the given MIME type.
func MatchMimeType(mimeType string) chroma.Lexer {
	return globalRegistry().MatchMimeType(mimeType)
}

// Match returns the first lexer matching filename.
//
// Note that this iterates over all file patterns in all lexers, so it's not
// particularly efficient.
func Match(filename string) chroma.Lexer {
	return globalRegistry().Match(filename)
}

// Register a Lexer with the global registry (when it is built, or now
// when it already is).
func Register(lexer chroma.Lexer) chroma.Lexer {
	if registry != nil {
		return registry.Register(lexer)
	}
	pending = append(pending, lexer)
	return lexer
}

// Analyse text content and return the "best" lexer..
func Analyse(text string) chroma.Lexer {
	return globalRegistry().Analyse(text)
}

// PlaintextRules is used for the fallback lexer as well as the explicit
// plaintext lexer.
func PlaintextRules() chroma.Rules {
	return chroma.Rules{
		"root": []chroma.Rule{
			{Pattern: `.+`, Type: chroma.Text, Mutator: nil},
			{Pattern: `\n`, Type: chroma.Text, Mutator: nil},
		},
	}
}

// Fallback lexer if no other is found.
var Fallback chroma.Lexer = chroma.MustNewLexer(&chroma.Config{
	Name:      "fallback",
	Filenames: []string{"*"},
	Priority:  -1,
}, PlaintextRules)
