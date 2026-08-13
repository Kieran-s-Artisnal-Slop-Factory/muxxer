# Where apps come from

Each entry in `apps.json` has a `source`, and it can be one of three things.
They differ in one respect that matters more than convenience: **who decides
which version gets built.**

```jsonc
"source": "apps/readerr"                              // submodule  — this repo pins it
"source": "../readerr"                                // local path — you do, right now
"source": "git+https://github.com/you/readerr"        // remote     — the remote's tip does
"source": "git+https://github.com/you/readerr#v1.2.0" // remote     — pinned to a ref
```

## Submodules (the default, and the recommended one)

The shipped apps are submodules under `apps/`:

| Path | Repository | Branch | Kind |
|---|---|---|---|
| `apps/readerr` | `Kieran-s-Artisnal-Slop-Factory/readerr` | `main` | sync |
| `apps/workoutt` | `Kieran-s-Artisnal-Slop-Factory/workoutt` | `master` | sync |
| `apps/learn-anywhere-builder` | `Kieran-s-Artisnal-Slop-Factory/learn-anywhere-builder` | `master` | static |
| `apps/local-sync-template` | `Kieran-s-Artisnal-Slop-Factory/local-sync-template` | `master` | static |

A submodule records an **exact commit** in this repository's history. Two people
who check out the same commit of muxxerr build byte-identical apps, and
so does CI, and so does a rebuild six months from now. That is the whole
argument for it.

### Submodules go two levels deep here

Before any of the commands below make sense, know that this repository's
submodules are not all leaves. `apps/learn-anywhere-builder` has a submodule of
*its* own — `reader-template/`, the learn-anywhere reader it packs into every
export — and its build reads that directory through `import.meta.glob`. So there
are two independent pins in play:

| Pin | Recorded by | Moved by |
|---|---|---|
| `apps/learn-anywhere-builder` → a commit of the builder | **this** repo | you, here |
| `reader-template` → a commit of the reader | the **builder** repo | whoever maintains the builder |

Every command that touches submodules therefore needs to say whether it means
*this* level or *every* level. That is what `--recursive` decides, and getting
it wrong is quiet in both directions: without it the reader template is missing
and Export fails at the last step; with it in the wrong place you silently build
a builder against a reader it was never tested with.

### Cloning

```bash
git clone --recurse-submodules https://github.com/you/muxxerr
```

`--recurse-submodules` on `clone` is already recursive — it initialises nested
submodules too — so this one flag is the whole story for a fresh checkout.

Already cloned without it? The app directories will be empty and `muxbuild` will
tell you the backend source does not exist. Fix it with:

```bash
git submodule update --init --recursive
```

`--recursive` is not decoration: a non-recursive checkout builds and serves
perfectly, right up to the moment somebody clicks Export in the builder and gets
"the reader template is missing".

### What `docker build` does when they are empty

`docker build` receives a build *context*, not a git repository, and
`.dockerignore` drops every `.git` — so nothing inside the image can run
`git submodule update`. If you clone this repository without `--recurse-submodules`
and build the image, the app directories arrive empty and there is no way for the
build to recover the pinned commits.

So the Dockerfile has a fallback ([Dockerfile:106-121](../../Dockerfile)): for
each entry in `.gitmodules`, if the directory is empty it clones the URL directly
with `--depth 1 --recurse-submodules --shallow-submodules`, at the branch named
there. `.gitmodules` is kept out of `.dockerignore` for exactly this — it is the
only place the app repository URLs are written down.

**Know what that costs.** It clones the branch **tip**, not the commit this
repository pins, because resolving the pinned SHA needs the `.git` that was just
excluded. Same directory name, same app, possibly different software: the exact
property the submodule form exists to guarantee, given up silently and with a
green build. It is a convenience for "I cloned this and want to try it", not a
reproducible build.

Check out the submodules on the host first and the fallback does nothing: the log
prints `using the checkout from the build context` per app and nothing is
fetched. CI does this (`submodules: recursive`,
[docker.yaml:45-51](../../.github/workflows/docker.yaml)), so the published
images *are* built from the pinned commits.

The same missing `.git` is why app version badges in the image come from
`COMMIT` files rather than from git — see [versioning.md](versioning.md).

### Pulling other people's changes

`git pull` alone updates this repository and leaves every submodule where it
was, so your working tree ends up with app checkouts that do not match the
commits the pull just recorded — the state `git status` reports as
`modified: apps/readerr (new commits)`.

```bash
git pull --recurse-submodules
```

That fetches and moves every submodule, at every level, to the commit its
superproject records. If you would rather not remember the flag:

```bash
git config submodule.recurse true
```

Set once per clone, this makes `pull`, `checkout`, `switch` and friends recurse
by default. It does **not** apply to `clone` (nothing is configured yet at that
point), and it does **not** turn `git submodule update` into `--remote`.

### Updating an app to the latest upstream

This is the other direction: not "match what is recorded" but "take whatever the
app's branch has moved to since".

```bash
# Every app, to the tip of the branch named in .gitmodules:
git submodule update --remote --merge

# Or just one:
git submodule update --remote --merge apps/readerr
```

`--remote` reads `submodule.<name>.branch` from `.gitmodules` — `main` for
readerr, `master` for the other three (see the table above) — which is why the
branch is recorded there at all.

Then **commit the result**. This is the step people miss: `--remote` moves the
submodule's checkout, and until you commit, the new commit id exists only in
your working tree.

```bash
git add apps/readerr apps/workoutt
git commit -m "Update readerr and workoutt"
go run ./cmd/muxbuild      # rebuild against the new sources
```

`git submodule status --recursive` shows what you have at both levels; a leading
`+` means the checkout has moved away from the commit its superproject records,
which is exactly what you see after `--remote` and before `git commit`.

#### Do not reach for `--remote --recursive`

It does what it says, and what it says is almost never what you want:

```bash
# Verified, not theorised: this moved reader-template from e29f7b7 — the commit
# learn-anywhere-builder pins — to 1cccfb1, the tip of the reader's own default
# branch, and git submodule status --recursive then flagged it with a '+'.
git submodule update --remote --recursive apps/learn-anywhere-builder
```

`--remote` applies at *every* level, so the nested pin gets overwritten with an
upstream tip that the builder's maintainer never chose and its export pipeline
was never tested against. The nested commit is the app author's decision, not
yours. The sequence you actually want is two commands — take the app's branch
tip, then let the app decide everything below it:

```bash
git submodule update --remote --merge apps/learn-anywhere-builder   # this level
git submodule update --init --recursive apps/learn-anywhere-builder # its level
git add apps/learn-anywhere-builder && git commit -m "Bump learn-anywhere-builder"
go run ./cmd/muxbuild -only learn-anywhere-builder
```

If a nested pin is genuinely stale, the fix belongs upstream: bump it in the app
repository, then bump the app here.

### Adding a new app as a submodule

```bash
git submodule add -b master https://github.com/you/newapp.git apps/newapp
git submodule update --init --recursive apps/newapp   # in case it has its own
```

`-b` writes the branch into `.gitmodules`, which is what makes `--remote` work
later; leave it off and `--remote` falls back to the remote's default branch.
Then add the app's block to [apps.json](../../apps.json)
([adding-an-app.md](adding-an-app.md)), build it, and commit `.gitmodules` and
the new gitlink together — the pin is not in this repository's history until you
do.

### Housekeeping

```bash
# What is checked out, at every level, and whether it matches the pins:
git submodule status --recursive

# Run anything in every submodule, nested ones included:
git submodule foreach --recursive 'git log --oneline -1'

# After changing a URL in .gitmodules — editing the file is not enough, the
# working clone keeps its own copy of the remote until this copies it across:
git submodule sync --recursive
```

### Working on an app

Submodules are real checkouts, so you can work in them directly — but a fresh
submodule is in **detached HEAD**, and committing there loses your work when it
next moves. Get on a branch first:

```bash
cd apps/readerr
git checkout main
# ...edit, commit, push as normal...
cd ../..
git add apps/readerr && git commit -m "Bump readerr"
```

If you would rather work in a checkout you already have somewhere else, point
`source` at it — see below — instead of fighting the submodule.

## A local path

```jsonc
"source": "../readerr"
```

Relative to `apps.json`. This is the right answer while you are actively
changing an app: no submodule bookkeeping, no commit dance, `muxbuild` just
builds whatever is in that directory right now.

It is the wrong answer for anything you deploy, because the built artifact
depends on the state of a directory that is not in this repository's history.

## A `git+` URL

```jsonc
"source": "git+https://github.com/you/readerr"        // default branch
"source": "git+https://github.com/you/readerr#main"   // a branch
"source": "git+https://github.com/you/readerr#v1.2.0" // a tag
"source": "git+https://github.com/you/readerr#a1b2c3d"// a commit
```

`muxbuild` clones this into `runtime/sources/<app>/` on first build and updates
it on every build after. The commit it landed on is printed in the build log.

Useful when you want a build server to always take the latest without anyone
committing a submodule bump, or when the app is not something you want in this
repo's history at all.

The tradeoff to be aware of: with no `#ref`, **two builds a week apart can
produce different software from identical inputs**. That is fine for a personal
server that always wants the newest thing, and it is a bad property to discover
while trying to work out which build broke something. Pin a tag if you care.

Notes:

- The checkout under `runtime/sources/` is a **build input, not a working
  copy.** Every build *after the first* does `git reset --hard` and
  `git clean -fdx` on it (`node_modules` is preserved, because reinstalling it
  every build is minutes for nothing). Edits there are discarded without warning.
- Clones are shallow (`--depth 1`) — except a commit-SHA pin (`#a1b2c3d`), which
  a shallow clone cannot resolve, so it full-clones the default branch and then
  shallow-fetches the one commit.
- `git` is only required when at least one app actually uses a `git+` source;
  submodules and local paths need nothing.
- The clone does **not** recurse submodules. An app that has its own — as
  `learn-anywhere-builder` does — will build from a `git+` source with that
  directory empty. Use a submodule or a local path for those.
- A URL containing credentials is **rejected at config-load time**. They would
  end up in build logs and error messages. Use a public URL, or an `ssh://`
  remote with a key the build agent already has.

## Mixing them

Per-app, freely. A common shape while working on one app:

```jsonc
{ "name": "readerr",  "source": "../readerr" },        // the one you're editing
{ "name": "workoutt", "source": "apps/workoutt" }      // everything else pinned
```

Nothing downstream of `config.SourceDir` knows or cares which form was used —
by the time anything is built, all three are just a directory on disk.
