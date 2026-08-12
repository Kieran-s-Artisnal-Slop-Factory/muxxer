# 0.2.0 (Unreleased)

## Features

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
- **`test/api.sh` asserted a file readerr does not ship.** `favicon.svg` was in
  the anonymous-PWA-asset loop, but readerr builds `icon.svg` and `favicon.ico`,
  so that assertion could never pass. It is now the assertion that actually
  matters: a name on the public allowlist that the app does not ship stays
  behind auth instead of becoming a hole.

## Other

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
