# 0.3.0 August 22nd 2026

## Features

- **Scheduled backups, from the admin panel.** `/admin` has a **Backups** card:
  any number of schedules, each with a name, a frequency (`30m`, `12h`, `1d`,
  `2w` — five minutes to a year) and how many copies to keep. Every run takes a
  `VACUUM INTO` snapshot of each user's database for every sync app — the same
  primitive Export uses, consistent whether or not the app is running — into
  `data/backups/<id>-<name>/<user>/<app>/<timestamp>.db`, then prunes that
  instance's directory to the newest *n*. **Each schedule keeps its own clock,
  its own directory and prunes only what it wrote**, so a daily rule keeping
  three can never delete the one file a monthly rule keeps: monthly/1, weekly/2,
  daily/3 leaves exactly one, two and three files, and
  [internal/backup/backup_test.go](internal/backup/backup_test.go) runs that
  scenario over six simulated weeks to prove it. A run that lands late is
  stamped on the schedule's rhythm rather than the wall clock, so a 03:00 daily
  stays a 03:00 daily. **Run now** takes a copy immediately and counts as a run;
  **Remove** forgets the rule and keeps its files, and says where they are.
  `/admin/backups` lists every snapshot with a download link, audited as
  `backup.download`; creating, running and removing are audited too. Instances
  of static apps have no database and are not backed up; `mux.db` and
  `pepper.key` are deliberately excluded, because
  [operations.md](docs/admin/operations.md) is explicit that those two must be
  kept apart. What it is not is off-site — the snapshots sit on the same disk —
  and the README's "what this is not" now says so instead of "not a backup
  system". New package [internal/backup](internal/backup), a `backup_schedules`
  table, and the gateway's export now calls `backup.VacuumInto` so there is one
  way to copy a database here.
- **An About modal, from the app's README.** If an app's source root has a
  `README.md`, `muxbuild` renders it to `runtime/apps/<name>/readme.html` through
  the same escaping converter as the changelog, and the dashboard offers an
  **About** button — on the installed card and, more usefully, in the
  "Available to add" list, so a person can read what an app is before adding
  it. Same modal template, same build line, its own id (`about-<name>` beside
  `notes-<name>`), so an app with both opens the one asked for. No README, no
  button. The converter learned two things READMEs have and changelogs rarely
  do: images become their alt text (a relative path into the app's repository
  resolves to nothing here, and a remote one would be an external request from
  the gateway's own page — a badge `[![ci](img)](href)` collapses to a plain
  link), and HTML comments are dropped rather than shown escaped.
- **An update check for the apps.** `/admin` → **Configured apps** is now a
  table with a **Check for updates** button. For each app it runs `git fetch` in
  the app's checkout — the submodule, a local path, or the build cache of a
  `git+` source — and compares HEAD with the upstream branch (the tracking
  branch, else the remote's default, else `main`/`master`; a pinned `git+…#ref`
  is compared with that ref). A row then says **Up to date**, **N commits
  behind** with a **Review changes** button, or **Could not check** with the
  reason — no `git`, not a checkout, no `origin`, offline, no upstream branch —
  because a bare "unknown" helps nobody. Review opens the commits and the
  entries in the upstream `CHANGELOG.md` that are not in the local one, pulled
  out of the fetched objects (`git show <upstream>:CHANGELOG.md`) and rendered
  through the same escaping converter as every other app text, so nothing has
  to be updated to read what an update would bring; when the two changelogs
  cannot be lined up, the whole upstream file is shown and says so. The check
  moves nothing, is audited as `apps.check`, and its results are in memory and
  dated on the card. New package [internal/updates](internal/updates); the
  markdown renderer moved from `cmd/muxbuild` to [internal/markdown](internal/markdown)
  so the gateway can render a changelog it did not build.
- **The `muxaddapp` form is in the gateway.** **Tools → Create app manifest**, at
  `/tools/addapp/`, for administrators: the same multi-step page
  `muxaddapp --web` serves, with a link back to the dashboard. The model and
  the page moved from `cmd/muxaddapp` to a new [internal/addapp](internal/addapp)
  so both mountings serve the same bytes; the page's one fetch became relative
  (`api/render`) for exactly that reason, and the bare `/tools/addapp` redirects
  to the slash form so that fetch cannot land at `/tools/api/render`. The render
  endpoint answers a non-admin with a JSON 403 rather than a login redirect the
  page script would try to parse. The standalone command is unchanged in
  behaviour, and its CLI summary now prints the same rows as the web form's
  Review tab rather than a second copy of the list.

## Bug Fixes

- None.

## Other

- **Tests.** A reusable in-process harness for `internal/web` handler tests
  ([harness_test.go](internal/web/harness_test.go)): a real store in a temp
  directory, the real router, real cookies — which is what the backup and
  add-app handler tests run through, including the admin gate, CSRF, the
  download's path validation, and that removing a schedule keeps its files.
  `internal/backup` is tested down to the file names: same-second snapshots get
  sequence numbers and are ordered by time-then-sequence rather than by name
  (where `-2.db` sorts before `.db`), pruning never touches a file the package
  did not write, and a snapshot taken while another connection is inserting
  passes `integrity_check`. `api.sh` grew from 90 to 119 assertions and
  `forms.py` from 26 to 37; both suites were run green against a built gateway.
- **Docs.** [operations.md](docs/admin/operations.md) gains "Scheduled backups,
  from the admin panel" — the layout on disk, the independence rule, restore
  and verify, and what it is not; [deployment.md](docs/admin/deployment.md)
  points at it from the compose volume. [versioning.md](docs/dev/versioning.md)
  covers the About pipeline and its files; [adding-an-app.md](docs/dev/adding-an-app.md)
  and [getting-started.md](docs/user/getting-started.md) mention the button;
  [the-kinds-system.md](docs/dev/the-kinds-system.md) records the two new
  kind branches; [muxaddapp.md](docs/improvements/muxaddapp.md) records the
  move into the gateway. The README's URL table lists `/tools/addapp/` and
  `/admin/backups`, and its test counts are current again.

# 0.2.0 August 13th 2026

## Features

- **A `framework` key, and a builder per framework.** The static kind built
  Astro or nothing at all, and which one you got was decided by whether the
  directory had a `package.json` — so pointing `source` at a SvelteKit app ran
  `npx astro build` in it. Frontends are now built by a builder chosen from the
  app's `framework`: `astro`, `sveltekit`, or `none` (a directory copied
  verbatim). Omitting the key detects exactly as before, so no existing
  `apps.json` changes behaviour, and the four shipped apps rebuild
  byte-identically. It is orthogonal to `kind` — a SvelteKit frontend with a Go
  sync backend is a legal combination. Implements
  [static-kind-expansion.md](docs/improvements/static-kind-expansion.md), which
  now records what the plan got wrong.
- **The build checks what a framework can get wrong.** Four post-conditions, two
  universal and two per framework: an `index.html` **at the dist root** (the old
  check accepted one at any depth, and the gateway serves the shell from the
  root and nowhere else); no route emitted as a bare `.html` file at any depth,
  because `http.FileServer` does not try that extension and every inner route
  would 404; no precompressed siblings, which nothing serves; and, for
  SvelteKit, an absolute sentinel URL in every page. All four were verified
  against a real SvelteKit build rather than only unit tests.
- **A new command, `muxaddapp`.** Asks the questions in
  [adding-an-app.md](docs/dev/adding-an-app.md) one at a time and prints the
  `apps.json` block plus the git commands; `--web` is the same multi-step form
  in a browser, one embedded page with no build step and no external requests.
  It writes nothing and runs no git command, deliberately —
  [muxaddapp.md](docs/improvements/muxaddapp.md).
- **A `forge` key.** The URL that shows a commit differs per host, and a
  hostname cannot reveal which software is behind it, so the release-notes chip
  linked every commit as though it were GitHub. `forge` accepts `github` (the
  default), `gitlab`, `gitea`, `forgejo` and `local` — the last showing the hash
  without linking it — and an unknown value is a config error naming the
  accepted ones rather than a guess. `site.forge` does the same for muxxerr's
  own repository.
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
- **Updated app versions**: Bumped Workoutt and Readerr to v0.2.0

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
- **Building with a config outside the repository deleted the gateway's release
  notes.** `muxbuild` renders muxxerr's own `CHANGELOG.md` from the directory
  `apps.json` was loaded from — usually the repository root, but `-config` exists
  precisely so it need not be. Pointed elsewhere, it found no `CHANGELOG.md`,
  removed the previously rendered one as stale, and the footer's version quietly
  stopped opening anything. The removal is still correct; it now says so in the
  build log, naming the directory it looked in.
- **`findToolchain` demanded Node for apps that never run it.** The requirement
  came from "this app has a frontend directory", so a folder of hand-written
  HTML — which shells out to nothing — refused to build on a machine without
  npm, with a message about building frontends. Builders now declare the tools
  they exec, and a plan of only `none` apps resolves none.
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
