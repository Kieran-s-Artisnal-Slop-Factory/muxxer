# `muxaddapp` — a plan, worked through in phases

**Status: shipped.** Every box below is ticked. Since 0.3.0 the form also lives
inside the gateway, at `/tools/addapp/` under **Tools → Create app manifest**, for
administrators — the model and the page moved to `internal/addapp` so the
standalone `muxaddapp --web` and the gateway serve the same bytes, and the one
fetch the page makes is relative for exactly that reason. Two things the plan did not
anticipate are recorded inline: the CLI needed EOF handling (a scripted run hung
forever in the review loop, found by the first test that piped input), and the
"which field?" prompt needed no default (Enter is the commonest keypress in that
loop, and defaulting to `name` made it silently re-ask for the name).

## What it is

A third command beside `mux` and `muxbuild`, whose only job is to help someone
produce a correct block for [apps.json](../../apps.json) and the two or three
git commands that go with it.

It **does not write to `apps.json`**, and that is the central decision. The file
is the operator's, it is hand-edited, it is parsed with `DisallowUnknownFields`
so a stray key is a startup error, and it is the one place the whole system is
declared. A tool that edited it in place would have to preserve formatting and
comments-that-cannot-exist, would need a backup story, and would make "what
changed?" a question about a program rather than a diff. Printing a block to
paste keeps the operator in the loop at the exact moment they should be.

## Why it exists

The annotated block in [adding-an-app.md](../dev/adding-an-app.md) is 80 lines
of jsonc and the checklist under it has eight items. Getting an app wrong is not
loud: `api_prefixes` missing an endpoint 404s only when the client calls it
root-absolutely, `frontend_dir` left at its default fails the build with a path
that looks plausible, and a `framework` that disagrees with the app's own config
produces a dist that serves and then 404s in the browser. Every one of those is
a question with a knowable answer, which is what a form is for.

## Two interfaces, one model

| | CLI (default) | `--web` |
|---|---|---|
| Input | one question at a time on the terminal | a multi-step form in a browser |
| Output | the JSON block and the commands, on stdout | a Result tab holding the same two things |
| Writes anything? | no | no — and it never touches `apps.json` |

Both drive the same builder and the same validation, because two interfaces that
disagree about what a valid app is would be worse than one.

## Phases

### Phase 1 — the model and its validation
- [x] A `draft` type: every field the form collects, including the ones that are
      not `config.App` fields (repository URL, whether it is a submodule).
- [x] `draft.App() config.App` and `draft.Validate() []problem`, reusing
      `internal/config`'s own rules rather than restating them — a name this tool
      accepts and the gateway rejects would be worse than no tool.
- [x] `draft.JSON()` — the block, indented to match `apps.json`.
- [x] `draft.Commands()` — the git commands, or an explanation of why there are
      none (a local path or a `git+` URL needs no submodule).
- [x] Unit tests over all four, including the shapes that must NOT validate.

### Phase 2 — the CLI
- [x] Question-at-a-time prompting, with defaults in brackets and Enter to accept.
- [x] Kind-aware: a static app is never asked for `api_prefixes` or `db_file`.
- [x] Framework-aware: choosing `sveltekit` prints the app-side requirements,
      because that is the one framework muxbuild cannot impose the base path on.
- [x] Print the JSON and the commands at the end, plus what to do with them.
- [x] Non-interactive safety: if stdin is not a terminal, say so and exit rather
      than consuming a pipe and producing nonsense.

### Phase 3 — `--web`
- [x] A single-page server on localhost, one embedded HTML file, no build step
      and no external requests — the same rules as the gateway's own UI.
- [x] Tabs: **Basic details**, **Project settings**, **Review**, **Result**.
- [x] The Result tab shows the JSON and the commands, with a copy button.
- [x] Bound to loopback by default, and it says the URL it is listening on.

### Phase 4 — documentation and tests
- [x] `go test ./cmd/muxaddapp` covers the model, the JSON, and the handler.
- [x] A section in [adding-an-app.md](../dev/adding-an-app.md) pointing at it.
- [x] README's command list.
- [x] CHANGELOG.

## The fields, and where they come from

Basic details are what a person knows without reading anything; project settings
are what the gateway needs; review is where the two are shown together before
anything is printed.

| Step | Field | Notes |
|---|---|---|
| Basic | `name` | validated against `nameRe` and the reserved list, which is the failure people hit first |
| Basic | `title`, `description` | shown on the dashboard card |
| Basic | `forge` | github / gitlab / gitea / forgejo / local |
| Basic | repository URL | not an `apps.json` field — it is what the submodule command needs. Skipped for `local` |
| Settings | `kind` | sync or static; decides which of the rest are asked at all |
| Settings | `framework` | astro / sveltekit / none / detect |
| Settings | `source`, `frontend_dir`, `backend_dir` | with the `"."` case called out, since a repo that *is* the frontend is the common shape |
| Settings | `base_placeholder` | defaulted, and explained rather than asked as a bare string |
| Settings | `api_prefixes`, `db_file`, `health_path` | sync only |
| Settings | `env` | key/value pairs |
| Settings | `idle_timeout`, `always_on` | sync only, with the "does it do background work?" question attached |
| Settings | `guarded_routes` | sync only; asked as "does any endpoint fetch a URL the caller supplies?" |
| Review | — | everything, editable, before the Result tab exists |

## What this deliberately does not do

- **Write `apps.json`.** See above.
- **Run `git submodule add` for you.** It prints the command. Cloning into
  someone's repository is not a thing a form should do on a button press, and
  the command is one line they can read first.
- **Validate that the app is actually multiplexable.** It cannot: whether the
  backend reads `DB_PATH` and binds `PORT` is a property of that app's source.
  `muxbuild` is where that is found out, loudly.
