# Refactoring for simplicity: five worth doing

**Status:** plan, not shipped. Nothing described here has been changed in the
code.

This is a **plan**, not an audit. [security.md](security.md) and
[performance.md](performance.md) list things that are wrong; this lists places
where the code says the same thing twice, and what it would cost to say it once.
The bar for inclusion was deliberately high: a duplication is only listed if it
has already caused a divergence, or if the divergence it invites has a named
failure mode. "It reads a bit repetitively" did not qualify, and the
[section at the end](#what-is-deliberately-not-proposed) says which candidates
were rejected and why — including three that looked obvious.

Five items. One of them (R1) is also a live correctness bug, found by comparing
the two copies.

## Ranked

Ordered by value against risk, not by size.

| # | What | Cost today | Blast radius | Risk |
|---|---|---|---|---|
| [R1](#r1) | The response-finalising tail exists twice, and has already diverged | A `Range:` request for a public asset can return a 206 whose headers describe a body the recorder then changed — gzipping it outright, and mis-describing it too if the asset carries the sentinel | one file, `internal/gateway/rewrite.go` | Low — one helper, two callers, plus a two-line request fix |
| [R2](#r2) | Four handlers repeat resolve / guard / check; a fifth forgot it | `POST /admin/instances/<anyone>/<anything>/stop` writes an `instance.stop` audit line for a stop that never happened | `internal/web`, five handlers | Low — the helper resolves, it does not respond |
| [R3](#r3) | `DBFile` and `HealthPath` are each defaulted in two packages | Nothing yet. The supervisor's copies are unreachable in production and pinned by no test, so they are free to drift | `internal/config`, `internal/supervisor` | Medium — removes a fallback that tests currently rely on being unnecessary |
| [R4](#r4) | `Kind == KindSync` is asked fourteen times for two different questions | A third kind gets the wrong answer at a subset of the sites and nothing fails | ten files, mechanical | Low, but the churn is real and the payoff is naming, not brevity |
| [R5](#r5) | Two symbols that are written or defined and never read | None. Housekeeping | two files, ~15 lines | None |

---

## R1 — The rewrite path finalises a response in two places {#r1}

### What the duplication actually is

There are two ways a body reaches a client with the sentinel substituted, and
the substitution itself is **already shared** — both call `rewriteBody`
([rewrite.go:122-130](../../internal/gateway/rewrite.go)). What is duplicated is
everything that happens *after* it:

| Step | Proxy path — `setBody` ([rewrite.go:135-154](../../internal/gateway/rewrite.go)) | Disk path — `rewriteRecorder` |
|---|---|---|
| drop `Content-Encoding` | `:136` | `:362` sets it, never deletes a stale one |
| drop `Etag` | `:138` | `:321` (in `WriteHeader`) |
| drop `Content-Range` | `:139` | **nowhere** |
| drop `Accept-Ranges` | `:140` | `:322` |
| gzip when `acceptsGzip && len(body) > 1024` | `:142-150` | `:357-365` — same threshold, same `Vary`, written out again |
| set `Content-Length` | `:153` | `:366` |

Six steps, two implementations, one of which is missing a row.

### What it costs

`serveStatic` strips `Range` and `If-Range` from the sub-request it hands to the
file server, and the comment above it states exactly why:

> "A byte range is measured against the file on disk, which is not the body we
> are about to send" ([rewrite.go:272-277](../../internal/gateway/rewrite.go))

**`ServePublicAsset` does not do that.** It passes the original request straight
into `http.ServeContent` ([public.go:113](../../internal/gateway/public.go)),
through the same recorder ([public.go:103](../../internal/gateway/public.go)).
So for a request carrying `Range: bytes=0-99` against
`/alice/readerr/manifest.webmanifest`:

1. `ServeContent` computes a `Content-Range` from the file on disk and calls
   `WriteHeader(206)`.
2. The recorder's `pass` is false — 206 is not 304 and
   `application/manifest+json` is rewritable
   ([rewrite.go:313](../../internal/gateway/rewrite.go)) — so the partial body
   is buffered.
3. `finish` substitutes `/__MUX__` (8 bytes) with `/alice/readerr` (14 bytes),
   sets a new `Content-Length`, and emits the 206 with the original
   `Content-Range` still attached.

The client is handed a partial response whose declared byte range, declared
length and actual bytes disagree.

**Be precise about how much of this is live today.** The substitution half is
not: none of the four shipped manifests contains the sentinel — every one uses a
relative `start_url` (`"."` or `"./"`), which is exactly what
[public.go:100-102](../../internal/gateway/public.go) says it expects — so
`ReplaceAll` currently changes nothing and the length stays honest. The half
that *is* live needs no sentinel at all: `finish` re-compresses on
`acceptsGzip && len(body) > 1024`
([rewrite.go:357-365](../../internal/gateway/rewrite.go)) without ever asking
whether the response is a 206, so a large enough public asset requested with
both `Range` and `Accept-Encoding: gzip` is gzipped *after* `ServeContent` set a
`Content-Range` describing plain bytes. Today the allowlist holds only small
files, which is a property of the list rather than of the code.

This path is reachable **without a session** — that is the entire point of
`public.go` — and no test exercises it: `internal/gateway` has one test file,
covering `IsPublicAsset` and `publicContentType` only
([public_test.go](../../internal/gateway/public_test.go)), and `test/api.sh`
fetches the manifest without a `Range` header.

Whether a browser has ever sent that request is not the point. The mitigation
for this exact hazard was written down at one of the two call sites and not the
other, which is what a second copy of a rule reliably produces.

### The proposed shape

Two changes, and they are separable:

**The fix**, which is two lines mirroring `serveStatic`, in `ServePublicAsset`
before `http.ServeContent`:

```go
// The rewrite changes the body's length, so a range measured against the
// file on disk cannot describe what we are about to send. Same reasoning as
// serveStatic; the manifest is small enough that ranges buy nothing.
r = r.Clone(r.Context())
r.Header.Del("Range")
r.Header.Del("If-Range")
```

**The simplification**, which is why the fix was needed: one finaliser both
paths call.

```go
// finaliseBody drops the headers that described the pre-rewrite bytes,
// compresses if the original client asked for it, and declares the length of
// what is actually being sent. Both the proxy path and the disk path end here,
// so the rule about which validators survive a rewrite is stated once.
func finaliseBody(h http.Header, body []byte, acceptsGzip bool) []byte
```

`setBody` becomes the call plus `res.Body` / `res.ContentLength`;
`rewriteRecorder.finish` becomes the call plus `WriteHeader` and the HEAD check.
The early deletions in `WriteHeader`
([rewrite.go:320-322](../../internal/gateway/rewrite.go)) stay — they also cover
the overflow path at `:348-354`, where `finish` returns before any of this.

### What could go wrong

- **The two callers touch headers at different times.** `modifyResponse` mutates
  `res.Header` before the proxy writes anything; the recorder must have every
  header right before its deferred `WriteHeader`. A helper taking an
  `http.Header` works for both. A helper taking an `*http.Response` does not, and
  is the shape to avoid.
- **`finish()` is called by hand at both sites** ([rewrite.go:279](../../internal/gateway/rewrite.go),
  [public.go:114](../../internal/gateway/public.go)). A third caller that forgets
  it writes nothing at all. That hazard exists today and this change does not
  remove it; if it is worth removing, the shape is a
  `serveThroughRecorder(w, r, rc, func(http.ResponseWriter))` wrapper that owns
  the construct-serve-finish sequence. Listed as optional because it is a second
  abstraction to justify, not a consequence of the first.
- **Do not "fix" this by making the recorder strip `Content-Range` and downgrade
  206 to 200.** The buffered body really is partial; a 200 carrying it would be a
  worse lie than the 206. Refusing the range at the request edge is the only
  answer that leaves the response honest.

### How it would be verified

`internal/gateway` needs its first test of the rewrite path either way:

| Test | Asserts |
|---|---|
| `TestPublicAssetIgnoresRange` | `GET` a manifest containing the sentinel with `Range: bytes=0-9` returns 200, the full rewritten body, and no `Content-Range` |
| `TestFinaliseBodySetsLengthOfWhatItSends` | for each of `acceptsGzip` true/false and body above/below 1024, `Content-Length` equals `len(returned)` and stale `Etag`/`Content-Range` are gone |
| `test/api.sh` | one line beside the existing PWA loop: a ranged manifest fetch whose status is 200 |

---

## R2 — Four handlers repeat the same preamble, and the fifth forgot it {#r2}

### What the duplication actually is

Four places answer the same four questions in the same order — which app, does
that kind have the thing being asked for, which user, has that user provisioned
it:

| Handler | file:line | Owner comes from | Kind guard | Instance check |
|---|---|---|---|---|
| `HandleExportOwn` | [handlers.go:205-231](../../internal/web/handlers.go) | the session | `:220-223` | `:224-228` |
| `HandleLogs` | [logs.go:144-186](../../internal/web/logs.go) | `{user}` if present, else the session; admin-gated | `:165-169` | `:171-180` |
| `HandleAdminExport` | [admin.go:359-391](../../internal/web/admin.go) | `{user}`, admin-only | `:372-375` | `:376-385` |
| `resolveConsoleTarget` | [sqlconsole.go:226-251](../../internal/web/sqlconsole.go) | `"user/app"` in a form field, admin-only | `:239-241` | `:242-249` |
| **`HandleAdminStopInstance`** | [admin.go:341-356](../../internal/web/admin.go) | `{user}` | **none** | **none** |

### What it costs

The fifth row. `HandleAdminStopInstance` takes `{user}` and `{app}` as raw path
values ([admin.go:349](../../internal/web/admin.go)), never looks the app up,
and calls `sup.Stop`, which returns `nil` for a pair that is not in the table —
correctly, because "already gone" is the desired end state
([supervisor.go:296-309](../../internal/supervisor/supervisor.go)). It then
writes an `instance.stop` audit line and flashes `Stopped <user>/<app>.`

So `POST /admin/instances/nobody/notanapp/stop` succeeds, and the audit log —
the one artefact an operator is meant to be able to trust about who did what to
whose data — records a stop of an instance that has never existed. The same
request against a real static app records stopping a process that cannot exist,
which is the case [the-kinds-system.md](../dev/the-kinds-system.md) already names
as outstanding.

This is not an argument that a helper would have prevented it — nothing forces a
handler to call anything. It is an argument that **the preamble is currently
invisible**: four hand-written copies with four different error strings do not
read as a pattern, so its absence in a fifth handler does not read as an
omission. A named function makes the omission visible in review, and the router
guarantees the omission matters — `/apps/{app}/export`, `/apps/{app}/logs` and
the three `/admin/instances/{user}/{app}/…` patterns are registered once with
wildcards never checked against `apps.json`
([routes.go:53-56](../../internal/web/routes.go), `:73-75`), so every handler is
reachable for any string at all.

### The proposed shape

One resolver that answers the questions and **does not render anything**:

```go
// resolveInstance answers the four questions every per-instance handler asks,
// in the order that makes the cheapest refusal first: the kind check is a
// struct-field comparison and runs before two database round trips (the
// ordering logs.go:165 already uses deliberately).
//
// It returns typed errors rather than messages. Every caller phrases its own
// refusal — "there is no database on the server to download" and "has no
// backend, so there is nothing for it to log" are both true and neither is
// interchangeable — and one caller renders the error inside a page rather than
// through s.fail, so a helper that wrote the response would break it.
func (s *Server) resolveInstance(ctx context.Context, owner *store.User, appName string, need instanceNeed) (*config.App, error)
```

with sentinels `errNoSuchApp`, `errNoDatabase`, `errNoBackend`, `errNoSuchUser`,
`errNotProvisioned`. `need` is `needsDatabase` or `needsBackend` — the two
questions from [R4](#r4); until a third kind exists they are the same test, and
naming them separately is what keeps that fact deliberate rather than accidental.

It takes the resolved `*store.User`, not a username, for a reason that is easy
to get backwards: `HandleExportOwn` already has the session user and calls
`HasInstance` with `u.ID` directly ([handlers.go:224](../../internal/web/handlers.go)).
A helper taking `owner string` would force a `UserByName` round trip on the one
caller that never needed one — adding a query to a change whose stated purpose
is removing them.

Ownership resolution stays in the callers. It genuinely differs — session,
`{user}` with an admin fallback, `{user}` admin-only, `"user/app"` admin-only —
and folding four authorisation shapes into one parameter is how a helper becomes
the thing nobody dares change.

`HandleAdminStopInstance` then calls it with `needsBackend` and gets its missing
guard as a side effect rather than as a separate fix.

### What could go wrong

- **Flattening the error surface.** `resolveConsoleTarget` returns errors that
  are rendered into the console page ([sqlconsole.go:175-180](../../internal/web/sqlconsole.go));
  the other three call `s.fail`. If the helper renders, the console page loses
  its inline error and starts throwing the user out to a full error page
  mid-session. This is the single constraint that decides the signature.
- **Losing the specific sentences.** Four refusal messages are deliberately
  different, and nothing pins them: `test/api.sh` asserts the status codes of
  the three static-app refusals (`:116-118`) and matches one string, `no
  database`, which comes from the card's `Size` field
  ([handlers.go:119](../../internal/web/handlers.go)) rather than from any
  refusal. So the sentences are unprotected, which is an argument for typed
  errors that keep them in the callers — and for asserting one of them while
  doing it.
- **Ordering.** `logs.go:165` runs the kind check before `UserByName`/
  `HasInstance` on purpose — the comparison is free and the lookups are not. The
  helper must preserve that order, or the cheap refusal starts costing two
  queries.

### How it would be verified

`internal/web` already has `logs_test.go`, `sqlconsole_test.go`,
`chooser_test.go` and `routes_test.go`. The change is proved by a single table
test run across all five endpoints:

| Case | Expected |
|---|---|
| unknown app name | 404, one sentence, no audit row |
| static app | 404 naming the app and what it does not have |
| provisioned to nobody | 404, no audit row |
| **`POST …/stop` on any of the above** | 404 and **no `instance.stop` row** — this is the assertion that fails today |

`test/api.sh`'s static-app section already asserts the export and logs
refusals; the stop route belongs beside them.

---

## R3 — `DBFile` and `HealthPath` are each defaulted in two packages {#r3}

### What the duplication actually is

Two fields, two packages, four sites:

| Field | Config | Supervisor |
|---|---|---|
| `DBFile` → `<name>.db` | [config.go:257-259](../../internal/config/config.go) | [supervisor.go:738-741](../../internal/supervisor/supervisor.go), inside `newInstance` |
| `HealthPath` → `/healthz` | [config.go:254-256](../../internal/config/config.go) | [supervisor.go:984-993](../../internal/supervisor/supervisor.go), inside `healthPath` |

[the-kinds-system.md](../dev/the-kinds-system.md) names this already. It is
listed here because it has a shape worth fixing rather than only recording.

### What it costs

Nothing yet, and that is the problem. Both config defaults sit inside the
`if a.Kind == KindSync` block ([config.go:250](../../internal/config/config.go)),
and `Ensure` refuses anything that is not `KindSync`
([supervisor.go:225](../../internal/supervisor/supervisor.go)), so **every value
that reaches `newInstance` in production has already been defaulted by config.**
The supervisor's copies never fire.

Nor are they pinned. Of the eleven `config.App` literals in
`supervisor_test.go`, the two that reach a spawn set both fields explicitly
(`:47-48`, `:676`); the rest — `:97`, `:123`, the six idle-timeout table rows at
`:245-250`, and the static app at `:352` — set neither, and none of them reaches
`newInstance` or `waitReady`. So no test exercises either fallback.
That is two lines of unreachable, untested policy that read as though they are
the policy — and if the config default ever changes, they become the
disagreement. The direction of the disagreement is the bad one:
`internal/gateway/export.go:50`, `internal/web/instanceinfo.go:44` and
`internal/web/sqlconsole.go:190` all join against `app.DBFile` **raw**, with no
fallback of their own. So a supervisor that invented `<name>.db` while config
said something else would have the child writing one file and the export, the
size on the dashboard and the SQL console all looking at another.

`healthPath` also does a second, genuinely non-duplicated job: it prepends a
missing leading slash (`:989-991`). That repair is only needed because
`Validate` does not check the field. It checks a leading slash for
`base_placeholder` ([config.go:303-305](../../internal/config/config.go)) and
for every `api_prefix` (`:306-310`) and says nothing about `health_path`, so
`"health_path": "healthz"` loads clean and is quietly repaired at spawn time —
a layering inversion, since the whole point of `Validate` is that a config typo
is a startup error naming the field.

### The proposed shape

1. **Delete both supervisor fallbacks.** `newInstance` uses `app.DBFile`;
   `waitReady` ([supervisor.go:506](../../internal/supervisor/supervisor.go))
   uses `inst.App.HealthPath`.
2. **Move the slash repair to `Validate`**, as a rejection rather than a repair,
   in the style of the two checks already beside it:
   `app %q: health_path must start with /`.
3. **Make both preconditions loud.** `Ensure` already refuses a non-sync app;
   extend that guard to an empty `DBFile` **and an empty `HealthPath`**, with a
   message naming the field. Both halves are needed and only the first is
   obvious: without its fallback an empty `DBFile` makes
   `filepath.Join(dir, "")` resolve to the *directory* — exactly the failure
   `export.go`'s doc comment (`:41-48`) calls a "plausible-sounding lie" — while
   an empty `HealthPath` fails *quietly*, because `waitReady`
   ([supervisor.go:506](../../internal/supervisor/supervisor.go)) builds
   `"http://127.0.0.1:" + port + ""` and Go turns an empty request path into
   `/`. The instance would then be declared ready by whatever the app serves at
   its root, which for these apps is `index.html`: a health check that passes
   without checking health. Deleting a fallback is only safe if what replaces it
   is louder than what it removed.

### What could go wrong

- **This removes a safety net that hand-built `config.App` values rely on.**
  Every supervisor test builds one by hand, and so would any future caller that
  does not go through `config.Load`. Step 3 is not optional; it is what converts
  the removed fallback from a silent wrong path into a named error.
- **`internal/config` has no test file at all.** The defaulting table is the
  most load-bearing behaviour in the system and nothing pins it, which means
  this change is currently unfalsifiable. Writing that test is the first commit,
  not the last.
- **A config written for an older binary.** None: this narrows what the
  *supervisor* accepts, not what `apps.json` may contain — except for
  `health_path` without a leading slash, which becomes a startup error where it
  used to be repaired. That is one line in the changelog and the correct
  direction, but it is a behaviour change and should not be smuggled in as
  cleanup.

### How it would be verified

| Test | Asserts |
|---|---|
| new `internal/config/config_test.go` | empty kind → `sync`; the sync-only block fills `backend_dir`, `health_path`, `db_file`, `api_prefixes`; a static app gets none of them; `health_path: "healthz"` is a load error naming the field; the shipped `apps.json` still loads |
| `internal/supervisor` | the existing tests with `DBFile`/`HealthPath` removed from the literals — they must now fail loudly rather than pass by fallback |
| `test/api.sh` | unchanged and passing is the whole point: the defaults reaching the child are the same ones |

---

## R4 — One comparison, two questions {#r4}

### What the duplication actually is

`Kind` is compared in twenty-one places. Four of them mean `KindStatic`
positively — the file-server map ([gateway.go:131](../../internal/gateway/gateway.go)),
the serving short circuit (`:272`), the missing-frontend error
([muxbuild/main.go:132](../../cmd/muxbuild/main.go)) and the always-`Running`
badge ([handlers.go:105](../../internal/web/handlers.go)) — and those are fine
as they are, because "served from disk" is a positive statement about static,
not a negation of sync.

The other fourteen all read `== KindSync` or `!= KindSync` and are asking one of
**two different questions**:

| Question | Sites |
|---|---|
| *Is there a child process / a binary to build?* | `cmd/mux/main.go:191`, `:234`; `cmd/muxbuild/main.go:126`; `logs.go:165`; `supervisor.go:225`, `:370` |
| *Is there a server-side database?* | `admin.go:95`, `:372`; `instanceinfo.go:41`; `handlers.go:114`, `:220`; `sqlconsole.go:239`; `tools.go:70`, `:93` |

They coincide today because there are exactly two kinds and a sync app has both
properties. Nothing in the code records which question is being asked.
`handlers.go:114` is the honest illustration: one comparison gates the logs link
(a process question) and the explore/export links (a database question), and it
is right only by coincidence.

### What it costs

Nothing today, and the cost is entirely about the next kind. Both worked
examples in [the-kinds-system.md](../dev/the-kinds-system.md) split the two
questions apart: an `api` kind has a process and a database but no frontend; a
`proxy` kind has a database-less upstream that is not a spawned child. At that
point fourteen identical-looking comparisons need fourteen individual decisions,
and — as the doc puts it — "a missed row produces a wrong answer, not an error".

Be honest about what this does not buy: `a.HasBackend()` is not shorter than
`a.Kind == config.KindSync`, and it does not make the sites easier to find —
`grep KindSync` is precisely how that document's twenty-one-row checklist was
built. The entire value is that each site records its own intent, so the
checklist becomes two greps that partition cleanly instead of one that does not.

### The proposed shape

Two predicates in `internal/config`, beside the constants they read, so the
grep target stays in the same file as the enum:

```go
// HasBackend reports whether this app has a child process for the supervisor to
// own: a compiled binary, a port, a health path, logs, an idle timer.
//
// HasInstanceDB reports whether it has a server-side database at
// InstanceDir/DBFile: an export, a size on the dashboard, a console target.
//
// Both are `Kind == KindSync` today, and they are two functions rather than one
// because they are two questions. A kind that proxies an upstream would answer
// false and true; the api kind in docs/dev/the-kinds-system.md would answer true
// and true. Anything that collapses them puts that decision back into a single
// comparison that cannot express it.
func (a *App) HasBackend() bool    { return a != nil && a.Kind == KindSync }
func (a *App) HasInstanceDB() bool { return a != nil && a.Kind == KindSync }
```

Fourteen call sites substituted, the four `KindStatic` sites untouched, and the
checklist table in `the-kinds-system.md` updated so its rows name the predicate
each site uses.

`handlers.go:114` splits into two conditions that happen to be equal — which is
the change's whole content, written down.

### What could go wrong

- **Two functions with identical bodies invite someone to merge them.** The doc
  comment has to carry the reason, and it has to be on the functions rather than
  in a design document, or the merge happens in a tidying pass eighteen months
  from now.
- **The churn is real and the payoff is deferred.** If a third kind is not
  actually coming, this is fourteen files edited for a naming improvement. That
  is a legitimate reason to skip it, and it is ranked fourth for exactly that
  reason.
- **It must not become three predicates.** "Served from disk" is already
  expressed positively at the four `KindStatic` sites and does not need one.

### How it would be verified

Pure substitution: `go build ./...` and `go test ./...` are the test — but be
clear that the safety net is thinner than it looks. `chooser_test.go` hand-builds
`installedApp` view structs and executes the template
([chooser_test.go:79-81](../../internal/web/chooser_test.go)), so it pins
`chooser.html`, not the branch in `handlers.go` that decides what goes into
them; `docs/dev/the-kinds-system.md` says the same. `test/api.sh`'s static-app
section is the one that would actually catch a substitution error, because it
drives the real handler — which makes it the thing to run, and the reason to
add a handler-level test before doing this rather than after.

---

## R5 — Two symbols nothing reads {#r5}

Small, and listed because they are cheap and because both are the kind of thing
a reader trips over while trying to understand something else.

**`task.hasChangelog`** ([muxbuild/main.go:267](../../cmd/muxbuild/main.go)) is
set at [buildinfo.go:203](../../cmd/muxbuild/buildinfo.go) and read nowhere. The
summary table ([main.go:598-637](../../cmd/muxbuild/main.go)) has no column for
it. Either give it one — "does this app ship release notes" is a fair thing for
a build summary to answer, and the dashboard's behaviour depends on it — or
delete the field. Do not leave it as a value that looks consumed.

**`Server.staticVersion`** ([web.go:596](../../internal/web/web.go)) is never
called; `s.assetVer` is read directly at `:316` and `:636`. The eleven-line
comment above it (`:585-595`) is the canonical explanation of why the asset URLs
are content-addressed, and the struct field points at it by name — "see
staticVersion" (`:103`). So deleting the method deletes the documentation. Move
the comment onto the `assetVer` field, delete the method, and fix the
cross-reference in the same commit.

Both are one commit, no test changes, and `go build ./...` proves it.

---

## What is deliberately not proposed {#what-is-deliberately-not-proposed}

Rejections matter more than the list above, because three of these look like
obvious wins from a distance.

| Not doing | Why |
|---|---|
| **Merging `rewriteRecorder` and `modifyResponse` into one rewriter** | The substitution is already shared — both call `rewriteBody` ([rewrite.go:122](../../internal/gateway/rewrite.go)). What differs is the `rc.isAPI` early return (`:78-86`), and that asymmetry is **load-bearing**, not an oversight: the PWA manifest is `application/manifest+json` and must be rewritten, which is the only reason a manifest carries the tenant prefix at all ([public.go:100-102](../../internal/gateway/public.go)). A unified rewriter either stops rewriting manifests or starts editing `/sync/pull` bodies — a user's own note containing the sentinel, silently changed in transit. The recorder's doc comment (`:286-293`) already states this. Only the finalising tail is genuinely duplicated, and that is [R1](#r1). |
| **Splitting muxbuild's `task` struct** into plan / output / result | Twelve fields across three concerns, and no failure to point at. Each task is owned by exactly one goroutine ([main.go:190-218](../../cmd/muxbuild/main.go)) and every result field is read only after `wg.Wait()` (`:219`, `:228`, `:231-248`), so there is no concurrency hazard to remove and no field whose lifetime is ambiguous. Splitting it means threading two values through `build`, `buildBackend`, `buildFrontend`, `writeBuildInfo`, `writeChangelog` and `printSummary` in exchange for nothing. The one real defect in that struct is a dead field — [R5](#r5). |
| **A shared `humanBytes`** | Defined twice ([muxbuild/main.go:732-743](../../cmd/muxbuild/main.go), [instanceinfo.go:56-75](../../internal/web/instanceinfo.go)) and they are not the same function: the web one returns `"empty"` for `n <= 0` and drops to `%.0f` above 100 because it renders on a dashboard card beside a word; the build one always uses `%.1f` because it renders in a `tabwriter` column that has to line up. Extracting the common part leaves two callers plus a behaviour flag, which is worse than two eleven-line functions. Real duplication, correctly left alone. |
| **Turning `applyDefaults` into a table** | [config.go:226-269](../../internal/config/config.go) is a plain if-ladder whose entire virtue is that it reads top-to-bottom in the order [the-kinds-system.md](../dev/the-kinds-system.md) documents it. A table is one more indirection over eleven lines. What that function needs is a test — there is still no `internal/config` test file — and [R3](#r3) is where that test gets written. |
| **An `internal/build` package for muxbuild's task machinery** | The same reason [static-kind-expansion.md](static-kind-expansion.md) gives for keeping the builder interface in `package main`: "A shared package with exactly one importer is a directory, not an abstraction." `internal/config` is the contract between `mux` and `muxbuild` ([architecture.md](../dev/architecture.md)) — and `internal/version`, which both also import, is the exception that shows the bar: it exists because the *same* artefact (`build.json`) is written by one and read by the other. `internal/build` would clear no such bar; it would be a directory with one importer. |
| **Wiring up `Supervisor.ForgetLogs`** | It is never called ([logbuf.go:107-118](../../internal/supervisor/logbuf.go)), so a removed instance's log ring survives until the gateway restarts, and re-adding the app serves lines from before the removal. That is a **defect**, not a duplication — the fix is one line each in `HandleRemoveApp` ([handlers.go:192-201](../../internal/web/handlers.go)) and `HandleAdminDeleteUser` ([admin.go:293-323](../../internal/web/admin.go)) — and the function's own doc comment already says nothing calls it and why. Named here so it is not mistaken for dead code to delete during a cleanup pass. |
| **Extracting the throttle-key / show-error pattern in `auth_handlers.go`** | It looks repetitive and it is not: `accountAction` ([handlers.go:268-280](../../internal/web/handlers.go)) and `signupPage` / the login closure each build a *different view struct*, and the closure captures different locals. Three near-identical shapes around three different types is what Go looks like when it is behaving. |

---

## Sequencing

R1's two-line fix should not wait for R1's refactor, and R3 should not start
before `internal/config` has a test file. Otherwise there are no dependencies
between these; R2 and R4 touch overlapping lines in `internal/web` and are
easier in that order, because R2's `instanceNeed` parameter is where R4's two
predicates first get used.

Every file:line here was checked against the source, and then checked again by
an independent pass that found four claims wrong; those are corrected above.
Line numbers drift — treat them as a starting point, not a promise.
Where a claim is about something *not* happening — no test covers this, nothing
calls that — it was checked with a repository-wide search rather than inferred
from the surrounding code.
