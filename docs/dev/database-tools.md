# The database tools

Two pages sit under **Tools** in the nav. They look adjacent and are not: one
cannot touch your data and the other can destroy it. That difference is the
entire design, so it is worth being explicit about.

| | SQLite viewer | SQL console |
|---|---|---|
| Path | `/tools/sqlite` | `/tools/sql` |
| Runs where | Your browser | The server |
| Touches the live database | **Never** | **Always** |
| Available | Always | Only if `site.sql_console` is true |
| Gate | None | Type the warning sentence, every visit |
| Static apps | Not listed | Not listed, and refused if named directly |

## Why they are separate pages

The obvious design is one page with a "write mode" checkbox. It is worse, for a
reason that only shows up later: the safe operation then carries the dangerous
one's warnings. Someone browsing their reading list to work out why a sync
failed would have to read "this may destroy your data" every time, and after
the fourth time they stop reading it — including on the day it matters.

Splitting them means the viewer can be genuinely relaxed (it is a copy; nothing
you type there can escape the tab) and the console can be genuinely alarming.

## The viewer

The frontend loads SQLite compiled to WebAssembly and runs every query
client-side. The database it operates on is one of:

- **a snapshot of one of your apps**, fetched from the same `/apps/<app>/export`
  endpoint the dashboard's "Download data" link uses — `VACUUM INTO`, so it is a
  consistent point-in-time copy taken without blocking the running app. An
  admin's list additionally carries everyone else's instances, pointed at
  `/admin/instances/<user>/<app>/export` (`internal/web/tools.go:84-101`);
- **a `.db` file you upload**, which never leaves your machine; or
- **an empty database**, for scratch work.

Once loaded it is bytes in a tab. `UPDATE`, `DROP`, anything — it applies to
the copy, the server never hears about it, and a reload throws it away. That is
what "should not modify data" means here: the isolation is structural rather
than a list of forbidden keywords, which is the only version of it that cannot
be worked around.

Exports come back out of the browser as a `.db` file or as a SQL dump.

### Static apps are not in the list

`snapshotSources` skips any app whose `kind` is not `sync`
(`internal/web/tools.go:69-71` and `:92-94`). A static app — learn-anywhere-builder
and local-sync-template, the two that ship — has no server-side database at all;
its data lives in the browser. There is nothing to snapshot, so it never appears
in the picker, and the same reasoning removes its "Explore database" link from
the dashboard (`internal/web/handlers.go:111-117`).

Both export endpoints refuse one independently, because the URL is guessable and
the routes are not kind-aware: `/apps/<app>/export` answers 404 with "keeps
everything in your browser — there is no database on the server to download"
(`handlers.go:217-220`), and `/admin/instances/<user>/<app>/export` with "is a
static app — it stores nothing on the server" (`admin.go:372-375`). Without
those two guards the request would reach the exporter with `db_file` empty and
fail as either a 404 about an instance that has "never been opened" or a 500
from vacuuming a directory — both of which read as a bug in the gateway rather
than a category error.

One consequence worth knowing before it puzzles somebody: a user whose only apps
are static gets an empty picker under "One of your apps", and the template's
fallback hint tells them to add an app from the dashboard
(`internal/web/templates/sqlite.html:81-86`). They have; those apps simply have
no database. Upload and "new empty database" still work.

### Implementation notes

- `internal/web/static/sqlite/` holds the vendored `sqlite3.mjs` and
  `sqlite3.wasm`. See the README there for provenance and how to upgrade.
- `sqliteworker.js` runs SQLite in a **Web Worker**, so a query with a cartesian
  join does not freeze the page it is running on.
- The database is **in-memory, not OPFS**. Persistent browser storage needs
  `SharedArrayBuffer`, which needs COOP/COEP headers, which would change the
  headers on every page including the proxied apps. Losing a scratch copy on
  reload is the right trade.
- `.wasm` is served as `application/wasm` explicitly, because
  `WebAssembly.instantiateStreaming` refuses anything else and reports it as
  something that reads like a network error.
- This page is the one place in the gateway that **requires JavaScript**. It
  runs a database engine in your browser; there is no server-rendered version of
  that. The `<noscript>` block says so and points at the download link, which is
  the same file by other means.

## The console

Off unless `apps.json` says so (then restart the gateway):

```json
{ "site": { "sql_console": true } }
```

Deliberately not a toggle in the admin UI. On a server with open sign-ups, an
admin checkbox is one misclick away from handing every account a tool that can
drop a table; putting it in a file the operator edits makes it a decision rather
than an accident.

> [!WARNING]
> **The console is reachable by *any* signed-in user, not just admins, and its
> connection is not confined to the one database it opened.** SQLite's
> `ATTACH DATABASE` lets a statement reach any file the gateway process can — so
> a non-admin can `ATTACH '…/mux.db'` to grant themselves admin, or attach
> another tenant's database to read it. With the shipped defaults
> (`sql_console: true` *and* `signups_enabled: true`) that is reachable by anyone
> who can sign up. **Set `sql_console: false` on any server where you do not
> trust every account.** Tracked as
> [docs/improvements/security.md §C1](../improvements/security.md#c1); the "no
> statement filtering" stance below is sound *for the caller's own database* but
> does not address this cross-database escape.

Three things guard it, each for a different failure:

1. **The config flag** — stops it existing at all on servers that should not
   have it.
2. **The typed phrase, on every visit** — the token that unlocks the page lives
   only in the page you just unlocked, so a bookmark, the back button, or a tab
   left open overnight all put the warning back in front of you. The risk being
   defended against is not mistyping; it is forgetting which database this tab
   was pointed at. The token is also consumed and reissued on *every* execution
   (`internal/web/sqlconsole.go:164-173`), so a resubmitted form post cannot run
   the same destructive statement twice.
3. **Stopping the instance first** — two processes writing one SQLite file is
   survivable right up until one of them changes the schema the other has
   cached. The child is stopped before anything runs and starts again on the
   owner's next request.

Which database gets written to is settled by `resolveConsoleTarget`
(`sqlconsole.go:226-251`): the `user/app` form addresses somebody else's
instance and is admin-only, the target user must actually have that instance,
and the app must be a sync app — a static one is refused by title
(`sqlconsole.go:239-241`), *Learn Anywhere Builder has no database*, rather than
being allowed to reach `executeLiveSQL` with an empty `db_file`, where the path
would resolve to the instance directory itself.

Unlocks and failed unlocks are audited as `sqlconsole.unlock` and
`sqlconsole.unlock.failed` (`sqlconsole.go:132`, `:137`); an execution is
audited as `sqlconsole.execute` against `<owner>/<app>`, and it is that entry
that carries the first line of the statement as its detail (`sqlconsole.go:204`),
alongside a warning in the gateway log.

Two ceilings apply to a run: 500 rows returned to the page (`maxConsoleRows`,
`sqlconsole.go:48-50`, which sets the "truncated" marker rather than failing)
and 60 seconds of wall clock for the whole script (`sqlconsole.go:268`). A
multi-statement paste shows the result set of the **last** statement that
produced one (`sqlconsole.go:308-310`) — what every SQL shell does — while the
affected-row counts of the rest are summed.

### What it does not do

- **No automatic backup.** It would be easy to `VACUUM INTO` first and it is
  deliberately not done: a backup nobody asked for creates a second copy of the
  data on disk, and implying safety that has not been arranged for is worse than
  stating plainly that there is none. The warning says to take one, and
  "Download data" is one click away.
- **No transaction wrapper.** The caller may be running their own `BEGIN` and
  `COMMIT`, or a `PRAGMA` that cannot run inside a transaction. Silently
  wrapping would make the console lie about what it did.
- **No statement filtering.** There is no allowlist of "safe" verbs. A tool
  whose stated purpose is arbitrary SQL should not pretend to have guardrails it
  cannot enforce — `PRAGMA writable_schema` alone makes any keyword blocklist
  decorative.

### Known limitation

`splitStatements` finds statement boundaries without being a SQL parser. It
handles semicolons inside string literals, quoted identifiers, and both comment
styles, and an unterminated literal is deliberately left as a single statement
so that SQLite reports the syntax error rather than the splitter guessing. Those
cases are covered by `TestSplitStatements` and
`TestSplitStatementsUnterminatedString` (`internal/web/sqlconsole_test.go:55-112`).

It does **not** understand `BEGIN … END` in a trigger body, so a `CREATE TRIGGER`
has to be run on its own. That gap has no test — it is documented instead, in
the source comment (`sqlconsole.go:362-369`) and in the page's help text
(`internal/web/templates/sqlconsole.html:118-121`).
