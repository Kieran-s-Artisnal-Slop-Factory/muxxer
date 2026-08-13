# 0.2.0 (Unreleased)

## Features

- **The gateway has its own version in the footer, and its own release notes.**
  Every page now ends with `Muxxerr — v0.2.0`, where the version opens the same
  release-notes modal the app cards use, rendered from this file. `muxbuild`
  records muxxerr's commit, build time and repository URL to
  `runtime/gateway.json` and renders `CHANGELOG.md` to `runtime/changelog.html`
  on every run, `-only` included. Without those (a checkout that has not been
  built) the footer prints the version as plain text rather than an inert
  button. The footer's old tagline is gone.
- **Release-notes modals say which build they describe.** Every modal — the new
  gateway one and every app's — now carries a line under the title: the build
  date in prose ("Built August 12th, 2026") and the commit as a chip linking to
  that exact commit in the app's repository. The repository URL comes from the
  source checkout's `origin` remote, captured at build time and normalised to
  https with any credentials stripped; `scp`-style and `ssh://` remotes are
  rewritten, and anything that cannot become a browsable URL leaves the hash as
  plain text instead of a link that goes nowhere. The modal markup itself is now
  one shared template rather than two copies that had already drifted.
- **Two more apps, and the first two that are frontend-only.**
  [learn-anywhere-builder](https://github.com/Kieran-s-Artisnal-Slop-Factory/learn-anywhere-builder)
  and
  [local-sync-template](https://github.com/Kieran-s-Artisnal-Slop-Factory/local-sync-template)
  are vendored as submodules under `apps/` and served as `kind: "static"` — no
  child process, no database, one login and one per-user URL each. Both are
  Astro projects at their repository *root* rather than in a `frontend/`
  subdirectory, so both set `"frontend_dir": "."`.

## Bug Fixes

- **A static app no longer offers a database download.** The dashboard card
  showed **Download data** for every app, including the ones that keep
  everything in the browser; clicking it on a static app produced a 404 about an
  instance that had "never been opened". The admin page's *Databases* column had
  the same dead export link. Both are now conditional, and the two endpoints
  behind them (`/apps/<app>/export` and
  `/admin/instances/<user>/<app>/export`) refuse a static app with a sentence
  that says why, rather than falling through to the exporter — where `db_file`
  is empty for a static app and the failure surfaces as either a misleading 404
  or a 500 from vacuuming a directory.
- **The Docker submodule fallback cloned non-recursively.** Building an image
  from a context whose submodules were empty produced a `learn-anywhere-builder`
  with its own `reader-template/` submodule missing — which builds, serves and
  works right up to the moment somebody exports a course. The fallback now
  clones `--recurse-submodules --shallow-submodules`.
- **An app's logs outlived the app.** `ForgetLogs` existed, said in its own doc
  comment that nothing called it, and nothing did — so removing an app stopped
  its child and left the log tail in memory. Adding the app again opened its log
  page on lines written before the removal, describing an instance the user
  believed they had got rid of. It is now called from both places that end an
  instance's life: removing an app, and deleting an account — the latter across
  every configured app rather than only the running ones, since an instance that
  idled out hours ago still has a tail.
- **`test/api.sh` asserted a file readerr does not ship.** `favicon.svg` was in
  the anonymous-PWA-asset loop, but readerr builds `icon.svg` and `favicon.ico`,
  so that assertion could never pass. It is now the assertion that actually
  matters: a name on the public allowlist that the app does not ship stays
  behind auth instead of becoming a hole.

## Other

- **Docs — an overhaul of `docs/dev` and `docs/admin`.** Every document was
  audited against the source and corrected. The two worst were in
  [architecture.md](docs/dev/architecture.md): it claimed each child process
  gets its own `TZ` and its own `NOTIFY_INTERVAL_SECONDS` (it does not — the
  child inherits the gateway's environment, and `env` is per-*app*, so two users
  of workoutt share both), and it described rewriting as something that happens
  to a proxied stream, which has not been true since static apps existed. Also
  corrected: that an unauthenticated request is redirected to `/login` (a
  script-initiated one gets a 401 and JSON), that reserved names are checked
  only at load and signup (they are checked on every request), and the
  directory-tree section, which predated several files.
- **Docs — code comments.** Comments across `internal/` and `cmd/` were brought
  back in line with the code they sit above; nothing under `apps/` was touched,
  and the change was verified to be comments-only by comparing every file's
  comment-stripped syntax tree against `HEAD`. Several comments that were merely
  restating their own code were deleted rather than rewritten.
- **Patches — two stale claims.** [05-hardening.md](patches/05-hardening.md)
  said the supervisor "sets `BIND_ADDR=127.0.0.1` in the child's environment —
  which today the child ignores", making §5.1 look like the half of a fix that
  activates an existing setting. Nothing in `cmd/` or `internal/` mentions
  `BIND_ADDR` at all, so the patch is the whole fix and needs a supervisor
  change beside it. [04-generator.md](patches/04-generator.md)'s diff context had
  drifted by one import.
- **An empty `.work/`** at the repository root, left behind by an older
  `api.sh` that ran from there rather than from `test/`, was removed.
- **Docs — a refactor plan.** New
  [further-cleanup.md](docs/improvements/further-cleanup.md): five places where
  the code says the same thing twice, ranked by value against risk. The first
  has already diverged — `serveStatic` strips `Range` before handing a request
  to the file server and `ServePublicAsset` does not, so a public asset fetched
  with `Range` and `Accept-Encoding: gzip` is re-compressed after the headers
  describing it were written.
- **Docs — the kinds system.** New [docs/dev/the-kinds-system.md](docs/dev/the-kinds-system.md):
  what a `kind` decides, all twenty-one places the code branches on it, the
  fields that are silently inert under `static`, the code that assumes a kind
  without naming one, and the procedure for authoring a new kind. It also
  records several latent rough edges found while writing it — `api_prefixes` on
  a static app, `copyFrontend` asserting nothing about `index.html`, `backup_path`
  being read by nothing, and `internal/config` having no tests.
- **Docs — a correction.** [adding-an-app.md](docs/dev/adding-an-app.md)'s
  troubleshooting table claimed a `kind: "static"` app given a sync-only key
  produces the `DisallowUnknownFields` startup error. It does not — that check is
  per key *name* and knows nothing about kinds; such a key parses, validates and
  is then ignored.
- **Docs — expanding the static kind.** New
  [docs/improvements/static-kind-expansion.md](docs/improvements/static-kind-expansion.md):
  a staged plan for a `framework` key on the app config, so the static kind can
  build Astro, SvelteKit, or nothing at all, instead of hard-coding
  `npx astro build`.
- **Docs — submodules.** [docs/dev/app-sources.md](docs/dev/app-sources.md) now
  covers the two-level case this repository actually has: recursive cloning,
  `git pull --recurse-submodules` and `submodule.recurse`, why
  `git submodule update --remote --recursive` is the wrong tool (verified: it
  moves `reader-template` off the commit the builder pins), adding a new app as
  a submodule, and the housekeeping commands.
- **Docs — static apps.** [docs/dev/adding-an-app.md](docs/dev/adding-an-app.md)
  documents the two shipped static apps, the `frontend_dir: "."` trap, and how
  Astro's `--base` flag beats an `astro.config.mjs` that sets `base` itself.
  The claim that manifest icons in a subdirectory break PWA installation was
  wrong and has been corrected — only the manifest is fetched without
  credentials; the icons it names are ordinary authenticated subresources.
- **Docs — users.** [docs/user/getting-started.md](docs/user/getting-started.md)
  explains the cards that show only **Remove** and say "no database".
- **Tests.** `api.sh` gained a section for the static kind — mostly assertions
  about absence, which is the part that rots silently. The assertion counts in
  [README.md](README.md) and [test/README.md](test/README.md) were stale (51)
  and now match what the suite runs (82).

# 0.1.0 July 22nd 2026

- initial release
