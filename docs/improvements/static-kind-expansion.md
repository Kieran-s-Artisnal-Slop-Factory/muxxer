# Expanding the static kind: a `framework` key

**Status: implemented.** All five stages below have shipped. What follows is kept
as the reasoning — the two axes, the per-framework contracts, the rejected
alternatives — because that is the part a reader needs and the part a diff does
not carry. Where the implementation departed from the plan, or found the plan
wrong, it says so inline under **As built**.

**As built, in one paragraph.** `framework` is a key on the app
([config.go](../../internal/config/config.go), `Framework`), validated at load
against `astro`, `sveltekit` and `none`, and resolved during muxbuild's planning
loop so a `git+` source is detected after it is fetched rather than before.
Builders live in `cmd/muxbuild` (`builder.go` plus one file each) behind a
three-method interface, `findToolchain` asks them what to resolve rather than
assuming Node, and the checks run universal-first. The four shipped apps declare
`"framework": "astro"` and rebuild byte-identically. Verified against a real
SvelteKit project rather than only unit tests: both failure modes below —
`trailingSlash` and `paths.relative` — were reproduced and each is now caught.

**Two things the plan got wrong, found by building it:**

- **The per-page sentinel check as specified does not work.** "The sentinel
  appears in every HTML file" passes a `relative: true` build, because such a
  build emits `assets: "/__MUX__"` into every page — once, in a property no URL
  resolves against, while every asset href is `../_app/…`. The check now looks
  for a quoted URL *beginning* with the sentinel (`"/__MUX__/`), which is the
  thing that is actually absent. This is the check the plan called the
  highest-value addition, and the naive form of it would have signed off exactly
  the build it exists to reject.
- **`.gz`/`.br` are not a rewriting hazard**, as the plan's own correction
  already noted — `http.FileServer` never serves a sibling. The check ships
  anyway, for the honest reason: precompressed output here is bytes nobody will
  ever read, and an operator who turned it on deserves to be told.

**Still outstanding:** `base_placeholder: ""` remains inexpressible
(`applyDefaults` replaces it), so `framework: "none"` cannot yet mean "relative
URLs, no rewriting" — the sentinel is not merely the recommendation for
hand-written sites, it is the only option. Nothing in Vite, Eleventy or Next has
been implemented; the section on them is analysis, not a promise.

The `static` kind serves a prebuilt frontend from disk with the base path
rewritten per tenant ([the-kinds-system.md](../dev/the-kinds-system.md)). It is
advertised as "a built site, an offline-only generated app, a set of docs"
([adding-an-app.md](../dev/adding-an-app.md)) and it is nothing of the sort: in
practice it builds **Astro, or nothing at all**, and which of the two you get is
decided by a file-existence check.

This is the plan to replace that check with a declared `framework`, keep Astro
working exactly as it does, support genuinely frameworkless sites properly, and
add SvelteKit.

## The problem, precisely

`buildFrontend` ([cmd/muxbuild/main.go:319-379](../../cmd/muxbuild/main.go)) has
two branches and picks between them by asking one question:

```go
if !fileExists(filepath.Join(src, "package.json")) {
    return t.copyFrontend(src, dist)          // main.go:323-325
}
...
args := []string{
    "astro", "build",                          // main.go:346-350
    "--base=" + t.app.BasePlaceholder,
    "--outDir", dist,
}
```

So:

- **A `package.json` means Astro.** Not "a Node project" — Astro, by name, with
  Astro's flags. Point `source` at a SvelteKit or Vite app and muxbuild runs
  `npx astro build` in it. `npx` then tries to *install* a package called
  `astro` (stdin is nil, so it fails fast rather than hanging —
  [main.go:391-394](../../cmd/muxbuild/main.go)), and the error names npx, not
  the actual problem.
- **No `package.json` means copy the directory verbatim**, and the placeholder
  assertion is deliberately downgraded to advisory there
  ([main.go:645-653](../../cmd/muxbuild/main.go)).

There is no way to say "this is a SvelteKit app", and no way to say "this is a
hand-written site that deliberately has a `package.json` for its test runner".

### What this is not

It is **not** a new kind. *How a frontend is built* and *whether the app has a
backend* are independent questions, and merging them gives you
`astro-static`, `sveltekit-static`, `plain-static` and still no way to express
"SvelteKit frontend, Go sync backend". `framework` therefore belongs on the app
alongside `frontend_dir`, and applies to **both** kinds —
`buildFrontend` is shared code that a sync app reaches too
([main.go:267-271](../../cmd/muxbuild/main.go)). Any implementation that
switches on `kind` to decide the builder is wrong before it starts.

## The two axes

The framing that matters, because the obvious design only covers the first:

**Axis 1 — how the base path gets into the build.** Astro and Vite take a
command-line flag. SvelteKit and Next have no flag at all and must be told
through their own config file, which means an environment variable the app
agrees to read. A frameworkless site has no mechanism whatsoever.

**Axis 2 — whether the built output is actually servable here, and whether the
sentinel is really doing the work.** Four things vary, and Astro happens to get
all four right by default, which is why nobody has had to think about them:

| Property | Why it matters | Astro | SvelteKit (defaults) |
|---|---|---|---|
| Route shape | `http.FileServer` ([rewrite.go:276](../../internal/gateway/rewrite.go)) does **not** try `.html` extensions, so `/about` must be `about/index.html` | `build.format: 'directory'` by default → correct | emits `about.html` → **every inner route 404s** |
| Precompression | `bytes.ReplaceAll` ([rewrite.go:122](../../internal/gateway/rewrite.go)) cannot reach bytes inside a `.gz`/`.br` | not emitted | `precompress: false` by default → fine, but it is an option |
| Base in the output | the sentinel must be a literal, contiguous string | absolute URLs everywhere | `paths.relative: true` by default → URLs are relative and the base is computed from `location` at runtime |
| Verbatim directories | `public/` and `static/` are copied, never rewritten | true (readerr's `sw.js` self-locates deliberately) | true |

The third row is the subtle one. A default SvelteKit build **works anyway**,
because relative URLs are prefix-portable on their own — but muxbuild's
placeholder check passes for incidental reasons (three files carry the sentinel:
an `assets` property and a fallback constant), so the safety net reports success
while not actually guarding anything. Standardising on that mode would be
choosing a design whose correctness is an accident.

Everything in the table above was verified by building a probe SvelteKit project
(`@sveltejs/kit` 2.70.2, `adapter-static` 3.0.10, Vite 6.4.3) against each
setting, not read off documentation alone. The Astro column was checked against
the committed dists under `runtime/apps/`. **The probe is not committed**, so
those SvelteKit numbers are not reproducible from this repository — re-run them
before implementing, and pin the versions you re-run against.

## The design

### The config field

A second string enum beside `Kind`, in the same file and the same shape
([config.go:23-35](../../internal/config/config.go)):

```go
// Framework selects which builder muxbuild uses for an app's frontend. It is
// orthogonal to Kind: Kind decides whether there is a child process to
// supervise, Framework decides how dist/ gets made. A sync app and a static app
// can be built by the same builder, and both shipped static apps are.
//
// The empty value means "detect", not "invalid". Detection needs the source
// tree on disk, so it happens in muxbuild's planning loop, not here.
type Framework string

const (
	FrameworkDetect    Framework = ""
	FrameworkAstro     Framework = "astro"
	FrameworkNone      Framework = "none"
	FrameworkSvelteKit Framework = "sveltekit"
)
```

and one field on `App`, next to `FrontendDir`
([config.go:107](../../internal/config/config.go)), because that is the other
field only the builder reads:

```go
	// Framework selects the builder for FrontendDir. Empty means muxbuild
	// picks one by looking for a package.json, which is what it did before
	// this key existed.
	Framework Framework `json:"framework"`
```

In `apps.json`:

```jsonc
{
  "name": "notes",
  "kind": "static",          // unchanged: no child process, gateway serves dist/
  "source": "apps/notes",
  "frontend_dir": ".",

  // NEW. One of "astro", "sveltekit", "none". Omitted means "detect", which
  // resolves to "astro" when frontend_dir has a package.json and "none" when it
  // does not — exactly what muxbuild did before this key existed.
  "framework": "sveltekit",

  // Unchanged, and still the thing that has to survive the build. How it
  // reaches the build tool is the builder's business: an argv flag for astro,
  // an environment variable for sveltekit, nothing at all for "none".
  "base_placeholder": "/__MUX__"
}
```

**Backwards compatibility is not optional here.** `apps.json` is parsed with
`DisallowUnknownFields` ([config.go:211](../../internal/config/config.go)), so
adding a field to the struct is safe in the direction that matters (old configs
lack it) and hostile in the other (a config naming `framework` will not load on
an older binary — worth a line in the changelog). The four shipped apps have no
`framework` key and must keep building byte-identically, so:

The shape you reach for first is a default in `applyDefaults`, and it is worth
showing precisely because it does not survive contact with `git+` sources:

```go
// The obvious placement — and the wrong one. See below.
// applyDefaults, alongside the existing FrontendDir default (config.go:227-229)
if a.Framework == "" {
    a.Framework = detectFramework(c.FrontendSrc(a))   // "astro" or "none"
}
```

Detection reproduces today's rule exactly — `package.json` present → `astro`,
absent → `none` — and nothing else. It stays as a **fallback**, not a
removed feature, because the alternative is a flag day where every existing
`apps.json` in the wild breaks. It does **not** grow cleverer: sniffing
`dependencies` for `@sveltejs/kit` would make the build depend on a transitive
dependency graph, and a monorepo where the dependency lives in the root
`package.json` would silently detect wrong.

It does not survive because of an ordering problem. `applyDefaults` runs inside
`config.Load` ([config.go:220-223](../../internal/config/config.go)), which
muxbuild calls at [main.go:92](../../cmd/muxbuild/main.go) — thirteen lines
before `fetchRemoteSources` at [main.go:105](../../cmd/muxbuild/main.go). For a
`git+` source the frontend directory **does not exist yet** at defaulting time.
Today's probe does not have this problem because it sits inside `buildFrontend`
([main.go:323](../../cmd/muxbuild/main.go)), long after the fetch.

**So detection lands in muxbuild's planning loop
([main.go:113-132](../../cmd/muxbuild/main.go)), not in `applyDefaults`**, from
the first commit that introduces it — a config-load default would make every
remote-source app with no `framework` key detect as `none` and be silently
copied instead of built, which is exactly the class of failure muxbuild exists
to prevent. `applyDefaults` leaves the field alone; `Validate` only checks that
a non-empty value names a known framework.

### The builder abstraction

**Where it lives: `cmd/muxbuild`, `package main`** — one file for the interface
and registry, one per framework (`builder.go`, `builder_astro.go`,
`builder_static.go`, `builder_sveltekit.go`). Not a new `internal/build`.
`internal/config` is deliberately the only contract between the two commands
([architecture.md:287-290](../dev/architecture.md)), and nothing in
`internal/gateway` needs to learn what a framework is. A shared package with
exactly one importer is a directory, not an abstraction.

```go
// Builder turns one app's frontend source directory into its dist directory.
//
// Narrow on purpose. What varies between frameworks is the argv, the
// environment and the install step — not the contract, which is "when Build
// returns nil, dist holds a servable site whose absolute URLs carry the
// sentinel".
type Builder interface {
	// Tools names the external programs Build will exec, in the form lookTool
	// resolves them ("npm", "npx"). Collected across every planned task before
	// anything runs, so a missing tool is one sentence up front rather than an
	// exec failure halfway through a parallel build.
	Tools() []string

	// Build runs the install step and the build step. It may assume env.Src
	// exists and that every tool it named resolved.
	Build(ctx context.Context, env *BuildEnv) error

	// Checks are this framework's post-conditions, run against the finished
	// dist after the universal ones. Data, not behaviour: a builder declares
	// what must be true, it does not get to decide whether to look.
	Checks() []Check
}

type BuildEnv struct {
	Src, Dist, Placeholder string
	Tools                  map[string]string // resolved absolute paths
	Out                    io.Writer         // the task's captured output
}
```

Three things about this shape are deliberate:

- **Verification is not a method the builder implements.** `Checks()` returns
  post-conditions; muxbuild runs them, always, after its own. The distinction
  matters because the header comment of
  [cmd/muxbuild/main.go:5-14](../../cmd/muxbuild/main.go) says this program
  exists in Go rather than as a shell script *for verification* — "A shell
  script would happily hand you a broken dist with exit code 0". A builder that
  could implement `Verify()` as `return nil` would be a shell script wearing an
  interface.
- **`Tools` is separate from `Build`** so the up-front toolchain resolution keeps
  working, and so it can be *fixed*: `findToolchain`
  ([main.go:473-509](../../cmd/muxbuild/main.go)) currently demands npm and npx
  from `wantFrontend` alone, so a hand-written HTML app that shells out to
  nothing still refuses to build on a machine without Node. Keyed by tool name
  instead, a plan containing only `none` apps names no tools and resolves
  nothing. The Windows `.cmd` probing in `lookTool`
  ([main.go:528-544](../../cmd/muxbuild/main.go)) is untouched, and any new tool
  gets it for free.
- **No shell, ever.** `BuildEnv` carries argv-shaped data because the entire
  argument-handling rationale at the top of `main.go` — `--base=/__MUX__`
  arriving byte for byte, through no shell — has to survive this refactor. A
  builder that accepts a command *string* has thrown that away.

The registry is a map literal rather than `init()`-time registration, so the
whole set is readable in one place:

```go
var builders = map[config.Framework]Builder{
	config.FrameworkAstro:     astroBuilder{},
	config.FrameworkNone:      staticBuilder{},
	config.FrameworkSvelteKit: svelteKitBuilder{},
}

// detectFramework is the compatibility path for an app with no framework key:
// the same probe buildFrontend used to make inline, answering the only question
// it could ever answer — node project, or not.
func detectFramework(src string) config.Framework {
	if fileExists(filepath.Join(src, "package.json")) {
		return config.FrameworkAstro
	}
	return config.FrameworkNone
}
```

`Validate` cannot use that map — it lives in `internal/config` and Go cannot
import a `main` package. It checks against the `Framework` constants, which are
the only names it can see, in the style of the existing kind check
([config.go:273-274](../../internal/config/config.go)). That leaves two sources
of truth, so muxbuild owns the other half: a `TestRegistryCoversEveryFramework`
asserting every declared constant has a registry entry. Drift toward "constant
with no builder" is otherwise a nil map entry at build time.

`buildFrontend` ([main.go:319-379](../../cmd/muxbuild/main.go)) becomes a
dispatcher and keeps the verification it already has:

```go
func (t *task) buildFrontend(ctx context.Context, tc *toolchain) error {
	env := t.buildEnv(tc)
	b := builders[t.framework] // resolved during planning, never empty here
	if err := b.Build(ctx, env); err != nil {
		return err
	}
	stats, err := inspectDist(env.Dist, t.app.BasePlaceholder)
	if err != nil {
		return err
	}
	t.dist = stats
	// Universal checks first, so "there is no index.html" is never reported as
	// a SvelteKit trailing-slash problem.
	for _, check := range append(universalChecks(), b.Checks()...) {
		if err := check(env, stats); err != nil {
			return err
		}
	}
	return nil
}
```

The framework is resolved once, during planning
([main.go:113-132](../../cmd/muxbuild/main.go)), beside the existing
`wantBackend`/`wantFrontend` decisions and for the same stated reason: knowing
up front exactly which steps will run is what lets muxbuild say "npm is missing
and you need it for readerr's frontend" instead of dying halfway through
([main.go:109-112](../../cmd/muxbuild/main.go)).

## One section per framework

### `astro` — the status quo, unchanged

```
npx astro build --base=<placeholder> --outDir <dist>
```

Both flags override `astro.config.mjs`; the CLI reference says so explicitly for
each, which is why `learn-anywhere-builder` builds correctly even though its own
config sets `base` from `$BASE`. Default output is `./dist`, overridden here.

`Verify` for Astro is what muxbuild already asserts, plus one new check:

- `index.html` exists *somewhere* (already: [main.go:361](../../cmd/muxbuild/main.go), via the any-depth `hasIndex` at [main.go:436-438](../../cmd/muxbuild/main.go)) — tightened to the dist root by the universal check below.
- At least one file contains the sentinel (already: [main.go:367](../../cmd/muxbuild/main.go)).
- **New:** no `*.html` anywhere in the dist whose basename is not `index.html`,
  with `404.html` exempt. Stated exactly, because a root-only version would miss
  the thing it is for: `build.format: 'file'` emits nested routes as *nested*
  files (`blog/post.html`), and every one of them 404s under
  `http.FileServer`.

Two Astro hazards to document rather than check, because neither is decidable
from the output alone: `base` does not rewrite author-written links (a
hand-typed `<a href="/settings">` escapes the tenant prefix and still passes the
"at least one file" test), and `public/` is copied verbatim, which is why
readerr's service worker self-locates instead of relying on the rewrite.

### `none` — genuinely frameworkless

No build. `copyFrontend` ([main.go:654-671](../../cmd/muxbuild/main.go)) as it
stands, moved behind the interface: verbatim copy, symlinks skipped, no npm.

The real question is what the base path means for a site with no build step.
Three candidate answers, and **the repository has already answered it**:
`examples/static-notes` is a shipped, documented, frameworkless four-file app
that writes the sentinel by hand (`href="/__MUX__/style.css"`,
`href="/__MUX__/about/"`) and whose `apps.json` block in
[examples/README.md](../../examples/README.md) sets
`"base_placeholder": "/__MUX__"` explicitly. That is option 2, and it should stay
the recommendation.

1. **The author writes `/__MUX__` literally**, and sets `base_placeholder`
   accordingly — what `examples/static-notes` does. It *keeps the safety net*:
   `copyFrontend` should then enforce the placeholder rather than merely
   reporting it, which is a change to today's deliberately-advisory behaviour
   ([main.go:645-653](../../cmd/muxbuild/main.go)). It is also the only option
   that makes a `history.pushState` router viable, because the app can read its
   true mount prefix from a rewritten constant. The cost is that the source no
   longer opens as a plain file or under `python -m http.server`.
2. **Relative URLs, `base_placeholder: ""`.** `<img src="img/x.png">`,
   `fetch("api/thing")`. Two problems, one of them fatal today:

   - **It is not expressible.** `applyDefaults` rewrites an empty placeholder
     unconditionally ([config.go:244-246](../../internal/config/config.go)), and
     an omitted key and `""` both decode to the same Go zero value, so *every*
     app comes out with `/__MUX__` whatever the file says. Offering this option
     means first making "unset" distinguishable from "empty" — a `*string` in the
     decode struct, or moving the default behind the framework decision. Until
     then the `App.BasePlaceholder` comment's "Empty disables rewriting entirely"
     ([config.go:109-112](../../internal/config/config.go)) describes a state no
     config can reach.
   - **Document-relative URLs are portable across prefixes only at a fixed
     depth.** `examples/static-notes/about/index.html` is the counter-example in
     this very repository: `img/x.png` there resolves to
     `/<user>/notes/about/img/x.png`. Any site with inner routes has to write
     `../` by hand and keep it right. Only the CSS argument is genuinely
     depth-free — a relative `url()` resolves against the *stylesheet's* URL, so
     it survives any mount prefix untouched.
3. **Inject a `<base>` tag.** **Do not.** It moves HTML links and `fetch()` but
   leaves CSS `url()` resolving against the stylesheet — a split-brain failure
   that shows up only on backgrounds and fonts. It changes which script
   `register('sw.js')` fetches, and therefore the worker's default scope. It
   collides with the guard script the gateway already injects after `<head>`
   ([rewrite.go:207](../../internal/gateway/rewrite.go)). SvelteKit's own docs
   warn that a `<base>` element breaks relative asset resolution. It half-works,
   which is the worst property a mechanism can have.

Deep linking is the honest limitation for option 1 and 2 alike: `http.FileServer`
will not serve the shell for an unknown sub-path, so a pushState router needs
either hash routing or the gateway change described under open questions.

### `sveltekit`

```
vite build     env: BASE_PATH=<placeholder>  OUT_DIR=<dist>
```

`vite build` is the command (there is no `svelte-kit build` in Kit 2). There is
**no CLI flag for the base path** — `kit.paths.base` is settable only through
config — so the contract is an environment variable the app's `svelte.config.js`
agrees to read. `BASE_PATH` is the name SvelteKit's own GitHub Pages recipe uses
(`base: process.argv.includes('dev') ? '' : process.env.BASE_PATH`), but Kit
itself never reads it — the app's config does. So muxxerr is defining a
contract, not adopting one, and it belongs in the documentation as a requirement
rather than as folklore.

The app must provide:

```js
// svelte.config.js
import adapter from '@sveltejs/adapter-static';
const base = process.env.BASE_PATH || '';
export default {
  kit: {
    adapter: adapter({
      pages:  process.env.OUT_DIR || 'build',
      assets: process.env.OUT_DIR || 'build',
      precompress: false,
    }),
    paths: { base, relative: false },
  },
};
```

and, in the root `+layout.js`:

```js
export const prerender = true;
export const trailingSlash = 'always';
```

Each line earns its place:

| Requirement | Why | Verified |
|---|---|---|
| `paths.base` from the env var | no flag exists; Kit's validator demands a leading and no trailing slash, so `/__MUX__` is valid and `/__MUX__/` throws at config load — a loud failure, which is what we want | yes |
| `paths.relative: false` | with the default `true`, asset URLs are relative and `base` is computed from `location` at runtime; the build works but the sentinel is incidental | yes — 4 of 23 files carry it with `false`, 3 of 21 with `true`, and for different reasons |
| `pages`/`assets` from `OUT_DIR` | adapter-static's default is `build/`. An absolute path works — the option is handed straight to `builder.writeClient`/`writePrerendered` — so output can go to `runtime/apps/<name>/dist` with no staging copy, but it is **not documented**, so re-check it on adapter upgrades | probe only |
| `precompress: false` | `.br`/`.gz` siblings hold the sentinel in compressed bytes that `ReplaceAll` cannot reach; the gateway would serve a correctly-named file with an unrewritten base | by inspection of rewrite.go |
| `trailingSlash = 'always'` | the default emits `about.html`; Go's `http.FileServer` does not try `.html`, so every inner route 404s | yes — `build/about.html` vs `build/about/index.html` |
| `prerender = true` in the root layout | adapter-static's `strict` (default `true`) fails the build otherwise | fails loudly already |

SPA mode is the alternative to the last two: `fallback: 'index.html'` plus
`export const ssr = false`. Note **`fallback: '200.html'` — the value SvelteKit's
own docs use as their example — produces a dist whose only HTML file is
`200.html`, which muxbuild rejects at [main.go:361](../../cmd/muxbuild/main.go)
for having no `index.html`.** Also useful: a fallback build is fully absolute
regardless of `paths.relative`, because Kit knows a fallback is served at
arbitrary depth.

`Verify` for SvelteKit therefore adds three checks Astro does not need: no
`*.html` outside a directory (other than `index.html`/`404.html`), no `.gz`/`.br`
siblings, and the sentinel present in **every** HTML file rather than merely
somewhere — the last is what distinguishes a real `relative: false` build from
one that passed by accident.

One trap worth writing down: the service worker Kit generates **never** contains
the sentinel in any mode. Its base is hardcoded to
`location.pathname.split('/').slice(0,-1).join('/')`, independent of
`paths.base`. That is the correct outcome — the worker is right at any prefix
for free — but a naive "every JS file must contain the sentinel" assertion would
fail a perfectly good build.

### Do the others generalise?

Short answer: **Vite yes, Eleventy with a caveat that proves the point, Next no.**

- **Vite** is a near-clone of the Astro branch (`--base`, `--outDir`), with one
  real difference: Vite's documented base convention *includes* a trailing slash
  (`/foo/`) where SvelteKit's forbids one. One `base_placeholder` cannot be
  passed verbatim to both, so the builder — not the config — normalises.
- **Eleventy** has the right flags (`--pathprefix`, `--output`) and the wrong
  semantics: `pathPrefix` rewrites nothing by itself; full rewriting needs the
  `<base>`-plugin, i.e. the approach rejected above. Supportable, but the
  orchestrator cannot promise correctness from the flags alone — which is the
  case that shows this abstraction is about *conventions*, not flags.
- **Next.js** needs `basePath` + `output: 'export'` (both config-file only),
  `trailingSlash: true` for the same shape reason, does not apply `basePath` to
  `next/image` sources, and drops a long list of features under static export.
  Lowest priority.

## The verification story

The assertion itself does not change, and its framework-blindness is the
design's load-bearing property: `inspectDist`
([main.go:419-461](../../cmd/muxbuild/main.go)) counts files, notes `hasIndex`,
and counts files containing the sentinel; the fatal check is
`BasePlaceholder != "" && withPlaceholder == 0`
([main.go:367](../../cmd/muxbuild/main.go)). *The contract is independent of how
the sentinel got there.* What changes is that one blunt check stops being enough
once the output shapes multiply.

**Universal — every framework, always:**

| Check | Status | Why |
|---|---|---|
| dist exists and is non-empty | exists ([main.go:457-459](../../cmd/muxbuild/main.go)) | — |
| `index.html` **at the dist root** | **tighten** | `hasIndex` is set by an `EqualFold` inside the recursive walk ([main.go:436-438](../../cmd/muxbuild/main.go)), so a build emitting only `blog/index.html` passes it today. The gateway serves `GET /` from `dist/index.html` and nowhere else |
| the same check on the copy path | **new** | `copyFrontend` runs `inspectDist` but asserts nothing from it ([main.go:665-669](../../cmd/muxbuild/main.go)); without an index the landing page is a `FileServer` directory listing, rewritten and served as a 200 |
| ≥1 file carries the sentinel | exists ([main.go:367-377](../../cmd/muxbuild/main.go)) | keep the wording; fix the diagnosis at [main.go:370](../../cmd/muxbuild/main.go), which names `astro.config.*` for every framework |

**Per framework:**

| Framework | New check | Catches |
|---|---|---|
| all | no `*.html` at any depth whose basename is not `index.html`; `404.html` exempt | Astro `build.format: 'file'`, SvelteKit's default `trailingSlash`, a Next export — all three emit `about.html` (at the root *or* nested), which `http.FileServer` will not serve for `/about` |
| `sveltekit` | no `.gz`/`.br` anywhere in dist | `precompress: true`. Not a correctness hole — `http.FileServer` has no sibling-lookup, so a `.gz` is never served unless a URL names it — but it is dead weight the sentinel scan cannot read, and an operator who enabled it expecting compression should be told it does nothing here |
| `sveltekit` | the sentinel in **every** HTML file, not merely one | `paths.relative: true`, where today's check passes incidentally |
| `none` | sentinel fatal, gated on an explicit opt-in — **not** on `base_placeholder` being non-empty, which it always is today ([config.go:244-246](../../internal/config/config.go)); gating on non-empty would fail every relative-URL site, including any future one built the way this plan's option 2 describes | a hand-written app that meant to use the sentinel and got a path wrong |

The obvious worry about the "every HTML file" check is that it fails the apps
that already work, so it was measured rather than guessed: against the built
dists, readerr carries the sentinel in **18 of 18** HTML files and workoutt in
**11 of 11**, and no dist in the repository contains an HTML file whose basename
is not `index.html`. Both proposed checks pass everywhere today, so they can
ship fatal rather than as warnings — the reason to stage them is the risk of
being *wrong about a framework*, not about these four apps.

One limit worth writing down rather than fixing: `scanLimit` is 8 MiB
([main.go:58](../../cmd/muxbuild/main.go)) while the gateway's rewrite cap is
16 MiB ([rewrite.go:36](../../internal/gateway/rewrite.go)). A 12 MiB
sentinel-bearing bundle would be rewritten at serve time and never scanned at
build time. Nothing here emits one; a framework that did would have a
verification hole.

## What this does not change

**The gateway's serving path.** Not one line. (The gateway *binary* does change:
`cmd/mux` links `internal/config`, so a field on `config.App` is a struct it
carries, and because `apps.json` is decoded with `DisallowUnknownFields` a
gateway built before this change refuses to start on any config naming
`framework`. `mux` and `muxbuild` ship together, and always did.) Serving is kind-blind and framework-blind after
the routing fork: `serveStatic`
([rewrite.go:259-278](../../internal/gateway/rewrite.go)) hands its output to the
same `rewriteRecorder` the proxy path uses, and that recorder only knows about
content types and a byte string. A SvelteKit dist and an Astro dist are the same
thing to it. Every requirement in this document is a *build-time* contract whose
entire purpose is to make that continue to be true.

## Rollout

Five stages. Each is shippable on its own — with one constraint that is not
negotiable: the builder extraction and the move of detection into planning are
**one stage**, because splitting them ships a release where every `git+` app
quietly takes the copy path.

| # | Change | Test that proves it |
|---|---|---|
| 1 | Add `Framework` to `config.App`; `Validate` accepts empty or a registered name; no behaviour change | config test: unknown framework is a load error naming the valid ones; the shipped `apps.json` still loads |
| 2 | Extract `astroBuilder` and `staticBuilder` from `buildFrontend`/`copyFrontend`, dispatch through the registry, and resolve the framework **in the planning loop** — detection cannot be staged separately without a release in which `git+` apps silently take the copy path | `go test ./cmd/muxbuild`; `muxbuild -clean` on all four apps produces byte-identical dists; an app from a `git+` URL with no `framework` key builds rather than being copied |
| 3 | Key `findToolchain` by tool name rather than by `wantFrontend` | a plan of only `none` apps builds with npm off the PATH |
| 4 | The check set: universal ones tightened, per-framework ones added | a fixture dist with `about.html` fails with a message naming `trailingSlash`; a fixture with only `blog/index.html` fails for having no root index |
| 5 | Add `svelteKitBuilder` | a scaffolded SvelteKit app in `examples/`, built by `muxbuild` in CI, mounted and asserted in `test/api.sh` the way `local-sync-template` now is |

The four shipped apps get an explicit `"framework": "astro"` at stage 2 — not
because they need it, but because the detection fallback should be the thing
nothing in this repository actually relies on.

## Open questions and risks

- **`.html` fallback in `serveStatic`.** Teaching the file server to try
  `<path>.html` would make SvelteKit's and Next's default shapes work, and would
  remove the `trailingSlash` requirement. It is a small change to one function —
  but it is a change to the *serving* contract, which this plan otherwise
  leaves untouched, and it makes the gateway's behaviour depend on a convention
  no config declares. Deferred deliberately; revisit if a second framework needs
  it.
- **The env-var route inherits a Windows hazard the argv route does not.**
  `BASE_PATH=/__MUX__` typed in Git Bash becomes
  `BASE_PATH=C:/Program Files/Git/__MUX__` before the process sees it, and
  SvelteKit then rejects it. muxbuild itself is immune — it sets `cmd.Env`
  directly and never goes through a shell, the same reasoning already documented
  for `--base` — but anyone reproducing a build by hand will hit it, and it
  belongs in the docs beside the `MSYS_NO_PATHCONV` note in
  [test/README.md](../../test/README.md).
- **`npm ci` is skipped whenever `node_modules` exists**
  ([main.go:331-337](../../cmd/muxbuild/main.go)). That heuristic is defensible
  today; with more frameworks it becomes the reason a build uses the wrong
  adapter version after a `package.json` change. Not this plan's problem to
  solve, but this plan multiplies the ways it bites.
- **Node version.** Astro and SvelteKit have different minimums and the
  Dockerfile gates on Node 20+ ([Dockerfile:48-56](../../Dockerfile)). A
  per-builder minimum-version declaration is probably the right shape, and is
  out of scope until something actually needs it.
- **Monorepos and pnpm workspaces.** `Request.Src` is one directory and `npm ci`
  runs in it. An app whose frontend is a workspace member has its lockfile a
  level up. No plan; name it so nobody is surprised.
- **Build caching.** Each builder writes straight into `runtime/apps/<name>/dist`
  and nothing tracks input hashes, so every build is a full rebuild. Fine at four
  apps; the `-only` flag is the current answer.

## Rejected alternatives

| Alternative | Why not |
|---|---|
| A `build_command` string in `apps.json` | It is a shell command, and the entire argument-handling design of muxbuild exists to keep a shell out of the path where `--base=/__MUX__` is passed ([main.go:16-21](../../cmd/muxbuild/main.go)). It also gives up `Verify`: a string cannot state its own post-conditions. |
| A per-app build script hook (`muxbuild.sh` in the app repo) | Moves the contract into the app, where this repository cannot verify it, and makes every app's build a bespoke thing to audit. The verification story is the reason muxbuild exists. |
| A Dockerfile per app | Correct isolation, wrong cost: it makes Docker a hard build dependency for a `go run ./cmd/muxbuild` that currently needs only Go and Node, and multiplies image build time by the number of apps. |
| Detect the framework from `package.json` dependencies | Silently wrong in a monorepo, depends on a transitive graph, and produces its diagnosis after `npm ci` has already run. Detection stays a two-case fallback for old configs; anything new declares itself. |
| A new `kind` per framework | Conflates "how is it built" with "does it have a backend", and cannot express a SvelteKit frontend with a Go sync backend. See [the-kinds-system.md](../dev/the-kinds-system.md). |
