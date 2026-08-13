// Package version is the single source of truth for "what build is this?" —
// for the gateway itself (the startup splash, and the version in the footer of
// every page) and for each app muxbuild compiles (the per-app badge on the
// dashboard). Both ends of that feed a release-notes modal.
//
// TWO MECHANISMS LIVE HERE, do not confuse them:
//
//   - COMPILED IN. The gateway's version is the string in the VERSION file
//     beside this source, embedded at compile time — that file is the only place
//     muxxerr's version is written down. Its commit is read from the Go build's
//     embedded VCS stamp (automatic for `go build`/`go run` inside a git
//     checkout) or injected with -ldflags for builds where .git is absent, such
//     as the Docker image. See Gateway* below.
//
//   - RECORDED AT BUILD TIME. AppBuild is what muxbuild found in a source tree —
//     version, commit, build time, repository — serialised as JSON for the
//     gateway to read back at start-up. Every app gets one at
//     runtime/apps/<name>/build.json, and muxxerr gets one of its own at
//     runtime/gateway.json.
//
// The gateway therefore has both, and the overlap is resolved one way on
// purpose: its version always comes from the embedded string, never from
// gateway.json, which muxbuild writes with that field deliberately empty so the
// two can never disagree — see writeGatewayInfo in cmd/muxbuild. Only the
// commit, the build time and the repository URL come out of the file.
package version

import (
	_ "embed"
	"encoding/json"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// gatewayVersion is the muxxerr version, embedded from the VERSION file next to
// this source. **This is the one place to update the gateway's version number.**
//
//go:embed VERSION
var gatewayVersion string

// gatewayCommit may be set at link time for builds where the VCS stamp is not
// available — most importantly the Docker image, whose build context has no
// .git. Wire it with:
//
//	go build -ldflags "-X muxxerr/internal/version.gatewayCommit=$(git rev-parse HEAD)"
//
// When it is empty, the commit is read from the Go build info instead.
var gatewayCommit string

// GatewayVersion is muxxerr's own version, e.g. "0.1.0". "dev" if the VERSION
// file was somehow empty.
func GatewayVersion() string {
	v := strings.TrimSpace(gatewayVersion)
	if v == "" {
		return "dev"
	}
	return v
}

// GatewayCommit returns the gateway's build commit (short) and whether the tree
// was dirty. Both empty/false when no VCS information is available — a Docker
// build with no .git and no -ldflags override, for instance. "If available".
func GatewayCommit() (short string, dirty bool) {
	if c := strings.TrimSpace(gatewayCommit); c != "" {
		return shortHash(c), false
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	var full string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			full = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	return shortHash(full), dirty
}

// GatewayLabel is the one-line descriptor shown in the splash: "v0.1.0",
// "v0.1.0 (3035d7f)", or "v0.1.0 (3035d7f, dirty)".
func GatewayLabel() string {
	label := "v" + GatewayVersion()
	if short, dirty := GatewayCommit(); short != "" {
		if dirty {
			label += " (" + short + ", dirty)"
		} else {
			label += " (" + short + ")"
		}
	}
	return label
}

// Banner is the startup splash: a small ASCII rendering of muxxerr's mark — one
// node branching into several, which is exactly what the gateway is — the
// wordmark, and the build descriptor. Deliberately plain ASCII so it renders in
// any terminal and in captured container logs.
func Banner() string {
	return "\n" +
		"    *\n" +
		"   /|\\    muxxerr  ·  " + GatewayLabel() + "\n" +
		"  * * *   an auth gateway for local-first apps\n"
}

// ------------------------------------------------------------ recorded builds

// AppBuild is one recorded build, written by muxbuild and read back by the
// gateway: runtime/apps/<name>/build.json for an app, which badges the dashboard
// and heads its release-notes modal, and runtime/gateway.json for muxxerr
// itself, where Version is left empty because the embedded string is the only
// source for it.
//
// Every field is omitempty: a build with no git and no VERSION file serialises
// to "{}", the badge is not shown, and the dashboard is unchanged.
type AppBuild struct {
	// Version is the contents of a VERSION file in the app's source root, if it
	// has one. Free-form ("1.4.0", "v1.4.0", "2024-06"); shown verbatim.
	Version string `json:"version,omitempty"`
	// Commit is the short hash of the app source at build time.
	Commit string `json:"commit,omitempty"`
	// CommitFull is the full hash, surfaced only in the badge's hover tooltip.
	CommitFull string `json:"commit_full,omitempty"`
	// Dirty is true if the app source had uncommitted changes when built.
	Dirty bool `json:"dirty,omitempty"`
	// BuiltAt is an RFC3339 timestamp. Shown as prose in the release-notes
	// modal and in the badge's hover tooltip.
	BuiltAt string `json:"built_at,omitempty"`
	// Repo is the app's origin remote, normalised to an https URL with any
	// credentials stripped (see muxbuild's repoURL). Empty when the source is
	// not a git checkout, has no origin, or has one this cannot make a browsable
	// URL out of — in which case the commit is shown as plain text rather than a
	// link, which is the same "show it if it is available" rule as everything
	// else here.
	Repo string `json:"repo,omitempty"`
	// Forge is the hosting software behind Repo, copied from the app's `forge`
	// key at build time. It decides the shape of the commit URL, which is not
	// something the remote's hostname can be trusted to reveal — a self-hosted
	// Forgejo at git.example.com looks exactly like anything else. Empty means
	// GitHub, which is what every app assumed before this existed.
	Forge string `json:"forge,omitempty"`
}

// Empty reports whether there is nothing worth showing — no version and no
// commit. The dashboard shows no badge in that case, per the requirement to
// leave the UI unchanged when no build information is available.
func (b AppBuild) Empty() bool {
	return strings.TrimSpace(b.Version) == "" && strings.TrimSpace(b.Commit) == ""
}

// Badge is the short label rendered on the dashboard, e.g. "1.4.0 · 3035d7f",
// "3035d7f" (no VERSION file), or "1.4.0" (no git). The version is shown exactly
// as written in the app's VERSION file — write "v1.4.0" there if you want the v.
// Empty when Empty().
func (b AppBuild) Badge() string {
	var parts []string
	if v := strings.TrimSpace(b.Version); v != "" {
		parts = append(parts, v)
	}
	if c := strings.TrimSpace(b.Commit); c != "" {
		if b.Dirty {
			c += "-dirty"
		}
		parts = append(parts, c)
	}
	return strings.Join(parts, " · ")
}

// Tooltip is the hover text: the full commit and the build time when present.
func (b AppBuild) Tooltip() string {
	var parts []string
	if c := strings.TrimSpace(b.CommitFull); c != "" {
		parts = append(parts, "commit "+c)
	}
	if b.Dirty {
		parts = append(parts, "uncommitted changes")
	}
	if t := strings.TrimSpace(b.BuiltAt); t != "" {
		parts = append(parts, "built "+t)
	}
	return strings.Join(parts, " · ")
}

// CommitURL is a browsable link to the exact commit this build came from, or ""
// when there is no repository URL, no commit to point at, or a Repo that is not
// http(s). muxbuild's repoURL only ever emits https, so that last case means a
// hand-edited file — which is not something to put in an href on a page other
// users see.
//
// `/tree/<hash>` is the GitHub and GitLab form, which is where these apps
// actually live. It is not universal — Gitea and Forgejo serve a commit at
// `/src/commit/<hash>` — so a self-hosted forge will get a link that lands on
// its 404 rather than a wrong page. If that becomes a real deployment, the fix
// is a per-host URL template, not a guess.
//
// The full hash is preferred over the short one because an abbreviated hash
// does not resolve everywhere; the short one is used only when it is all that
// was recorded.
func (b AppBuild) CommitURL() string {
	repo := strings.TrimSuffix(strings.TrimSpace(b.Repo), "/")
	commit := strings.TrimSpace(b.CommitFull)
	if commit == "" {
		commit = strings.TrimSpace(b.Commit)
	}
	if repo == "" || commit == "" {
		return ""
	}
	if !strings.HasPrefix(repo, "https://") && !strings.HasPrefix(repo, "http://") {
		return ""
	}
	path := commitPath(b.Forge)
	if path == "" {
		return "" // "local", or a forge name nothing knows
	}
	return repo + path + commit
}

// commitPath is the per-forge URL fragment between the repository root and the
// hash, or "" for a forge that has no browsable one.
//
// This is a lookup rather than a guess because the forms genuinely differ, and
// a wrong one fails silently: it 404s on a host the reader has no reason to
// doubt. The empty forge is GitHub, which is what every app here used before
// the key existed and what an app that does not set it still means.
func commitPath(forge string) string {
	switch strings.ToLower(strings.TrimSpace(forge)) {
	case "", "github":
		// GitHub also serves /commit/<hash>. /tree/<hash> is kept because it is
		// what this has always emitted and what the badges already link to.
		return "/tree/"
	case "gitlab":
		// The /-/ segment is GitLab's namespace separator; without it a repo
		// under a subgroup is ambiguous with a project path.
		return "/-/tree/"
	case "gitea", "forgejo":
		// Forgejo is a Gitea fork and kept the URL scheme.
		return "/src/commit/"
	case "local":
		// A checkout with no hosting behind it. The hash is still worth showing
		// — it identifies the build — but there is nowhere to send a reader, and
		// a link to nowhere is worse than plain text.
		return ""
	default:
		// An unknown forge reaches here only if config validation was bypassed
		// (a hand-edited build.json). Refusing to guess is the same answer as
		// "local", for the same reason.
		return ""
	}
}

// BuiltOn renders BuiltAt as prose for the release-notes modal — "July 22nd,
// 2026" — in the reader's local time, because "when was this built" is a
// question people ask about their own day. Empty when there is no timestamp or
// it does not parse, so the line is simply absent rather than wrong.
func (b AppBuild) BuiltOn() string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(b.BuiltAt))
	if err != nil {
		return ""
	}
	t = t.Local()
	return t.Format("January") + " " + ordinal(t.Day()) + ", " + t.Format("2006")
}

// ordinal turns 1 into "1st", 22 into "22nd", 13 into "13th". The teens are the
// whole reason this is not a three-case switch on the last digit.
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

// ReadAppBuild loads one of these files — an app's build.json or the gateway's
// gateway.json — returning the zero value on any problem: missing, unreadable,
// malformed. The caller renders no badge for a zero value, so a stale or absent
// file means "no build info", never an error.
func ReadAppBuild(path string) AppBuild {
	blob, err := os.ReadFile(path)
	if err != nil {
		return AppBuild{}
	}
	var b AppBuild
	if err := json.Unmarshal(blob, &b); err != nil {
		return AppBuild{}
	}
	return b
}

// WriteAppBuild writes one of these files. muxbuild calls it for an app only
// once that app's build has succeeded, so a build.json always describes
// artifacts that exist — and for the gateway on every run, since gateway.json
// describes muxxerr rather than anything that was just built.
func WriteAppBuild(path string, b AppBuild) error {
	blob, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(blob, '\n'), 0o644)
}

func shortHash(full string) string {
	full = strings.TrimSpace(full)
	if len(full) > 9 {
		return full[:9]
	}
	return full
}
