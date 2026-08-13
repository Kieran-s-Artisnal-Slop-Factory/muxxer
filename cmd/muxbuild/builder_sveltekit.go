package main

import (
	"context"
	"fmt"
)

// BasePathEnv and OutDirEnv are the contract between muxbuild and a SvelteKit
// app's own svelte.config.js.
//
// SvelteKit has no CLI flag for the base path — kit.paths.base is settable only
// through config — so unlike Astro this cannot be imposed from the outside. The
// app has to opt in by reading these, which means the names are part of the
// documented interface rather than an implementation detail. BASE_PATH is the
// name SvelteKit's own GitHub Pages recipe uses; Kit itself never reads it.
const (
	BasePathEnv = "BASE_PATH"
	OutDirEnv   = "OUT_DIR"
)

// svelteKitBuilder builds an app with @sveltejs/adapter-static.
//
// The app must provide, in svelte.config.js:
//
//	adapter: adapter({
//	    pages:  process.env.OUT_DIR || 'build',
//	    assets: process.env.OUT_DIR || 'build',
//	    precompress: false,
//	}),
//	paths: { base: process.env.BASE_PATH || '', relative: false },
//
// and, in the root +layout.js:
//
//	export const prerender = true;
//	export const trailingSlash = 'always';
//
// Each line earns its place. `relative: false` is the one that is easy to miss:
// with Kit's default of true, asset URLs come out relative and the base is
// computed from location at runtime — the build works, but the sentinel appears
// in only a couple of files by accident, so muxbuild's placeholder check passes
// while guarding nothing. `trailingSlash: 'always'` is what makes inner routes
// directories rather than about.html files. Both are asserted after the build
// rather than assumed, because an app that quietly drops one still produces a
// dist that looks fine.
type svelteKitBuilder struct{}

func (svelteKitBuilder) Tools() []string { return []string{"npm", "npx"} }

func (svelteKitBuilder) Build(ctx context.Context, env *BuildEnv) error {
	if err := npmInstall(ctx, env); err != nil {
		return err
	}
	npx, err := env.tool("npx")
	if err != nil {
		return err
	}
	// `vite build` is the command — there is no svelte-kit build in Kit 2.
	//
	// The base path travels as an environment variable rather than an argument,
	// which is the one place this differs from Astro and the one place a shell
	// could still bite: a leading-slash value like /__MUX__ is mangled by MSYS
	// path conversion if a human reproduces this in Git Bash. exec.Command sets
	// the child's environment directly and never goes through a shell, so this
	// path is immune — the hazard belongs in the docs, not here.
	extra := []string{
		BasePathEnv + "=" + env.Placeholder,
		OutDirEnv + "=" + env.Dist,
	}
	if err := execIn(ctx, env, npx, []string{"vite", "build"}, extra); err != nil {
		return fmt.Errorf("vite build (sveltekit): %w", err)
	}
	return nil
}

func (svelteKitBuilder) Checks() []Check {
	return []Check{
		checkServableRoutes,
		checkNoPrecompressed,
		checkSentinelInEveryPage,
	}
}

// checkSentinelInEveryPage is the SvelteKit-specific half of the placeholder
// assertion, and the reason the universal "at least one file contains it" check
// is not enough here.
//
// It looks for the sentinel at the start of a quoted URL — `"/__MUX__/` — not
// merely somewhere in the file, and that distinction is the whole check.
// Measured against a real build of both configurations:
//
//	relative: false   href="/__MUX__/_app/immutable/entry/start.js"   (many per page)
//	relative: true    href="../_app/immutable/entry/start.js"
//	                  assets: "/__MUX__"                              (exactly one)
//
// So a `relative: true` build DOES contain the sentinel on every page — once,
// in an `assets` property that no asset URL is built from. A check for "does
// this page mention the sentinel" passes it, which is how a build whose real
// mechanism is runtime-relative URLs would have been signed off as if the
// gateway's rewrite were doing the work.
//
// The service worker is deliberately not covered: Kit hardcodes its base to
// location.pathname regardless of configuration, so a worker never contains the
// sentinel and demanding one would fail a correct build.
func checkSentinelInEveryPage(env *BuildEnv, stats distStats) error {
	if env.Placeholder == "" {
		return nil
	}
	missing, total, err := htmlPagesWithoutAbsoluteSentinel(env.Dist, env.Placeholder)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf(
		"%d of %d HTML pages contain no URL beginning %q (%s).\n"+
			"For SvelteKit that means kit.paths.relative is still true, so asset URLs are relative "+
			"and the base is computed from location at runtime. Such a build does work — but by a "+
			"mechanism the gateway knows nothing about, with the sentinel appearing only in an "+
			"`assets` property nothing resolves against, so muxbuild's rewrite check would be "+
			"guarding an accident. Set paths: { relative: false }",
		len(missing), total, env.Placeholder+"/", joinUpTo(missing, 5))
}
