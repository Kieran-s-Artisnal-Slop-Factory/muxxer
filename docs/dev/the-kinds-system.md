# The kinds system

`kind` is the field in [apps.json](../../apps.json) with the widest blast
radius per character. It answers exactly one question — *does this app get a
child process?* — and everything else that differs between a sync app and a
static one follows from that answer, most of it implicitly, through fields that
`applyDefaults` fills in for one kind and leaves empty for the other.

> Adding an app of a kind that already exists is
> [adding-an-app.md](adding-an-app.md). This page is what `kind` switches on,
> where those switches physically are, and what a third value would cost.

## What a kind actually is

The type is two constants and nothing else
(`internal/config/config.go:25-30`):

```go
type Kind string

const (
	KindSync   Kind = "sync"
	KindStatic Kind = "static"
)
```

A `sync` app is compiled to a binary, spawned per (user, app), health-checked,
proxied to, and idle-stopped. A `static` app is a directory on disk that the
gateway serves through `http.FileServer` with the sentinel rewritten
(`internal/gateway/gateway.go:131-133`). Both get a login, an ownership check,
a per-user URL prefix, an instance row, a base-path rewrite, an account guard
injected into their HTML, and a build badge. The login is not the difference.
The process is.

**Omitting `kind` means `sync`** (`config.go:241-243`). That default is right —
most apps have a backend, and a missing field should not silently produce the
smaller behaviour — but it means a typo'd key name plus `DisallowUnknownFields`
is the only thing standing between you and a static app being planned as a sync
one. `Validate` catches an unknown *value* (`config.go:293-295`); nothing
catches a missing one, because missing is legal.

## The two kinds, field by field

Every field of `App` (`config.go:96-161`), what it means under each kind, and
what happens if you set a sync-only field on a static app anyway — which
`Validate` allows, silently, every time.

| Field | Under `sync` | Under `static` | Set it on a static app anyway |
|---|---|---|---|
| `name` | URL segment `/<user>/<name>/`; matched against `nameRe` and the reserved list (`config.go:283-288`) | identical | — |
| `title` | chooser card; defaults to `name` (`config.go:244-246`) | identical | — |
| `description` | chooser card | identical | — |
| `kind` | the switch | the switch | empty means `sync` (`config.go:241-243`) |
| `source` | repo root through `SourceDir` (`config.go:355-360`); compiled from, and read for `VERSION` / `CHANGELOG.md` | identical and fully meaningful — `writeBuildInfo` and `writeChangelog` run for every task regardless of kind (`cmd/muxbuild/main.go:288-289`) | — |
| `frontend_dir` | defaults to `frontend` for both kinds (`config.go:247-249`). What is tested is whether that **directory exists** (`main.go:127`); absent means an API-only service and muxbuild logs a warning (`main.go:135-136`) | same default, but the directory is **required**: missing, it aborts the entire build with `app %q is static but has no frontend at %s` (`main.go:132-134`) | — |
| `backend_dir` | defaults to `backend` (`config.go:251-253`); `go build` runs there | never defaulted, never read. `BackendSrc` returns `SourceDir` itself, because `filepath.Join(x, "")` is `x` (`config.go:368-370`) | accepted; still never read, because `wantBackend` is false at `main.go:126` |
| `base_placeholder` | defaults to `/__MUX__` (`config.go:264-266`); passed to `astro build --base=` (composed at `main.go:367`), substituted in the proxied response | identical default, identical substitution — `serveStatic` funnels through the same `rewriteBody` (`rewrite.go:122-130`) | — |
| `health_path` | defaults to `/healthz` (`config.go:254-256`); polled until the child answers | never defaulted; nothing polls anything | accepted; inert |
| `db_file` | defaults to `<name>.db` (`config.go:257-259`) | `""`, and the instance directory is not created either — `spawn` is the only thing in the repo that creates it (`supervisor.go:441`) | accepted; inert, because every consumer is separately kind-guarded (`handlers.go:220`, `admin.go:372`, `instanceinfo.go:41`, `sqlconsole.go:239`) |
| `backup_path` | **read by nothing in the repo.** Declared at `apps.json:23,53`, dead for both kinds | same | — |
| `api_prefixes` | defaults to `["/sync/", "/healthz", "/backup"]` (`config.go:260-262`); no-store headers, rewrite exemption, and the root-absolute shim patterns | `nil`, so `isAPI` is always false (`gateway.go:261`) and the app contributes no shim pattern (`shim.go:120-141`) | **accepted, and it mounts shim routes — see below** |
| `env` | merged under `DB_PATH`/`PORT`/`STATIC_DIR`, which always win (`supervisor.go:912-934`) | no child to give it to | accepted; inert |
| `idle_timeout` | the janitor's stop policy (`supervisor.go:687-695`) | a static app is never in `s.instances`, so nothing evaluates it | accepted; inert |
| `always_on` | boots at gateway start (`cmd/mux/main.go:191`, `supervisor.go:370`) | filtered out by both of those | accepted; inert |
| `guarded_routes` | SSRF policy, evaluated at `gateway.go:266` | **evaluated too.** `checkGuards` runs nine lines before the kind switch at `gateway.go:275` | a matching request pays a DNS lookup, bounded at three seconds, to protect an endpoint that cannot exist |

**THE FIELD THAT BITES ON A STATIC APP: `api_prefixes`.** Two things go wrong,
and neither is caught anywhere:

- `APIPrefixPatterns` (`shim.go:120-141`) iterates every app of every kind. A
  static app with `api_prefixes` gets root-absolute shim routes mounted for it
  in the web router (`internal/web/routes.go:81`). An inferred request
  re-enters `g.serve`, reaches the kind switch, and lands in `serveStatic` with
  an API-shaped path — a `FileServer` 404 whose body has been rewritten on the
  way out.
- `serveStatic` and `rewriteRecorder` never consult `rc.isAPI` at all. The
  proxy path returns early for API responses on purpose (`rewrite.go:78-86`),
  so that a user's own data containing the sentinel is never edited in transit.
  The recorder has no such branch (`rewrite.go:306-341`), so it rewrites every
  rewritable body it serves out of `dist/`, `application/json` included
  (`rewritableType`, `rewrite.go:44-56`).

Only the first of those is gated on `api_prefixes`, and it is unreachable today
only because the default is `nil` — a consequence of `applyDefaults` skipping the
block at `config.go:250`. That is now written down where it can be found, in the
`APIPrefixPatterns` doc comment, which says in as many words that it walks every
app of every kind and what a hand-declared `api_prefixes` on a static app would
mount. Written down is not enforced: `Validate` still accepts the field.

**The second is live right now**, for both shipped static apps and for every
sync app's public assets: `ServePublicAsset` (`public.go:71-116`) builds its own
`reqCtx` at `:92-98` that never sets `isAPI` either. It is how a manifest gets
its prefix at all, so it is load-bearing rather than merely harmless. The
`rewriteRecorder` comment now states the rule — every rewritable body off disk
is substituted, `application/json` included — which makes it a documented
constraint on what may be shipped in a `dist/` rather than a trap. Nothing
bounds it in code.

## What `Validate` does not check

`Validate` (`config.go:273-324`) reports every problem rather than the first,
which is the right shape. On kinds it does one thing: it rejects a value that
is neither `"sync"` nor `"static"` (`config.go:293-295`). That is the whole of
it.

It never rejects a sync-only field on a static app. `backend_dir`,
`health_path`, `db_file`, `api_prefixes`, `backup_path`, `idle_timeout`,
`always_on`, `env` and `guarded_routes` are all accepted on a `kind: "static"`
app, silently, with no warning, and every one of them is then either ignored or
— in the `api_prefixes` case above — actively harmful.

**Be clear about what `DisallowUnknownFields` does not buy you here.**
`config.go:211` rejects an unrecognised *key name*, which is why a typo is a
startup error naming the field. But every `App` field decodes into the same
struct regardless of kind, so `{"kind":"static","db_file":"x.db",
"always_on":true}` parses cleanly, validates cleanly, and produces an app whose
`DBFile` and `AlwaysOn` are read by nothing. Unknown-field rejection is
per-name, never per-kind.

[adding-an-app.md](adding-an-app.md)'s troubleshooting row says the same thing,
for the same reason: that error means a mistyped key, full stop.

`internal/config` has no test file at all — no `applyDefaults` test, no
`Validate` test, no path-helper test. The defaulting table above is the most
load-bearing behaviour in the system and it is pinned by nothing.

## The lifecycle

```mermaid
flowchart TB
    JSON["apps.json<br/>kind: sync or static"]
    subgraph Load["config.Load — internal/config/config.go:204"]
        direction TB
        Defaults["applyDefaults:226<br/>empty kind → sync :241<br/>backend_dir / health_path / db_file / api_prefixes<br/>ONLY inside the KindSync block :250"]
        Valid["Validate:273<br/>kind must be sync or static :293<br/>and nothing else about kind"]
        Defaults --> Valid
    end
    subgraph Build["cmd/muxbuild"]
        direction TB
        Plan["plan :126<br/>wantBackend = kind is sync<br/>static with no frontend = hard error :132"]
        Shape["buildFrontend :342<br/>shape chosen by package.json,<br/>NOT by kind"]
        Meta["writeBuildInfo + writeChangelog :288<br/>kind-blind"]
        Plan --> Shape --> Meta
    end
    subgraph Serve["cmd/mux — the gateway"]
        direction TB
        Boot["run(): checkArtifacts :107 — binary only for sync :234<br/>gateway.New :122 — a FileServer per static app :131<br/>startBackgroundWork :133 — always-on pairs :191"]
        Route["serve: public assets → session →<br/>ownership → instance row → guards"]
        Switch{"app.Kind is static?<br/>gateway.go:275"}
        Static["serveStatic<br/>rewrite.go:261"]
        Proxy["sup.Ensure :281<br/>then proxy + modifyResponse"]
        Boot --> Route --> Switch
        Switch -->|yes| Static
        Switch -->|no| Proxy
    end
    subgraph UI["internal/web"]
        direction TB
        Card["chooser card<br/>Running :105, links :114"]
        Deny["logs.go:165, sqlconsole.go:239,<br/>tools.go:70,93, admin.go:372"]
        Card --- Deny
    end
    JSON --> Load
    Load --> Build
    Load --> Serve
    Serve --> UI
```

Read as a sequence, taking a `kind: "static"` app named `notes`:

1. **Config load.** `applyDefaults` sets `Kind` to `sync` only if it is empty,
   so `static` survives; `Title` and `FrontendDir` are defaulted for both kinds;
   the block at `config.go:250` is skipped entirely, so `BackendDir`,
   `HealthPath`, `DBFile` and `APIPrefixes` stay at their zero values.
   `BasePlaceholder` is defaulted afterwards, for both kinds
   (`config.go:264-266`) — which is why a static app is rewritten at all.
2. **Planning.** `muxbuild` sets `wantBackend` false (`main.go:126`) and
   `wantFrontend` from directory existence (`main.go:127`). A static app with no
   frontend directory returns an error from `run` and aborts the whole build,
   not just its own task (`main.go:132-134`), because the frontend *is* the app.
3. **Build.** The frontend shape is chosen by `package.json`, not by kind
   (`main.go:342-344`). Both shipped static apps have one, so both take the
   Astro path and neither exercises `copyFrontend` at all. `writeBuildInfo` and
   `writeChangelog` then run unconditionally (`main.go:288-289`), so a static app
   is eligible for a build badge and a release-notes modal on exactly the same
   terms as a sync one. Eligible, not guaranteed: the modal needs a
   `CHANGELOG.md` in the app's source root, and neither shipped static app has
   one, so both currently render a badge and no Release notes button.
   Do not confuse those per-app artefacts with `runtime/gateway.json` and
   `runtime/changelog.html`, which sit beside `apps/` rather than inside it.
   Those are muxxerr's own, written by `writeGatewayInfo` from `cfg.Dir` — the
   directory apps.json was loaded from — once per invocation and not per task
   (`main.go:223`). No `App` field addresses them, no `kind` reaches them, and
   `GatewayBuildPath`/`GatewayChangelogPath` (`config.go:413-419`) take no app
   argument, which is the design saying so. They belong in no table on this page.
4. **Gateway boot.** `checkArtifacts` requires a `dist/` for every app and a
   binary only for sync apps (`cmd/mux/main.go:231-238`). `gateway.New` builds
   one `http.FileServer` per static app, resolved once
   (`gateway.go:129-134`) — a rebuild that replaces `dist/` is picked up per
   request, but a *newly added* static app needs a restart.
5. **Runtime routing.** Public assets, session, ownership, instance row, guards
   and `TouchInstance` all run first and are all kind-blind. The switch is one
   statement at `gateway.go:275`; everything below it — `Ensure`, the port, the
   `X-Mux-*` headers, `SetXForwarded`, the API body limit, the 502 error
   handler, `FlushInterval`, `modifyResponse` — never happens for a static app.
6. **UI.** The chooser card reports a static app as permanently `Running`
   (`handlers.go:105`) because there is nothing to wake, and suppresses the
   three links that would be dead ends (`handlers.go:114-120`).

## Every place that branches on kind

> Since 0.3.0 there are two more, not in the table below: scheduled backups
> only target sync instances (`internal/backup/service.go`, `Targets`, which
> also skips a sync instance whose database does not exist yet), and the admin
> Backups card shows its form only when at least one sync app is configured
> (`internal/web/backups.go`, `backupsView`). Both follow the rule in the next
> section — a static app has no server-side database, so there is nothing to
> back up.

Twenty-two lines in eleven files, on twenty-one rows — row 20 names two. This
is the checklist: adding a kind means
working through every row and deciding what the new value does there. Nothing
enumerates these for you, and nothing fails if you miss one — a missed row
produces a wrong answer, not an error.

| # | Stage | file:line | What it decides |
|---|---|---|---|
| 1 | config | `internal/config/config.go:241-243` | empty `kind` becomes `sync` |
| 2 | config | `internal/config/config.go:250` | the sync-only defaults block: `backend_dir`, `health_path`, `db_file`, `api_prefixes` |
| 3 | config | `internal/config/config.go:293-295` | the value is legal at all |
| 4 | build | `cmd/muxbuild/main.go:126` | `wantBackend` — whether `go build` runs |
| 5 | build | `cmd/muxbuild/main.go:132-134` | a missing frontend is fatal rather than a warning |
| 6 | build | `cmd/muxbuild/main.go:632` | the `KIND` column of the summary table — a read, not a branch, and the only place the value is shown to a human |
| 7 | boot | `cmd/mux/main.go:191` | which instances go into the always-on start list |
| 8 | boot | `cmd/mux/main.go:234-238` | whether a compiled binary is required to start the gateway |
| 9 | boot | `internal/gateway/gateway.go:131-133` | the `name → http.FileServer` map |
| 10 | serve | `internal/gateway/gateway.go:275-278` | **the short circuit.** Everything below this line is sync-only |
| 11 | serve | `internal/supervisor/supervisor.go:225` | `Ensure` refuses with `ErrNotSupervised` |
| 12 | serve | `internal/supervisor/supervisor.go:370` | `StartAlwaysOn` skips the pair |
| 13 | UI | `internal/web/handlers.go:105` | `Running` is true for a static app with no process |
| 14 | UI | `internal/web/handlers.go:114-120` | logs / explore / export links, and `Size` reading `no database` |
| 15 | UI | `internal/web/handlers.go:220-223` | `HandleExportOwn` 404s with a true sentence |
| 16 | UI | `internal/web/admin.go:95-97` | the admin instance list's export link |
| 17 | UI | `internal/web/admin.go:372-375` | `HandleAdminExport` 404s |
| 18 | UI | `internal/web/logs.go:165-169` | the log page 404s, *before* the user and instance lookups |
| 19 | UI | `internal/web/sqlconsole.go:239-241` | `resolveConsoleTarget` refuses the target |
| 20 | UI | `internal/web/tools.go:70` and `:93` | the SQLite viewer's own and admin snapshot lists |
| 21 | UI | `internal/web/instanceinfo.go:41-42` | database sizing returns 0 without stat'ing anything |

Two rows deserve a note.

**Row 11 is unreachable today, from either caller.** `gateway.go:275` returns
before `Ensure` is reached, and `StartAlwaysOn` filters at `:370` before its own
`Ensure` call at `:379`, so `supervisor.go:225` fires only in tests. It is
defence in depth, and it is the right kind — but note *why* it is currently
dead: `gateway.go:275` diverts `KindStatic` **specifically**. A third kind falls
straight past it into `Ensure` at `gateway.go:284`, and row 11 becomes the live
HTTP path, surfacing as `ErrNotSupervised` in the log and a 503 reading "Could
not start <Title>. Check the gateway logs." That is the correct failure
direction, and it is the first thing a new kind will hit.

**Row 18's ordering is deliberate.** `logs.go:165` runs before
`UserByName`/`HasInstance`, so refusing costs a struct-field comparison rather
than two database round trips. (`cfg.App` is a linear scan over the app slice,
`config.go:341-348`, and it has already happened at `logs.go:160` regardless of
kind.)

## What kind is coupled to that it should not be

**The build shape is decided by `package.json`, not by kind.**
`buildFrontend` branches on one `fileExists` call (`main.go:342-344`). These
two axes are completely orthogonal:

| | `package.json` present | no `package.json` |
|---|---|---|
| `kind: "sync"` | Astro path | `copyFrontend` |
| `kind: "static"` | Astro path — **both shipped static apps** | `copyFrontend` |

So "static" and "copied verbatim" are not the same thing, and neither shipped
static app exercises `copyFrontend` at all (`apps.json:71-88`; both have a
`package.json` at `frontend_dir: "."`). If a `framework` key is ever added,
`main.go:342` is the seam it belongs on — it is already the place that decides
how to build, and it decides it without consulting `kind`. Putting build
strategy into `kind` instead would conflate "does this get a process" with "how
is the frontend produced", which are independent questions that this line
already answers separately.

The two shapes are not equally verified, and that asymmetry is also not a kind
thing:

- Astro path: `hasIndex` is fatal (`main.go:380-384`) and a zero placeholder
  count is fatal (`main.go:386-396`).
- `copyFrontend`: neither check runs (`main.go:684-689`). The placeholder
  omission is deliberate and documented at `main.go:669-672` — a hand-written
  app can legitimately use relative URLs. The missing `hasIndex` check is not
  argued anywhere, and its consequence is concrete: `http.FileServer` renders a
  browsable directory listing for `/`, `text/html`, which the recorder then
  buffers, rewrites and serves as a 200.

Three more couplings worth knowing before you touch any of this:

- **`findToolchain` demands Node from `wantFrontend`, not from
  `package.json`** (`main.go:498-500`, `:514-521`). A hand-written HTML app
  that will take the `copyFrontend` path and shell out to nothing still refuses
  to build on a machine without npm, with a message about building frontends.
- **`DBFile` and `HealthPath` are each defaulted twice, in two packages.**
  `config.go:257-259` and `supervisor.go:738-741` both turn an empty `DBFile`
  into `<name>.db`; `config.go:254-256` and `supervisor.go:984-993` both turn an
  empty `HealthPath` into `/healthz`. Change the config default and the
  supervisor's copy disagrees without any test noticing.
- **`BackendSrc(static)` equals `SourceDir(static)`** (`config.go:368-370`),
  because `filepath.Join` drops empty elements. It is harmless only because the
  existence check at `main.go:138-140` sits behind `wantBackend`. Take it out
  from behind the flag and it does not start compiling — `buildBackend` is
  gated separately at `main.go:276` — it starts *silently passing*, because the
  repository root does exist. A check that cannot fail is worse than no check.

## Code that assumes a kind without saying so

The *code* never mentions `kind`. It depends on a field that `applyDefaults`
fills in for sync apps only, which makes these the places a new kind breaks
silently. Three of them now carry a doc comment saying so — noted per row,
because a comment is not a guard: it tells the next reader, it does not stop
the call.

| file:line | Hidden assumption | What happens for `static` |
|---|---|---|
| `internal/gateway/export.go:50` | `app.DBFile` is non-empty | `src` becomes the instance *directory*, which for a static app was never created — `os.Stat` fails and the caller sees `404 "the app has never been opened"`, a plausible-sounding lie. Both callers guard first (`handlers.go:220`, `admin.go:372`), and `ExportDB`'s own doc comment now names refusing a non-sync app as the caller's second job, with both failure modes spelled out |
| `internal/web/sqlconsole.go:190` | `app.DBFile` is non-empty | the same join, then `sql.Open` read-write with WAL against a directory. Guarded upstream at `sqlconsole.go:239` |
| `internal/web/instanceinfo.go:44` | `app.DBFile` is non-empty | the same join for `os.Stat`. Guarded at `:41`, and belt-and-braces: the condition tests both `Kind` and `DBFile` |
| `internal/supervisor/logbuf.go:97` | there is a child writing log lines | returns `nil` forever. Only `logs.go:165` stops a static app reaching a permanently empty page |
| `internal/supervisor/supervisor.go:278` (`Get`) | there is a process to find | always `(nil, false)` — which is exactly why `handlers.go:105` has to OR in `KindStatic`. Any future caller of `Get` that forgets that OR reports a static app as down |
| `internal/supervisor/supervisor.go:299` (`Stop`) | there is a process to stop | returns `nil` silently. Called for static apps at `handlers.go:197` and reachable through the admin stop handler; the audit line records a stop that never happened |
| `internal/gateway/rewrite.go:306-341` | `rc.isAPI` is irrelevant here | rewrites every rewritable body, JSON included — not latent, and not static-only: `ServePublicAsset` (`public.go:71-116`) routes both kinds through the same recorder. The `rewriteRecorder` doc comment now states the asymmetry with `modifyResponse` outright, and that it is load-bearing rather than an oversight |
| `internal/gateway/rewrite.go:278` | `DistDir` has a root `index.html` | the `http.FileServer` built at `gateway.go:132` renders a directory listing, which is `text/html`, so it is buffered, rewritten and served as a 200 |
| `internal/web/handlers.go:199` | removal leaves data on the server | the flash says "Your data is still on the server — add the app again to get it back." For a static app there is no server-side data, and the browser storage the user cares about is untouched by removal. It is the most misleading string left in the UI |
| `internal/config/config.go:129-136` | `BackupPath` does something | read by nothing, for either kind. No longer hidden: the field comment now says exports are taken here with `VACUUM INTO` because an app's own `/backup` can serve a spliced body, and that the field survives only because `DisallowUnknownFields` would reject the apps.json entries that declare it |

## Authoring a new kind

In order. Steps 1 and 2 are the ones that decide whether the rest is worth
doing.

**1. Answer the process question first.** `kind` means "does this get a child
process". If your new value's answer is the same as an existing kind's, you
probably want a different field — see the `framework` discussion above, and the
worked example below, where the honest conclusion is that no new kind is
needed.

**2. Write down which of the four sync-only defaults apply.** The block at
`config.go:250` is `if a.Kind == KindSync`, so a third kind falls straight
through it and gets `BackendDir == ""`, `HealthPath == ""`, `DBFile == ""` and
`APIPrefixes == nil`. Decide deliberately, because each empty value has a
downstream cost: an empty `DBFile` makes every `filepath.Join(InstanceDir(...),
DBFile)` resolve to a directory, an empty `APIPrefixes` makes `isAPIPath`
always false, and an empty `BackendDir` makes `BackendSrc` equal `SourceDir`.

**3. `internal/config/config.go:28-29`** — add the constant next to the other
two. Update the doc comment at `:21-22` and the `App.Kind` comment at `:100`,
both of which currently say there are two.

**4. `internal/config/config.go:239-267`** — `applyDefaults`. Either add a
block beside the `KindSync` one, or hoist the shared defaults out of it. Do not
add a fourth copy of the `DBFile` or `HealthPath` default; there are already
three and two respectively, and the supervisor's copies (`supervisor.go:738-741`
and `:984-993`) will disagree with yours.

**5. `internal/config/config.go:273-324`** — `Validate`. Two things:

- Extend the enum at `:293-295`. Nothing else in the codebase will tell you
  that a kind is unknown; `muxbuild` will simply plan it as "no backend, needs
  a frontend" and the gateway will fall through to the proxy path with no
  binary to proxy to.
- **Add the checks that do not exist today.** `Validate` is the only place that
  sees the whole app and the right place to say "`db_file` is meaningless for
  `kind: %q`". Adding a kind without adding those rejections triples the number
  of silently-inert field combinations.

**6. `cmd/muxbuild/main.go:123-142`** — planning. Set `wantBackend`
(`:126`) and decide whether a missing frontend is a warning or fatal
(`:128-137`). Note the fatal branch is gated on `!skipFrontend`: with
`-skip-frontend`, a kind whose frontend *is* the app produces a task with
nothing to do and prints `STATUS ok`.

**7. `cmd/mux/main.go:191` and `:234-238`** — always-on selection, and whether
a compiled binary is required at boot. Both currently ask `== KindSync`, and
`:231-233` requires a `dist/` for every app of every kind.

**8. `internal/supervisor/supervisor.go:225` and `:370`** — `Ensure` and
`StartAlwaysOn`. Both currently read `!= KindSync`, which means a new kind is
refused by default. That is the correct failure direction: refusing to
supervise something the supervisor does not understand beats spawning it.

**9. `internal/gateway/gateway.go:129-134` and `:272-275`** — the serving
decision. If the new kind serves from disk, add it to the `static` map. If it
proxies somewhere, it needs an `Ensure`-shaped source of a target URL, and the
whole of `rewrite.go`'s `modifyResponse` becomes relevant again.

**10. Suppress the right things in the UI.** For any kind with no server-side
database, all five of these:

| What | Where |
|---|---|
| the `Running`/`Sleeping` badge | `internal/web/handlers.go:105`; the template renders `Sleeping` when false (`templates/chooser.html:55-59`) |
| Logs, Explore database, Download data on the card, and the `Size` line | `internal/web/handlers.go:114-120` |
| the self-export endpoint | `internal/web/handlers.go:220-223` |
| the admin export link and endpoint | `internal/web/admin.go:95-97` and `:372-375`; the template falls back to `no database` (`templates/admin.html:119`) |
| the log page, the SQL console target, and both SQLite-viewer lists | `logs.go:165`, `sqlconsole.go:239`, `tools.go:70`, `tools.go:93`. Note `HandleLogs` has **two** routes into it — `/apps/{app}/logs` (`routes.go:56`) and `/admin/instances/{user}/{app}/logs` (`routes.go:75`) — and one guard covers both |

Suppressing the link is not enough on its own. **The router is completely
kind-blind, and it is not per-app.** `/apps/{app}/export`, `/apps/{app}/logs`
and `/tools/sqlite` are three `ServeMux` patterns registered once
(`routes.go:55`, `:56`, `:61`), with an `{app}` wildcard that is never matched
against `apps.json` at routing time; the admin twins
`/admin/instances/{user}/{app}/export`, `/logs` and `/stop` (`routes.go:73-75`)
work the same way. So every handler must refuse on its own, because the URL
exists for any string at all and is trivially guessable. `HandleAdminStopInstance`
(`admin.go:341-356`) is the one that still does not: it has no kind guard, calls
`sup.Stop` (a no-op for an app with no instance) and then writes an
`instance.stop` audit line for a stop that never happened.

**11. Tests.** The bar is low and the gaps are known:

- `internal/config` has no test file. Adding a kind is the moment to write one:
  the empty-kind default, the sync-only block, the new kind's defaults, and the
  `Validate` enum.
- `internal/supervisor/supervisor_test.go:350` is the only Go test in the repo
  that constructs a non-sync app. Add the equivalent for the new kind.
- `internal/web/chooser_test.go:67` renders a two-card view and asserts the
  static card carries none of `/apps/<app>/logs`, `app=<app>` or
  `/apps/<app>/export` while keeping its Remove form. Extend it — a third card
  is three lines — but know what it pins: it hand-builds `installedApp` view
  structs and executes the template, so it covers `chooser.html`, not the kind
  branch in `handlers.go:114` that decides what goes into them.
- `test/api.sh:107-121` is the only end-to-end coverage of `serveStatic`, the
  `KindStatic` short circuit, and the static map. `internal/gateway` has one
  test file and it covers `public.go` only.

**12. Failure modes to check before you call it done.** Two directions, and
they fail differently:

- *New kind reaching sync-only code.* Hit `/apps/<app>/export`,
  `/apps/<app>/logs`, `/tools/sqlite?app=<app>`,
  `/admin/instances/<user>/<app>/export`, `/admin/instances/<user>/<app>/logs`
  and `POST /admin/instances/<user>/<app>/stop` by hand. Each must produce a
  true sentence, not a 500 and not a 404 that describes a database that could
  exist. The last one is the outstanding case: `HandleAdminStopInstance`
  (`admin.go:341-356`) has no kind guard and writes an `instance.stop` audit
  line whether or not anything stopped.
  The two export guards were added for exactly this: without them,
  `export.go:50` joins against an empty `DBFile` and answers either "the app has
  never been opened" or a raw SQLite error from vacuuming a directory.
- *Sync-only code reaching the new kind.* Start the gateway with the new kind
  configured but not built, and with it built. `checkArtifacts` requires a
  `dist/` unconditionally (`cmd/mux/main.go:231-233`); a kind with no frontend
  cannot start the gateway today.

**13. Documentation.** `apps.json` has no comments by design, so the annotated
block in [adding-an-app.md](adding-an-app.md) is the schema reference. A kind
that is not in it does not exist as far as anyone reading is concerned.

## A worked example: an `api` kind

The most plausible third kind the code suggests is a backend with no frontend —
a sync app that serves only its API. The code already half-supports it, because
a sync app with no frontend directory is explicitly legitimate: `main.go:128-137`
warns and carries on, with the comment naming "an API-only service" as the
reason.

**What already works, with no changes at all:**

- Config. `kind: "sync"` with no `frontend_dir` on disk parses, defaults and
  validates. Nothing in `Validate` requires a frontend.
- Build. `wantFrontend` is false (`main.go:127`), the warning is logged
  (`main.go:135-136`), `buildBackend` runs, and `writeBuildInfo` /
  `writeChangelog` still produce the badge and the release-notes modal
  (`main.go:288-289`). `findToolchain` does not demand npm, because `needNode`
  comes from `wantFrontend` (`main.go:498-500`).
- Runtime. Supervision, health polling, idle stop, API prefixes, guards,
  export, logs and the SQL console all work unchanged, because they key off
  `sync` and this *is* sync.

**What does not work:**

- `checkArtifacts` stats `DistDir` for every app regardless of kind and refuses
  to start the gateway: `%s: no built frontend at %s`
  (`cmd/mux/main.go:231-233`). An API-only app that `muxbuild` builds happily
  stops `mux` from booting. This is the one hard blocker and it is three lines.
- `STATIC_DIR` still points at a `DistDir` that does not exist
  (`supervisor.go:923`). What that means is the child's business — the
  supervisor does not check, and the reserved-env rule (`supervisor.go:901`)
  means config cannot redirect it.
- The chooser card still links `/<user>/<app>/` (`handlers.go:99`) and there is
  no icon to find, because `FindIcon` reads `DistDir`. Opening the card proxies
  `/` to a child with no static files.

**The honest conclusion: this does not need a kind.** Everything an `api` kind
would buy is already true except the artifact check, and the fix for that is to
make `checkArtifacts` require a `dist/` only when the app is expected to have
one — which is a question about the frontend, not about the process. Adding a
kind to express it would put a frontend fact into the field that means
"process", and would then have to be threaded through all twenty-one rows of
the checklist above, most of which would answer "same as sync".

A `proxy` kind — an already-running upstream the gateway fronts — is the value
that would genuinely justify the word. It is also much more work, and for a
reason that is structural rather than tedious: `Ensure` returns an `*Instance`
whose `URL()` comes from a port the supervisor allocated for a process it
spawned, and the crash damping, health polling and idle stop all hang off that
process. A proxy kind needs an `Instance`-shaped thing with no `proc` behind it,
which means either a second implementation of `Ensure` or making the process
optional throughout the supervisor. It also reopens the question `guard.go`
exists to answer: forwarding to a host the operator names in config is exactly
the SSRF shape the gateway currently blocks apps from performing.

## When it does not work

| Symptom | Likely cause |
|---|---|
| `app "x" is static but has no frontend at …/frontend` | `frontend_dir` still at its default. A repo that *is* the Astro project needs `"."` (`main.go:132-134`; both shipped static apps, `apps.json:71-88`) |
| A static app builds with `STATUS ok`, `BINARY skipped`, `DIST FILES skipped`, and nothing was produced | `-skip-frontend`. The static hard error is gated on `!skipFrontend` (`main.go:128`), so the task has neither step to run and `build()` falls through to the metadata writers (`main.go:276-289`) |
| Gateway refuses to start: `no built frontend at …` for an app that has no frontend | `checkArtifacts` requires a `dist/` for every app of every kind (`cmd/mux/main.go:231-233`) |
| A static app's landing page is a file listing | its `dist/` has no root `index.html`. `copyFrontend` does not assert one (`main.go:684-689`, unlike `:380-384`), and `inspectDist` accepts an `index.html` at any depth (`main.go:455`). `http.FileServer` then renders a directory index, which is `text/html`, so it is buffered, rewritten and returned as a 200 |
| `npm/npx — needed to build the frontends` for an app of hand-written HTML | `findToolchain` derives the Node requirement from `wantFrontend`, not from `package.json` (`main.go:498-500`, `:514-521`) |
| A static app's JSON comes back with the sentinel substituted | `api_prefixes` set on a static app. `rewriteRecorder` never consults `rc.isAPI` (`rewrite.go:306-341`) |
| `That app has no built frontend.` from a static app | a miss in the `g.static` map (`rewrite.go:262-265`). Effectively unreachable — the map is built from the same `cfg.Apps` that resolved the request (`gateway.go:129-134`) — so seeing it means the running gateway is not on the config you are reading |
| A static app's card always says `Running` | `handlers.go:105`, deliberately: there is no process to be asleep, and `Sleeping` on a card that opens instantly is a lie the template would otherwise tell (`templates/chooser.html:55-59`) |
| `<Title> keeps everything in your browser — there is no database on the server to download.` | `handlers.go:220-223`, working as intended. The route exists for every app because the router is kind-blind: `/apps/{app}/export` is one pattern registered once (`routes.go:55`) |
| Startup error naming a field | `DisallowUnknownFields` (`config.go:211`) — a mistyped key. **Not** a sync-only key on a static app; those are accepted silently |

For what happens either side of this switch, see the sentinel-rewrite and
request-lifecycle sections of [architecture.md](architecture.md); for the
configuration itself, [adding-an-app.md](adding-an-app.md).
