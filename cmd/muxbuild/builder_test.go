package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxxerr/internal/config"
)

// The registry and the config enum are two lists of the same thing in two
// packages — config cannot import this one, so nothing but a test can hold them
// together. A framework a config accepts but no builder implements is a build
// that fails after npm ci rather than at load.
func TestRegistryCoversEveryFramework(t *testing.T) {
	for _, f := range config.Frameworks {
		if _, ok := builders[f]; !ok {
			t.Errorf("config accepts framework %q but no builder is registered for it", f)
		}
	}
	for f := range builders {
		if !config.ValidFramework(f) {
			t.Errorf("builder registered for %q, which config would reject", f)
		}
	}
	// Detection must only ever name a framework that exists.
	for _, f := range []config.Framework{detectFramework(t.TempDir()), config.FrameworkAstro} {
		if _, ok := builders[f]; !ok {
			t.Errorf("detectFramework produced %q, which has no builder", f)
		}
	}
}

func TestDetectAndResolveFramework(t *testing.T) {
	empty := t.TempDir()
	node := t.TempDir()
	if err := os.WriteFile(filepath.Join(node, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The compatibility rule, unchanged from the inline probe it replaced.
	if got := detectFramework(node); got != config.FrameworkAstro {
		t.Errorf("a package.json should detect as astro, got %q", got)
	}
	if got := detectFramework(empty); got != config.FrameworkNone {
		t.Errorf("no package.json should detect as none, got %q", got)
	}

	// A declared framework always wins, including one that contradicts what
	// detection would have said — which is the entire point of the key.
	declared := &config.App{Framework: config.FrameworkSvelteKit}
	if got := resolveFramework(declared, node); got != config.FrameworkSvelteKit {
		t.Errorf("declared framework was overridden by detection: %q", got)
	}
	if got := resolveFramework(declared, empty); got != config.FrameworkSvelteKit {
		t.Errorf("declared framework lost against an empty source: %q", got)
	}
	if got := resolveFramework(&config.App{}, node); got != config.FrameworkAstro {
		t.Errorf("an omitted framework should detect, got %q", got)
	}
}

// distAt writes a fake build output and returns the env + stats a check sees.
func distAt(t *testing.T, placeholder string, files map[string]string) (*BuildEnv, distStats) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := inspectDist(dir, placeholder)
	if err != nil {
		t.Fatalf("inspectDist: %v", err)
	}
	return &BuildEnv{Dist: dir, Placeholder: placeholder, Out: io_Discard{}}, stats
}

type io_Discard struct{}

func (io_Discard) Write(p []byte) (int, error) { return len(p), nil }

// The check that would have caught a build emitting only blog/index.html, which
// inspectDist's any-depth hasIndex accepts and the gateway cannot serve.
func TestCheckRootIndex(t *testing.T) {
	env, stats := distAt(t, "", map[string]string{"index.html": "<html>"})
	if err := checkRootIndex(env, stats); err != nil {
		t.Errorf("a root index.html was rejected: %v", err)
	}

	env, stats = distAt(t, "", map[string]string{"blog/index.html": "<html>"})
	err := checkRootIndex(env, stats)
	if err == nil {
		t.Fatal("an index.html at depth was accepted as the app shell")
	}
	if !strings.Contains(err.Error(), "not at the root") {
		t.Errorf("error should say where the index.html actually was: %v", err)
	}

	env, stats = distAt(t, "", map[string]string{"app.js": "x"})
	if err := checkRootIndex(env, stats); err == nil {
		t.Error("a dist with no index.html at all was accepted")
	}
}

// http.FileServer does not try a .html extension, so a route emitted as a file
// serves / correctly and 404s everything below it — the single biggest
// portability trap when adding a second framework.
func TestCheckServableRoutes(t *testing.T) {
	ok := map[string]string{
		"index.html":       "<html>",
		"about/index.html": "<html>",
		"404.html":         "<html>", // conventional, and never routed to
		"_app/chunk.js":    "x",
	}
	env, stats := distAt(t, "", ok)
	if err := checkServableRoutes(env, stats); err != nil {
		t.Errorf("a directory-shaped dist was rejected: %v", err)
	}

	// Nested, which a root-only check would miss: Astro's build.format:'file'
	// emits blog/post.html rather than a root-level file.
	env, stats = distAt(t, "", map[string]string{"index.html": "<html>", "blog/post.html": "<html>"})
	err := checkServableRoutes(env, stats)
	if err == nil {
		t.Fatal("blog/post.html was accepted; every inner route would 404")
	}
	for _, want := range []string{"blog/post.html", "trailingSlash"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error is missing %q: %v", want, err)
		}
	}
}

func TestCheckNoPrecompressed(t *testing.T) {
	env, stats := distAt(t, "", map[string]string{"index.html": "<html>", "_app/x.js": "y"})
	if err := checkNoPrecompressed(env, stats); err != nil {
		t.Errorf("a plain dist was rejected: %v", err)
	}
	env, stats = distAt(t, "", map[string]string{"index.html": "<html>", "index.html.gz": "\x1f\x8b"})
	if err := checkNoPrecompressed(env, stats); err == nil {
		t.Error("a .gz sibling was accepted")
	}
}

// The sentinel checks: one file is enough universally, but SvelteKit needs it in
// every page, because with paths.relative left true a couple of files carry it
// incidentally while the mechanism the gateway relies on is not in use.
func TestSentinelChecks(t *testing.T) {
	const ph = "/__MUX__"

	env, stats := distAt(t, ph, map[string]string{"index.html": `<a href="/__MUX__/x">`})
	if err := checkSentinelPresent(env, stats); err != nil {
		t.Errorf("a dist carrying the sentinel was rejected: %v", err)
	}
	if err := checkSentinelInEveryPage(env, stats); err != nil {
		t.Errorf("every page carried the sentinel and it still failed: %v", err)
	}

	env, stats = distAt(t, ph, map[string]string{"index.html": "<html>", "app.js": "x"})
	if err := checkSentinelPresent(env, stats); err == nil {
		t.Error("a dist with no sentinel anywhere was accepted")
	}

	// The SvelteKit-specific failure, in the exact shape a real relative:true
	// build produces: the page DOES mention the sentinel, once, in an assets
	// property that no URL is resolved against, while every asset href is
	// relative. A check for "does this page contain the sentinel" passes it.
	env, stats = distAt(t, ph, map[string]string{
		"index.html":       `<script>__sveltekit = { base: new URL(".", location).pathname, assets: "/__MUX__" }</script><link href="./_app/start.js">`,
		"about/index.html": `<a href="/__MUX__/x">`,
		"_app/env.js":      `base ?? "/__MUX__"`,
	})
	if err := checkSentinelPresent(env, stats); err != nil {
		t.Errorf("universal check should pass — one file has it: %v", err)
	}
	err := checkSentinelInEveryPage(env, stats)
	if err == nil {
		t.Fatal("a page without the sentinel was accepted")
	}
	for _, want := range []string{"index.html", "relative"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error is missing %q: %v", want, err)
		}
	}

	// An app that opted out of rewriting is not held to either.
	env, stats = distAt(t, "", map[string]string{"index.html": "<html>"})
	if err := checkSentinelPresent(env, stats); err != nil {
		t.Errorf("placeholder-less app failed the sentinel check: %v", err)
	}
	if err := checkSentinelInEveryPage(env, stats); err != nil {
		t.Errorf("placeholder-less app failed the per-page check: %v", err)
	}
}

// Every builder must declare the tools it execs, or the up-front toolchain
// resolution silently stops covering it and the failure moves to mid-build.
func TestBuildersDeclareTheirTools(t *testing.T) {
	want := map[config.Framework][]string{
		config.FrameworkAstro:     {"npm", "npx"},
		config.FrameworkSvelteKit: {"npm", "npx"},
		config.FrameworkNone:      nil, // copies files; needs nothing
	}
	for f, tools := range want {
		got := builders[f].Tools()
		if strings.Join(got, ",") != strings.Join(tools, ",") {
			t.Errorf("%s.Tools() = %v, want %v", f, got, tools)
		}
	}
}

// The none builder is the one path with no external process, so it can be run
// for real in a test.
func TestNoneBuilderCopiesAndClears(t *testing.T) {
	src := t.TempDir()
	dist := t.TempDir()
	write := func(dir, name, body string) {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(src, "index.html", `<link href="/__MUX__/style.css">`)
	write(src, "about/index.html", "<html>")
	// A file that used to be built and no longer exists in the source.
	write(dist, "stale.js", "old")

	env := &BuildEnv{Src: src, Dist: dist, Placeholder: "/__MUX__", Out: io_Discard{}}
	if err := (noneBuilder{}).Build(t.Context(), env); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dist, "stale.js")); err == nil {
		t.Error("a file deleted from the source survived into the dist")
	}
	if _, err := os.Stat(filepath.Join(dist, "about", "index.html")); err != nil {
		t.Errorf("nested file was not copied: %v", err)
	}
	stats, err := inspectDist(dist, env.Placeholder)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range append(universalChecks(), builders[config.FrameworkNone].Checks()...) {
		if err := check(env, stats); err != nil {
			t.Errorf("a hand-written site failed a check: %v", err)
		}
	}
}

// The reason Tools() is on the interface: findToolchain used to demand npm and
// npx from "this app has a frontend directory", so a folder of hand-written
// HTML that execs nothing refused to build on a machine without Node.
func TestToolchainAsksTheBuilders(t *testing.T) {
	cfg := &config.Config{}
	plain := &task{cfg: cfg, app: &config.App{Name: "notes"}, wantFrontend: true, framework: config.FrameworkNone}
	tc, err := findToolchain([]*task{plain})
	if err != nil {
		t.Fatalf("a none-framework plan should need no tools: %v", err)
	}
	if len(tc.tools) != 0 {
		t.Errorf("resolved %v for a builder that declared none", tc.tools)
	}
	if tc.goBin != "" {
		t.Errorf("resolved a Go toolchain for a plan with no backend: %q", tc.goBin)
	}

	// And it still resolves what a node builder does declare.
	node := &task{cfg: cfg, app: &config.App{Name: "readerr"}, wantFrontend: true, framework: config.FrameworkAstro}
	tc, err = findToolchain([]*task{node})
	if err != nil {
		t.Skipf("npm/npx not on PATH in this environment: %v", err)
	}
	for _, want := range []string{"npm", "npx"} {
		if tc.tools[want] == "" {
			t.Errorf("astro builder did not get %q resolved", want)
		}
	}
}
