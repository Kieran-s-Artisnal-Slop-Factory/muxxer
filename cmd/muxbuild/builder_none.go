package main

import (
	"context"
	"fmt"
	"os"
)

// noneBuilder is a directory of files with no build step: hand-written HTML, a
// site built elsewhere and committed, a set of docs. It copies, and that is all.
//
// The base path is the interesting question for an app nothing builds, and this
// repository already answers it: examples/static-notes writes the sentinel by
// hand (`href="/__MUX__/style.css"`) and sets base_placeholder explicitly. That
// keeps the safety net — muxbuild can still assert the sentinel is there — and
// it is the only shape that makes a history.pushState router viable, because
// the app can read its true mount prefix from a value the gateway rewrote.
//
// The alternative, relative URLs everywhere with rewriting turned off, is not
// currently expressible: applyDefaults replaces an empty base_placeholder with
// the default, so "" cannot survive from the config file. That is a known gap
// (see docs/improvements/static-kind-expansion.md); until it is closed, the
// sentinel is not merely the recommendation, it is the only option.
type noneBuilder struct{}

// No npm, no npx, nothing. This is the reason Tools() exists on the interface:
// before it, findToolchain demanded Node whenever an app had a frontend
// directory, so a folder of hand-written HTML refused to build on a machine
// without npm — with a message about building frontends.
func (noneBuilder) Tools() []string { return nil }

func (noneBuilder) Build(ctx context.Context, env *BuildEnv) error {
	fmt.Fprintf(env.Out, "# copying %s verbatim; there is nothing to build\n", env.Src)
	// Clear first. A copy that only ever adds would leave behind a file deleted
	// from the source and keep serving it for as long as the dist lives.
	if err := os.RemoveAll(env.Dist); err != nil {
		return fmt.Errorf("clear %s: %w", env.Dist, err)
	}
	return copyTree(env.Src, env.Dist)
}

// The route-shape check applies here too — a hand-written site with about.html
// and no about/index.html 404s under http.FileServer exactly as a mis-built
// SvelteKit app does.
//
// The sentinel is NOT asserted, and that is a deliberate hole rather than an
// oversight: with base_placeholder unable to be empty, making it fatal would
// reject every relative-URL site, which is a legitimate shape this cannot
// currently distinguish from a mistake. inspectDist still counts and reports.
func (noneBuilder) Checks() []Check { return []Check{checkServableRoutes} }
