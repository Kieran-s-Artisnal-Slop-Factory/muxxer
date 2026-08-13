// The frontend builders, and the checks every one of them is held to.
//
// Before this existed, buildFrontend asked one question — "is there a
// package.json?" — and answered it with either `npx astro build` or a verbatim
// copy. That made Astro the only supported build system by accident rather than
// by decision: point `source` at a SvelteKit app and muxbuild ran `npx astro
// build` in it, and npx then tried to *install* a package called astro.
//
// A builder is now selected by the app's `framework` key, and the registry below
// is the whole list of what that key may say. Everything else about the build —
// the plan, the toolchain resolution, the output directory, and above all the
// verification — is unchanged and stays out here, which is the point. See
// docs/improvements/static-kind-expansion.md for the design and its rejected
// alternatives.
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"muxxerr/internal/config"
)

// Builder turns one app's frontend source directory into its dist directory.
//
// Narrow on purpose. What varies between build systems is the argv, the
// environment and the install step — not the contract, which is "when Build
// returns nil, dist holds a servable site whose absolute URLs carry the
// sentinel".
type Builder interface {
	// Tools names the external programs Build will exec, in the form lookTool
	// resolves them ("npm", "npx"). They are collected across every planned task
	// before anything runs, so a missing tool is one sentence up front rather
	// than an exec failure halfway through a parallel build.
	Tools() []string

	// Build runs the install step and the build step. It may assume env.Src
	// exists and that every tool it named resolved.
	Build(ctx context.Context, env *BuildEnv) error

	// Checks are this framework's post-conditions, run against the finished
	// dist after the universal ones. Data, not behaviour: a builder declares
	// what must be true of its output, it does not get to decide whether
	// anybody looks. A Verify() method it could implement as `return nil` would
	// be a shell script wearing an interface, and this program exists because a
	// shell script hands you a broken dist with exit code 0.
	Checks() []Check
}

// BuildEnv is everything a builder is given. It carries argv-shaped data
// because the argument-handling rule at the top of main.go — `--base=/__MUX__`
// arriving byte for byte, through no shell — has to survive being refactored
// behind an interface. A builder that took a command *string* would have thrown
// that away.
type BuildEnv struct {
	// Src is the frontend source directory, Dist is where output must end up.
	// Both are absolute.
	Src, Dist string
	// Placeholder is the sentinel base path, or "" for an app that has opted
	// out of rewriting.
	Placeholder string
	// Tools maps a name from Builder.Tools to its resolved absolute path.
	Tools map[string]string
	// Out is the task's captured output, so a builder's echoed command lines
	// land in the same per-app block as everything else.
	Out io.Writer
}

// tool returns the resolved path for a name the builder declared. A miss is a
// programming error — the name was not in Tools() — and says so rather than
// exec'ing something that does not exist.
func (e *BuildEnv) tool(name string) (string, error) {
	if p, ok := e.Tools[name]; ok && p != "" {
		return p, nil
	}
	return "", fmt.Errorf("internal: builder asked for tool %q without declaring it in Tools()", name)
}

// Check is a post-condition on a finished dist. It gets the environment it was
// built in and the stats already gathered by inspectDist, so the common case
// costs no extra filesystem walk.
type Check func(env *BuildEnv, stats distStats) error

// builders is keyed by the `framework` value in apps.json. A map literal rather
// than init()-time registration, so the entire set is readable in one place and
// a builder nothing can reach shows up as an unused symbol instead of a live
// entry nobody remembers adding.
var builders = map[config.Framework]Builder{
	config.FrameworkAstro:     astroBuilder{},
	config.FrameworkSvelteKit: svelteKitBuilder{},
	config.FrameworkNone:      noneBuilder{},
}

// detectFramework is the compatibility path for an app with no framework key:
// the same probe buildFrontend used to make inline, answering the only question
// it could ever answer — node project, or not.
//
// It deliberately does not get cleverer. Reading `dependencies` for
// `@sveltejs/kit` would make the build depend on a transitive dependency graph,
// and a monorepo whose dependency lives in a root package.json would detect
// wrong — silently, which is the one outcome worth engineering against.
func detectFramework(src string) config.Framework {
	if fileExists(filepath.Join(src, "package.json")) {
		return config.FrameworkAstro
	}
	return config.FrameworkNone
}

// resolveFramework picks the builder for an app, and is called during planning
// rather than at config load: a git+ source has not been fetched when the config
// is parsed, so detection there would see an empty directory and copy the app
// verbatim instead of building it.
func resolveFramework(a *config.App, src string) config.Framework {
	if a.Framework != config.FrameworkDetect {
		return a.Framework
	}
	return detectFramework(src)
}

// ---------------------------------------------------------------- the checks

// universalChecks hold for every framework, and run before any of the
// per-framework ones so that "there is no index.html" is never reported as a
// SvelteKit trailing-slash problem.
func universalChecks() []Check {
	return []Check{checkRootIndex, checkSentinelPresent}
}

// checkRootIndex insists on an index.html at the TOP of the dist.
//
// inspectDist's hasIndex is set by a walk, so a build that emitted only
// blog/index.html satisfies it — while the gateway serves GET / from
// dist/index.html and nowhere else, and http.FileServer answers a missing one
// with a directory listing that the rewriter then happily returns as a 200.
func checkRootIndex(env *BuildEnv, stats distStats) error {
	if fileExists(filepath.Join(env.Dist, "index.html")) {
		return nil
	}
	if stats.hasIndex {
		return fmt.Errorf(
			"the build produced an index.html, but not at the root of %s.\n"+
				"The gateway serves the app shell from <dist>/index.html and nowhere else; "+
				"without it the landing page is a directory listing", env.Dist)
	}
	return fmt.Errorf(
		"frontend build produced no index.html in %s (%d files); "+
			"the gateway serves index.html as the app shell and cannot mount this app",
		env.Dist, stats.files)
}

// checkSentinelPresent is the assertion this whole program exists for: a build
// that quietly ignored the base path produces a dist that looks fine and 404s
// in the browser.
func checkSentinelPresent(env *BuildEnv, stats distStats) error {
	if env.Placeholder == "" || stats.withPlaceholder > 0 {
		return nil
	}
	return fmt.Errorf(
		"frontend built WITHOUT the base placeholder: not one of the %d files in %s contains %q.\n"+
			"That means the base path did not reach the build tool (a shell mangled the argument, the "+
			"app's own config overrides it, or the build was cached from an earlier run).\n"+
			"The gateway rewrites %s to /<user>/<app>/ at serve time; with the sentinel absent it has "+
			"nothing to rewrite and would silently serve URLs that 404 in the browser. "+
			"Refusing to publish this dist — rebuild with -clean once the base is honoured",
		stats.files, env.Dist, env.Placeholder, env.Placeholder)
}

// checkServableRoutes rejects a dist whose inner routes are files rather than
// directories.
//
// Go's http.FileServer does not try a `.html` extension, so a build that emits
// `about.html` serves `/` correctly and 404s every route below it. Three build
// systems produce that shape by default or on request — Astro with
// `build.format: 'file'`, SvelteKit with the default `trailingSlash: 'never'`,
// and a Next static export — and none of them is wrong to; they simply assume a
// host that resolves extensions.
//
// The rule is stated exactly, because a root-only version would miss the thing
// it is for: Astro's file format nests (`blog/post.html`), so every level is
// checked, and only `index.html` and `404.html` are spared.
func checkServableRoutes(env *BuildEnv, stats distStats) error {
	var offenders []string
	err := walkFiles(env.Dist, func(rel string) {
		name := filepath.Base(rel)
		if !strings.EqualFold(filepath.Ext(name), ".html") {
			return
		}
		if strings.EqualFold(name, "index.html") || strings.EqualFold(name, "404.html") {
			return
		}
		if len(offenders) < 5 {
			offenders = append(offenders, filepath.ToSlash(rel))
		}
	})
	if err != nil {
		return err
	}
	if len(offenders) == 0 {
		return nil
	}
	return fmt.Errorf(
		"the build emitted routes as files rather than directories: %s.\n"+
			"The gateway serves a static app with http.FileServer, which does not try a .html "+
			"extension, so /about would 404 while / worked. Emit <route>/index.html instead — "+
			"for SvelteKit that is `export const trailingSlash = 'always'` in the root +layout, "+
			"for Astro it is the default `build.format: 'directory'`",
		strings.Join(offenders, ", "))
}

// checkNoPrecompressed rejects `.gz`/`.br` siblings.
//
// Not because they break rewriting — http.FileServer has no sibling lookup, so
// nothing ever serves them — but because that is exactly the problem: an
// operator who turned precompression on gets bytes on disk that are never used,
// while the plain file beside them is still gzipped per request by the gateway.
// Saying so beats shipping a dist with a silently dead half.
func checkNoPrecompressed(env *BuildEnv, stats distStats) error {
	var found []string
	err := walkFiles(env.Dist, func(rel string) {
		switch strings.ToLower(filepath.Ext(rel)) {
		case ".gz", ".br":
			if len(found) < 5 {
				found = append(found, filepath.ToSlash(rel))
			}
		}
	})
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return nil
	}
	return fmt.Errorf(
		"the build emitted precompressed files (%s). The gateway serves static apps with "+
			"http.FileServer, which never looks for a .gz or .br sibling, so these are dead weight "+
			"the sentinel scan cannot read either. Set precompress: false",
		strings.Join(found, ", "))
}

// ------------------------------------------------------------------ helpers

// walkFiles calls fn with the dist-relative path of every regular file. It is
// separate from inspectDist because the checks that need it care about names
// and shapes rather than bytes, and paying for a second walk of a few hundred
// small files is cheaper than threading a file list through distStats.
func walkFiles(dir string, fn func(rel string)) error {
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		fn(rel)
		return nil
	})
	if err != nil {
		return fmt.Errorf("inspect %s: %w", dir, err)
	}
	return nil
}

// htmlPagesWithoutAbsoluteSentinel returns the dist-relative paths of HTML
// files that contain no URL *beginning* with the placeholder, and how many HTML
// files there were.
//
// The needle is `"<placeholder>/` — a quote, the sentinel, a slash — because
// that is what an absolute asset URL looks like and a bare mention of the
// sentinel is not. See checkSentinelInEveryPage for the build this distinction
// was measured against.
func htmlPagesWithoutAbsoluteSentinel(dir, placeholder string) (missing []string, total int, err error) {
	needle := []byte(`"` + placeholder + `/`)
	err = walkFiles(dir, func(rel string) {
		if !strings.EqualFold(filepath.Ext(rel), ".html") {
			return
		}
		total++
		body, readErr := os.ReadFile(filepath.Join(dir, rel))
		if readErr != nil || !bytes.Contains(body, needle) {
			missing = append(missing, filepath.ToSlash(rel))
		}
	})
	return missing, total, err
}

// joinUpTo renders at most n of the paths, with a count for the rest — a build
// that got this wrong usually got it wrong everywhere, and a hundred filenames
// in an error message hides the sentence that explains them.
func joinUpTo(paths []string, n int) string {
	if len(paths) <= n {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:n], ", "), len(paths)-n)
}
