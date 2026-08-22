# Versioning: the splash, the footer and the dashboard badges

Two build identities are surfaced, and both follow the same rule — **show it if
it is available, change nothing if it is not.**

1. **The gateway's own** version and commit, in the startup splash and in the
   footer of every page, where the version opens muxxerr's own release notes.
2. **Each app's** version and commit, as a badge on its dashboard card, and in
   that app's release-notes modal.

The two are surfaced by the same code — one `version.AppBuild` struct, one
`release-notes` template — but they are **not** sourced the same way, and the
one asymmetry is deliberate: the gateway's version number comes only from the
embedded `VERSION` file, never from a file on disk beside the build metadata.
See [writeGatewayInfo](../../cmd/muxbuild/buildinfo.go) for why.

## The gateway (the startup splash)

`mux` prints a small banner to **stderr** at startup (stdout stays pure JSON for
log shippers), and repeats the same facts in the structured `muxxerr listening`
log line:

```
    *
   /|\    muxxerr  ·  v0.2.0 (3d1506045, dirty)
  * * *   an auth gateway for local-first apps
```

### Version — where to update it

The gateway's version is the contents of one file:

```
internal/version/VERSION
```

**That is the single place to bump it** — and it is now the *only* place, which
it was not always. There is deliberately no `VERSION` at the repository root any
more: `muxbuild` reads a `VERSION` from an app's source root, the gateway's own
"source root" is the directory `apps.json` was loaded from, and a root file would
therefore have been a second version string that could silently disagree with the
embedded one. `writeGatewayInfo` blanks the field it captures for exactly this
reason (`cmd/muxbuild/buildinfo.go:248-250`), so a stray root `VERSION` is ignored
rather than obeyed — but do not add one back and rely on that.

It is embedded into the binary at compile time (`go:embed`), so changing it and
rebuilding is the whole procedure. It shows as `v<contents>`, in the splash and in
the footer.

### Commit — automatic where it can be

The commit is resolved in this order:

1. **A linker override** — `internal/version.gatewayCommit`, set with
   `-ldflags`. Used where the Go build cannot see git (below).
2. **The Go build's embedded VCS stamp** — automatic for a normal
   `go build ./cmd/mux` inside a git checkout, including the dirty flag. (`go run`
   does not always embed it; a real build always does.)
3. **Nothing** — the splash then shows just the version. No error, no blank
   `()`.

To stamp a commit into a build that has no git context:

```bash
go build -ldflags "-X muxxerr/internal/version.gatewayCommit=$(git rev-parse HEAD)" ./cmd/mux
```

**In the Docker image** this is already wired: `.dockerignore` drops every `.git`,
so the build cannot read the VCS stamp, and CI passes the commit as a build-arg
instead — `MUX_COMMIT=${{ github.sha }}` in
[.github/workflows/docker.yaml](../../.github/workflows/docker.yaml), consumed by
`ARG MUX_COMMIT` in the [Dockerfile](../../Dockerfile). Building the image
yourself without that arg just omits the commit.

## The gateway (the footer)

Every page ends with `Muxxerr — v0.2.0`, and the version is a control, not a
decoration: it opens the same release-notes modal the app cards use, for muxxerr
itself (`internal/web/templates/layout.html:142-152`).

It is fed by the two artefacts every app gets, written for the gateway instead:

| Artefact | Path | Helper |
|---|---|---|
| build metadata | `runtime/gateway.json` | `config.GatewayBuildPath` |
| rendered release notes | `runtime/changelog.html` | `config.GatewayChangelogPath` |

They sit at the *root* of the runtime directory rather than under `apps/`
because the gateway is not an app: nothing serves it at `/<user>/<name>/` and it
has no instance (`internal/config/config.go:413-419`). `muxbuild` writes both on
every run — **including `-only <app>`**, because they describe muxxerr rather
than any app (`cmd/muxbuild/main.go:221-223`) — from the repository root
`CHANGELOG.md` and the repository's own git checkout.

Two consequences worth knowing:

- **`gateway.json` deliberately carries no version.** `writeGatewayInfo` blanks
  it. Only the commit, build time and repository URL come from the file; the
  version beside them is always the embedded one.
- **No rendered changelog means the footer degrades to plain text**, not to an
  inert button — a checkout that has never been through `muxbuild` still has a
  version in its footer, it simply does not click
  (`internal/web/web.go:244-247`, `layout.html:145-149`).

The gateway's commit has a second source, and it matters in exactly one place.
In the Docker image `muxbuild` has no `.git` to read, so `gateway.json` carries
no commit — but the `mux` binary in that image was linked with one, from
`MUX_COMMIT`. The modal prefers the recorded commit and falls back to the linked
one (`internal/web/web.go:248-253`), so it shows a hash either way.

## The apps (the dashboard badge)

Each app's card on the dashboard shows a small badge with its version and/or
commit — `1.4.0 · 3035d7f2a`, or just `3035d7f2a`, or just `1.4.0`. **An app with
no version and no commit gets no badge, and its card looks exactly as it did
before.**

### How it works

`muxbuild` captures the information at build time and writes it beside the app's
other build output:

```
runtime/apps/<name>/build.json
```

```json
{
  "version": "1.4.0",
  "commit": "3035d7f2a",
  "commit_full": "3035d7f2a6b191fcab084bdcaeedc504aa85e4f9",
  "dirty": true,
  "built_at": "2026-07-22T16:07:08Z",
  "repo": "https://github.com/you/app"
}
```

Every field is `omitempty`, so an app with no git and no `VERSION` serialises to
`{}` — the file is still written, and the dashboard is unchanged.

The gateway reads every `build.json` once at startup and badges the dashboard
(`internal/web`, `internal/version.AppBuild`). The `BUILD` column in `muxbuild`'s
own summary table shows the same value, so you can see what was captured without
starting the gateway. The full commit and build time appear in the badge's hover
tooltip; the badge itself stays short.

### Where each field comes from

| Field | Source | Notes |
|---|---|---|
| commit | `git -C <app source> rev-parse HEAD` | the normal from-source path; works for submodules and `git+` sources |
| commit (fallback) | a `COMMIT` file in the app's source root | used only when git cannot run — see Docker below |
| dirty | `git status --porcelain -uno` | tracked files only, so `node_modules` and editor droppings do not mark a build dirty; renders as `<hash>-dirty` |
| version | a `VERSION` file in the app's source root | optional; shown **verbatim** (write `v1.4.0` if you want the `v`) |
| repo | `git -C <app source> remote get-url origin` | normalised to an https URL with any credentials stripped; `scp`-style and `ssh://` remotes are rewritten. This is what turns the commit into a link |
| repo (fallback) | a `REPO` file in the app's source root | same reason `COMMIT` exists — nothing writes one today, see Docker below |
| forge | the app's `forge` key in `apps.json` | decides the URL shape; copied into `build.json` at build time, not sniffed from the hostname |

`repo` and `forge` together build the commit link. A remote this cannot make a
browsable https URL out of yields no `repo` at all, and the hash is then shown
as plain text rather than as a link that goes nowhere.

### The `forge` key

The URL that shows one commit is not the same on every host, and the hostname
cannot be used to work out which one you are on — a self-hosted Forgejo at
`git.example.com` looks like anything else at that address. So it is declared:

```json
{ "name": "notes", "source": "../notes", "forge": "gitea" }
```

| `forge` | Commit URL | Notes |
|---|---|---|
| omitted, or `github` | `<repo>/tree/<hash>` | the default, and what every app here uses |
| `gitlab` | `<repo>/-/tree/<hash>` | the `/-/` separator is required for a project under a subgroup |
| `gitea` | `<repo>/src/commit/<hash>` | |
| `forgejo` | `<repo>/src/commit/<hash>` | a Gitea fork; same scheme |
| `local` | none — the hash renders as plain text | a checkout with no hosting behind it |

Anything else is a **config error naming the accepted values**, not a fallback
to a guess: a wrong URL shape 404s on a host the reader has no reason to doubt,
and failing at load is cheaper than failing in someone's browser
(`internal/config/config.go`, `Validate`).

The gateway's own repository has the same question, and the same answer in a
different place — `site.forge`, because muxxerr is not an app:

```json
{ "site": { "forge": "gitea" }, "apps": [] }
```

So, to **add a version** to an app, put a `VERSION` file in that app's repository
root:

```bash
echo "1.4.0" > apps/readerr/VERSION
go run ./cmd/muxbuild -config apps.json -only readerr
```

The commit needs nothing — it is read from the app's git checkout automatically.

### Making the badges work in the Docker image

Inside the image, `git` cannot be used against the app sources (`.dockerignore`
drops every `.git`, deliberately — see the [deployment doc](../admin/deployment.md#building-the-image-and-how-the-multi-arch-cross-compile-works)).
Plain files survive into the build context, so:

- **Version:** a `VERSION` file in the app repo works unchanged — it is read from
  disk, not from git.
- **Commit:** the CI workflow writes a `COMMIT` file per submodule before the
  build (`git submodule foreach '… rev-parse HEAD > COMMIT'`,
  [docker.yaml:59-60](../../.github/workflows/docker.yaml)), and `muxbuild`
  falls back to it. If you build the image yourself and want commit badges,
  either write those `COMMIT` files first, or build the submodules out and pass
  them in the same way.
- **Repository link:** nothing writes a `REPO` file today, so in the published
  image the release-notes modals show their hashes as **plain text, not links**.
  The commit is right; only the link is missing. Writing `REPO` beside `COMMIT`
  in that same CI step is the fix, and it has not been done.

`COMMIT` and `REPO` files are build-time artifacts, not something to commit to
an app repo (git already knows both); keep them gitignored in the app if you
generate them locally.

## Release notes (a `CHANGELOG.md`)

If an app's source root has a **`CHANGELOG.md`**, its card on the dashboard gets a
**Release notes** button that opens the changelog in a modal (`<dialog>`). No
`CHANGELOG.md` means no button, and the card is unchanged. The gateway's own
`CHANGELOG.md`, at the root of this repository, is the same feature pointed at
muxxerr — it is what the version in the footer opens.

### How it works

`muxbuild` renders `CHANGELOG.md` to HTML **at build time** and writes it to
`runtime/apps/<name>/changelog.html` (and `runtime/changelog.html` for the
gateway); the gateway reads that and injects it into a `<dialog>`, opened by a
small script (the close button is a `<form method="dialog">` and needs no
script). Removing the `CHANGELOG.md` and rebuilding removes the rendered file, so
the button disappears.

### The same thing for `README.md`: the About modal

An app's `README.md`, if it has one, goes through exactly the same pipeline —
rendered by `muxbuild` to `runtime/apps/<name>/readme.html`, read by the gateway
at start-up, shown in the same `<dialog>` template with the same build line —
behind an **About** button. It appears on the installed card *and* in the
"Available to add" list, because the list of apps you do not have yet is where
"what is this?" matters most. The two modals have distinct ids (`about-<name>`
and `notes-<name>`), so an app with both opens the one asked for. No `README.md`,
no button. The renderer learned two things for READMEs that changelogs rarely
need: images become their alt text (a relative path into the app's repository
resolves to nothing here, and a remote one would be an external request from the
gateway's own page), and HTML comments are dropped rather than shown escaped.

### The build line

Every modal carries one line under its title saying which build the notes
describe: the build date as prose — "Built August 12th, 2026", rendered in the
reader's local time — and the short commit as a chip linking to that exact commit
in the repository. Both parts are optional and independently so: no git, no chip;
no usable repository URL, the hash as plain text; neither, no line at all.

There is **one** template behind this, `release-notes` in
[layout.html](../../internal/web/templates/layout.html), used by the chooser
cards and by the footer alike. It was duplicated markup before, and the two
copies had already drifted — only one of them showed the build at all. If you are
changing what a modal shows, that is the only file to change.

### What "rendered" means here

The converter (`cmd/muxbuild/changelog.go`) is deliberately small — headings,
lists, paragraphs, thematic breaks, fenced and inline code, and inline
bold/italic/links. It is **not** a full markdown engine: nested lists, tables and
the like render flat. Keeping the changelog coherent is the app author's job.

The one hard rule is safety. The changelog is injected into the gateway's own
trusted page, so **every character of the source is HTML-escaped first** and the
converter only emits its own fixed set of tags; link targets are scheme-checked
(`javascript:` and friends are dropped, keeping the visible text). The gateway
additionally refuses any rendered file containing a `<script`, as defence in
depth. A `CHANGELOG.md` cannot inject markup or script into the dashboard.

### Authoring

Put a `CHANGELOG.md` in the app's source root — the same place as `VERSION`:

```markdown
# 1.4.0 — 2026-08-01

- The thing you fixed
- The thing you added, see [#42](https://github.com/you/app/pull/42)

# 1.3.0 — 2026-07-10

- ...
```

Then rebuild (`go run ./cmd/muxbuild -config apps.json -only <name>`); `muxbuild`
logs `# changelog.html: <n> bytes from CHANGELOG.md` for apps that have one. In
the Docker image it works the same way as a `VERSION` file — a plain file read
from the build context, no git needed.

## Quick reference

| Surface | Version from | Commit from | Absent → |
|---|---|---|---|
| Gateway splash / log | `internal/version/VERSION` (embedded) | Go VCS stamp, or `-ldflags`/`MUX_COMMIT` | version only |
| Gateway footer version | `internal/version/VERSION` (embedded) | — | never absent; the version is embedded |
| Gateway "Release notes" modal | — (title reuses the embedded version) | `runtime/gateway.json`, else the linked `MUX_COMMIT` | rendered from the root `CHANGELOG.md`; no file → the footer version is plain text, not a button |
| App dashboard badge | `<app>/VERSION` file | `runtime/apps/<app>/build.json`, captured from the app's git or an `<app>/COMMIT` file | no badge |
| App "Release notes" modal | — | same `build.json` | rendered from `<app>/CHANGELOG.md`; no file → no button |
| App "About" modal | — | same `build.json` | rendered from `<app>/README.md`; no file → no button |

And the files involved, by name:

| File | Written by | Read by | Holds |
|---|---|---|---|
| `internal/version/VERSION` | you | `go:embed`, at compile time | the gateway's version — **the one place to bump it** |
| `runtime/gateway.json` | `muxbuild` (every run) | `config.GatewayBuildPath` → `internal/web` | the gateway's commit, build time and repo URL. No version, on purpose |
| `runtime/changelog.html` | `muxbuild`, from the root `CHANGELOG.md` | `config.GatewayChangelogPath` | the gateway's rendered release notes |
| `runtime/apps/<app>/build.json` and `changelog.html` | `muxbuild`, per app | `config.AppBuildPath` / `AppChangelogPath` | the same two things per app |
| `runtime/apps/<app>/readme.html` | `muxbuild`, per app, from `<app>/README.md` | `config.AppReadmePath` | the About modal |
