# Operations

Running muxxerr: first boot, day-to-day administration, backups, and the
security caveats you should know before pointing anyone at it.

The short version, if you read nothing else: **back up `data/` and
`data/pepper.key`, and store the pepper somewhere other than where you store the
database.** Everything else on this page is recoverable.

## First run

```bash
go run ./cmd/muxbuild -config apps.json     # build every configured app
go run ./cmd/mux -config apps.json          # start the gateway
```

On first start the gateway creates, under `data/`:

- `mux.db` — users, sessions, instances, audit log, settings, throttle counters
- `pepper.key` — 32 random bytes, base64, mode 0600 (see [Backups](#backups))
- `instances/` — one directory per (user, app), created when that app's child is
  first spawned, so only apps with a backend ever appear here

### Bootstrapping the admin

There is no default account and no bootstrap password. **The first account
created through the normal sign-up form becomes the admin.** So the first-run
sequence is: start the gateway, immediately open it, sign up, and you are the
admin.

This is on purpose. Seeding an `admin`/`admin` or an `MUX_ADMIN_PASSWORD`
environment variable is how self-hosted software ends up with a default
credential still live two years later. The tradeoff is a race: between starting
the gateway and creating your account, whoever reaches it first is the admin. On
a LAN that window is seconds and the risk is theoretical — but if the gateway is
reachable from anywhere untrusted, create your account before you tell anyone
the address.

Confirm afterwards: `/admin` should load for you, and the audit log should show
your account creation as the first entry.

### Making someone else an admin

`/admin` → the user → **Make admin**. There is no way to promote a user from the
command line, deliberately: every privilege change goes through the audit log.

## Signups

`signups_enabled` in [apps.json](../../apps.json) is only the **initial
default**, seeded into the settings table on first boot. After that the runtime
value in the database wins, and editing `apps.json` will not change it.

Toggle it at `/admin`. The usual pattern for a small deployment is: leave it on
for the afternoon you are onboarding people, then turn it off and create
accounts by hand.

With signups off, the sign-up form is gone entirely (not shown-and-rejected), so
nobody wastes time on it.

## Users

At `/admin`:

- **Disable** — the account stays, sessions stop working immediately (the
  `is_disabled` check is part of the same query that validates the session, so
  there is no window), and data is untouched. This is the reversible option and
  is almost always what you want.
- **Delete** — removes the user, their sessions and their instance *rows*. It
  does **not** delete their app databases: `data/instances/<user>/` survives.
  That asymmetry is deliberate — dropping a database is a separate, louder
  decision, and it means a deletion done in haste is recoverable. Remove the
  directory by hand once you are sure.
- **Reset an account** — for a user who lost both password and passphrase. It
  mints a **new recovery passphrase**, shows it to you once, and sets the
  password to a random value nobody holds
  ([internal/web/admin.go:244](../../internal/web/admin.go)) — so an
  admin-triggered reset never leaves an admin knowing a working password for
  somebody else's account. Pass the six words on out of band; the user then
  completes the ordinary **Forgot your password?** flow with them and chooses
  their own password. It bumps `credential_gen`, which signs them out
  everywhere. Their app data is unaffected; only the login changes.

Anything a user can do to their own account, they should do themselves — see
[../user/getting-started.md](../user/getting-started.md).

## Exporting a user's database

`/admin` → the user → **Export** on an app. The gateway locates the instance's
database on disk and produces a **consistent snapshot with `VACUUM INTO`**
([internal/gateway/export.go](../../internal/gateway/export.go)) — read-only,
transactionally consistent, and working whether or not the instance is running.
It does **not** start the instance and does **not** go through the app's own
`/backup`. The same path backs the users' own "Download data" link.

**A `kind: "static"` app has nothing to export**, and both endpoints now say so
rather than trying. The admin page prints `no database` where the export link
would be ([internal/web/admin.go:95](../../internal/web/admin.go)), the card on
the user's own dashboard drops "Download data" entirely, and
`/admin/instances/<user>/<app>/export` and `/apps/<app>/export` refuse the app
with a sentence naming the reason ([admin.go:372](../../internal/web/admin.go),
[handlers.go:217](../../internal/web/handlers.go)). Those guards are not
decoration: the routes carry an `{app}` wildcard that is never checked against
`apps.json`, so the URL is guessable for any app, and without them `ExportDB`
would join an empty `db_file` onto an instance directory that was never created
and answer "the app has never been opened" — a plausible-sounding lie about an
app that has no database by design.

The result is an ordinary SQLite file — importable back into a standalone
install, readable with `sqlite3`, containing everything the server knows about
that user for that app — and, because it is a `VACUUM INTO` snapshot, also
compacted and free of any torn-backup risk.

You can also just take the file:

```
data/instances/alice/readerr/readerr.db
```

**Do not copy that file while the instance is running.** SQLite in WAL mode
keeps recent writes in `readerr.db-wal`; a copy of the main file alone can be
missing the last few minutes or, worse, be internally inconsistent. Either stop
the instance first (`/admin` shows what is running), or copy `.db`, `.db-wal`
and `.db-shm` together, or use the `/backup` endpoint, which is what it is for.

One caveat, and it is about a *different* path: the app's **own** `/backup`
endpoint — reachable through the proxy at `/<user>/<app>/backup`, and what the
app's in-frontend backup button calls — is not the safe one described above.
Today's `/backup` in readerr and workoutt (the only two apps with a backend to
serve it) is `PRAGMA wal_checkpoint(TRUNCATE)` followed by `http.ServeFile`,
which releases every lock before the transfer begins; a write
landing mid-download produces a file that is the right length and internally
torn. Admin **Export** and users' **Download data** sidestep this entirely (they
use `VACUUM INTO`, above) — but if you or a user rely on the app's own `/backup`,
[patches/05-hardening.md](../../patches/05-hardening.md) §5.4 replaces it with
`VACUUM INTO`, and [docs/improvements/security.md §H5](../improvements/security.md#h5)
tracks it. Verify anything you keep.

Verify any backup you intend to trust:

```bash
sqlite3 exported.db "PRAGMA integrity_check;"   # must print: ok
```

## Backups

Two things, and they must be stored **separately**:

### 1. `data/` — everything

```
data/mux.db                              identity
data/instances/<user>/<app>/<app>.db     every user's app data
data/backups/<schedule>/<user>/<app>/    scheduled snapshots of the above (see below)
data/pepper.key                          the key that makes mux.db useful
```

Only apps with a backend appear under `instances/`. A static app has no
server-side state at all, so a complete `data/` backup still contains none of
what its users have made — say so before anyone assumes otherwise.

Stop the gateway, copy the directory, restart. If you cannot stop it, snapshot
the filesystem, or back up `mux.db` via `sqlite3 .backup` and each instance
database via `/backup`.

### 2. `data/pepper.key` — again, somewhere else

Every password and passphrase hash in `mux.db` is computed with this 32-byte
key mixed in (HMAC, before Argon2id). It exists so that a stolen `mux.db` is
useless on its own: without the pepper, an attacker cannot verify a single
password guess — not slowly, not expensively, **at all**.

That property is worth exactly as much as your discipline about where you put
it. A backup archive containing both `mux.db` and `pepper.key` is a backup with
no pepper.

**If the pepper is lost, there is no recovery.** Not difficult — impossible.
Every stored hash becomes permanently unverifiable, and the only remedy is
resetting every account by hand. If your own admin password is among them, that
means editing the database directly. This is the single most consequential
operational fact about the system.

Reasonable arrangements:

- pepper in your password manager (it is base64 text, ~44 characters), database
  backed up normally
- `MUX_PEPPER` supplied by systemd credentials or a secrets manager, so
  `pepper.key` never exists on disk at all — this is the case the env var was
  added for, and it is checked before the file
- printed on paper in a different building from the disk, if you are that sort
  of person

Test a restore before you need one: restore `data/` plus the pepper to a scratch
directory, start the gateway against it, and log in. A backup you have never
restored is a hypothesis.

### What you do not need to back up

`runtime/` is entirely reproducible — `muxbuild` regenerates it from the app
sources. Do not include it; it is the large directory.

### Scheduled backups, from the admin panel

`/admin` → **Backups**. Any number of schedules, each with a name, a frequency
and how many copies to keep. The frequency is a number and a unit — `30m`,
`12h`, `1d`, `2w` — no shorter than five minutes and no longer than a year.
Every run copies each user's database for every sync app with `VACUUM INTO`
— the same primitive as Export, so it is safe while the app is running — to

```
data/backups/<id>-<name>/<user>/<app>/<YYYYMMDD>T<HHMMSS>Z.db
```

and then prunes that instance's directory down to the newest *n* copies. A
snapshot taken within the same second as another gets `-2`, `-3`, … before the
extension. Instances of a static app have no database and are not backed up;
a sync instance that has been added but never opened has no database *yet* and
is skipped until it does.

**Each schedule keeps its own clock and its own directory, and prunes only
what it wrote.** A daily rule keeping three can never delete the one file a
monthly rule keeps: set monthly/1, weekly/2 and daily/3, and after six weeks
`/admin/backups` shows exactly one monthly file, two weekly and three daily.
The scheduler looks once a minute; a run that lands late — the gateway was
down, or a copy took a while — is stamped on the schedule's own rhythm, so a
03:00 daily stays a 03:00 daily rather than drifting later every day.

- **Run now** takes a copy immediately. It counts as a run: the next
  scheduled one is one interval later.
- **Remove** forgets the rule and **keeps its files**, and the flash says
  where they are. Nothing on the admin page deletes a snapshot; pruning is
  the only deletion, and it is the rule's own retention doing its job.
- `/admin/backups` lists every snapshot under every schedule with a download
  link. Downloads are audited as `backup.download`, like exports; creating,
  running and removing a schedule are `backup.schedule.add`, `backup.run` and
  `backup.schedule.delete`.

What it is not: off-site. The files are on the same disk as the originals,
under `data/`, so a full `data/` backup now carries every snapshot too — copy
`data/backups/` somewhere else on your own schedule if a dead disk is in your
threat model. And it deliberately does not include `mux.db` or `pepper.key`:
those two must be kept apart from each other (below), and a scheduler that
wrote both beside the instance databases would quietly undo that.

Restoring a snapshot is copying it over
`data/instances/<user>/<app>/<app>.db` while that instance is stopped
(`/admin` shows what is running; remove any `<app>.db-wal` and `-shm` beside
it). Verify it first, the same way as any export:

```bash
sqlite3 snapshot.db "PRAGMA integrity_check;"   # must print: ok
```

## Routine maintenance

- **Check for updates** from `/admin` → **Configured apps** → *Check for
  updates*. For each app it runs `git fetch` in the app's checkout (the
  submodule under `apps/`, a local path, or the build cache of a `git+` source)
  and compares HEAD with the upstream branch — the tracking branch, else the
  remote's default, else `main`/`master`; a `git+…#ref` source is compared with
  that ref. The row then reads **Up to date**, **N commits behind** with a
  *Review changes* button (the commits, and the entries in the upstream
  `CHANGELOG.md` that are not in the local one, rendered in the same dialog as
  release notes), or **Could not check** with the reason: no `git` on the
  server, not a checkout, no `origin`, offline, or no upstream branch to compare
  against. The check moves nothing — a fetch updates remote-tracking refs and
  that is all — and its results live in memory, dated on the card, so a restart
  forgets them and a stale check says when it ran. It is audited as
  `apps.check`.
- **Rebuild after updating an app**: apply the update deliberately —
  `git submodule update --remote apps/<name>` for a submodule, a pull in a local
  checkout, nothing for a `git+` source — then `go run ./cmd/muxbuild -config
  apps.json -only readerr`, then restart the gateway so running children are
  replaced with the new binary. Children are not hot-swapped.
- **Watch the logs.** They are structured (`slog`), so grep by field. The ones
  worth alerting on: repeated instance start failures, guard blocks
  (`blocked guarded request`, with `user`/`app`/`path`/`reason` fields) which
  mean someone is probing `/title`, and throttle lockouts on a single username.
- **Disk.** Each instance is a SQLite file that only grows. `VACUUM` per
  instance if one gets large; `/backup` under the `VACUUM INTO` patch compacts
  as a side effect.
- **Memory.** One process per *active* (user, app) pair at ~12 MB each, counting
  only the apps that have a backend: a static app is served from disk by the
  gateway itself, so it costs no process, no database and no idle timer however
  many users add it. Idle timeouts are the only capacity control, and `always_on`
  apps opt out of them — every user with workoutt has a permanently resident
  process, by design, because its notification scheduler only runs while the
  process does.

## Reading an instance's logs

Every child process's output is kept in a small in-memory ring — 200 lines per
instance (`supervisor.LogCapacity`), of which the page shows the last 50 — and
both the owner and an admin can read the tail of it. Users get a **Logs** link
on each app card that has a backend; admins get one beside every running
instance on the admin page. A static app has no child and therefore no output,
so its card carries no link and `/apps/<app>/logs` refuses it outright
([internal/web/logs.go:165](../../internal/web/logs.go)) rather than rendering a
page that would be permanently empty.

The lines are the app's own `slog` output, unpacked from JSON so the message
reads first and the structured fields sit underneath. Anything that is not JSON
— a panic, most importantly — is shown verbatim.

Two things to know:

- **It is in memory only.** A gateway restart clears every buffer. This is
  deliberate: persisting them would mean rotation, retention and disk budgets,
  and a new place for an app to leak something, in exchange for answering a
  question that is nearly always about the last minute. The gateway's own
  stdout still has everything, tagged with user and app, if you ship it
  somewhere.
- **An admin reading someone else's logs is audited**, the same as exporting
  their database, and the page says so on the way in.

## Serving the apps' PWA assets

`manifest.webmanifest`, `favicon.ico`, `icon.svg` and their siblings are served
**without a session**, straight from the app's build directory, without starting
a child process.

That is not an oversight. A browser fetches `<link rel="manifest">` with
credentials omitted — no cookies — so requiring a session there means the fetch
401s and the app can never be installed as a PWA. The alternative fix is adding
`crossorigin="use-credentials"` to every app's layout, which is an upstream
change to every app including ones that do not exist yet, for a file that
contains nothing but the app's name and colours and is byte-identical for every
user.

The list is deliberately short and exact: only a bare filename at the root of
the app's build, only names on the list, no nesting, no traversal. The app shell
and the sync API stay behind auth. The gateway also answers identically for a
username that does not exist, so this cannot be used to enumerate accounts.

## Security caveats

These are the things you should say out loud before giving anyone the address.
The full, evidence-backed list — with severities and fixes — is in
[docs/improvements/](../improvements/); the highlights are here.

### The live SQL console is on by default — turn it off with open sign-ups

[apps.json](../../apps.json) ships `"sql_console": true`. The console
([database-tools.md](../dev/database-tools.md)) runs arbitrary SQL against a
database, and while it only *names* the caller's own instance, SQLite's
`ATTACH DATABASE` lets any user reach `mux.db` and every other tenant's file on
disk — i.e. escalate to admin and read everyone's data. Combined with the
default `signups_enabled: true`, that is reachable by anyone who can sign up. On
any server where you do not personally trust every account, set
`"sql_console": false` and restart. This is finding
[C1](../improvements/security.md#c1), and it is the single most important thing
on this page.

### Shared browsers are the weak point

This is the most likely way data actually leaks here, and it is not something
the gateway can fix.

The apps are local-first: the authoritative copy of a user's data lives in
**IndexedDB in the browser**, not on the server. IndexedDB is scoped per origin,
not per logged-in user. So on one browser profile:

- signing out of the gateway does **not** clear the app's stored data;
- the next person on that profile can open the app's storage directly through
  devtools, without any session;
- two users of the same app on one profile can see each other's data.

The gateway sets `Cache-Control: no-store` on API responses and its session
cookie is `HttpOnly`, which stops the *transport* leaking. Neither touches
IndexedDB.

Tell users: on a shared computer, use a private window or a separate browser
profile. It is in
[../user/getting-started.md](../user/getting-started.md), and it is worth
repeating.

Related, smaller: the service-worker cache is also per origin, so co-hosted apps
share it. That cache holds only the static shell and fingerprinted assets —
identical for every user, no data — so it is a performance problem rather than a
privacy one, and every app now isolates its cache keys by prefix upstream
(`readerr-v3`, `workoutt-v6`, `learn-anywhere-builder-cache-v2`,
`local-sync-template-cache-v2`), so they no longer evict each other.

### The `/title` SSRF guard

readerr's `GET /title?url=` fetches a caller-supplied URL server-side, because a
browser cannot do it cross-origin. Its own source is candid about the posture:
*"No SSRF hardening beyond the scheme check — consistent with the single-user
LAN posture … of the rest of the server."*

That was a fair call for a single-user app. It stops being fair when anyone with
an account can reach the endpoint — a fetch originating from the server can
reach your router's admin page, a cloud metadata endpoint, or anything else on
the LAN that trusts local traffic.

So the gateway guards it, declared in `apps.json`:

```json
"guarded_routes": [
  { "path": "/title", "param": "url", "policy": "block-private" }
]
```

`block-private` rejects targets resolving to loopback, RFC1918, link-local and
unique-local addresses before the request ever reaches the child.

Two things to know. First, this is **per configured route** — if you add another
app with a URL-fetching endpoint and do not declare it, it is unguarded. Second,
it is not a complete SSRF defence: DNS rebinding (a name that resolves to a
public address at check time and a private one at fetch time) and open
redirectors to internal hosts are outside what a pre-flight check on the
supplied URL can catch. It raises the bar substantially; it does not make the
endpoint safe to expose to the public internet.

### Children currently bind all interfaces, and have no auth

This is about the two apps that have a backend; a static app has no child to
bind anything.

The children have no authentication at all — they are the original single-user,
no-auth, permissive-CORS servers. Anyone who can reach one directly has full
read/write on that user's database with no session and no username. So *where*
they listen is load-bearing, and today it is wrong: both binaries do
`addr := ":" + envOr("PORT", "8080")`
([readerr/backend/main.go:115](../../apps/readerr/backend/main.go),
[workoutt/backend/main.go:100](../../apps/workoutt/backend/main.go)), which
binds **all interfaces** (`0.0.0.0`), not loopback. The supervisor picks a
loopback free port and only ever dials `127.0.0.1` itself, but it does **not**
set `BIND_ADDR` — there is no
`BIND_ADDR` handling anywhere in the gateway — so the child binds `0.0.0.0`
regardless.

What that means depends on how you run it:

- **From source** (`go run ./cmd/mux`): each child is reachable on the LAN on its
  ephemeral port. **A host firewall is the only thing enforcing isolation** —
  make sure the ephemeral port range is not open on external interfaces.
- **Default `docker compose up`**: the ephemeral ports are inside the container's
  network namespace and are not published (only `8080` is), so they are not
  reachable from the host or LAN — but a sibling container on the same Docker
  network can reach them, and `network_mode: host`/`service:mux` removes that
  containment.

The fix is [patches/05-hardening.md](../../patches/05-hardening.md) §5.1 (child
defaults to `127.0.0.1`) plus a one-line supervisor change to set
`BIND_ADDR=127.0.0.1`. Tracked as
[docs/improvements/security.md §C2](../improvements/security.md#c2).

### Not a boundary against the apps themselves

Every child runs as the same OS user, with the same filesystem access, as the
gateway. The isolation is one process and one database per tenant, which is
plenty against accidental cross-tenant reads and worth nothing against an app
that is actively hostile. Only mount code you would run yourself.

### Transport

Ships as plain HTTP with `secure_cookies: false`, because the expected
deployment is a LAN or a Tailscale network and a `Secure` cookie over HTTP
simply fails to work, in a way that looks like a bug.

If you put it behind TLS — and you should, if it is reachable from anywhere you
do not control — set `"secure_cookies": true`. Terminate TLS in a reverse proxy;
the gateway does not do it.

### Session lifetime

`session_ttl` ships at `720h` (30 days). Long, because this is a personal-scale
tool and weekly re-authentication is friction without a matching benefit — and
because a password change bumps `credential_gen`, which invalidates every
existing session immediately. Shorten it if the deployment warrants; the cost is
purely user annoyance.

### Admin impersonation

`allow_admin_impersonation` defaults to **false**, and leaving it there is the
right call. An admin can already export any user's database, so impersonation
grants no new access — what it grants is the ability to browse as someone else,
which is a different and more uncomfortable power. If you enable it, tell your
users, and check the audit log.

## When something is wrong

| Symptom | Where to look |
|---|---|
| Gateway will not start, error names a config field | `apps.json` — parsed with `DisallowUnknownFields`; the error names the key |
| "instance failed to start" | the child's stderr in the gateway log; then `health_path` in `apps.json` |
| One user's app 404s on sync | `api_prefixes` for that app, and the `Referer` shim — see [adding-an-app.md](../dev/adding-an-app.md) |
| Everyone locked out after a restore | you restored `mux.db` without the matching `pepper.key`. Restore the right pepper; there is no other fix |
| workoutt reminders stopped | `always_on: true` **and** `idle_timeout: "0s"` must both be set |
| Memory climbing | count running instances; check whether an app that should idle-stop is marked `always_on` |
