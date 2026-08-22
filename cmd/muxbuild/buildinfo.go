// Capturing what a build is: version, commit, repository, release notes.
//
// The dashboard badges every app with "which build is this?" and offers its
// changelog, and this is where that information is gathered: the commit and the
// origin remote from the app's own git checkout (if git is available and the
// source is a repository), and the version from a VERSION file in the app's
// source root (if it has one). All of it is best-effort. An app with none of it
// yields an empty AppBuild, muxbuild still writes the file, and the gateway
// simply shows no badge — the UI is unchanged when there is nothing to show.
//
// The same capture runs once more against the gateway's own checkout, so the
// version in the page footer can open muxxerr's release notes — see
// writeGatewayInfo at the bottom of this file.
//
// git is deliberately optional here. muxbuild already requires git only for
// git+ sources; capturing a commit must never turn a working build into a
// failing one, so every git error is swallowed and treated as "no commit".
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"muxxerr/internal/config"
	"muxxerr/internal/markdown"
	"muxxerr/internal/version"
)

// captureAppBuild inspects a source tree for its version, commit and origin
// repository. It runs against an app's source, and against the gateway's own
// checkout with the version thrown away afterwards — see writeGatewayInfo.
//
// Commit resolution is git first (the accurate, automatic source), then a plain
// COMMIT file as a fallback. The fallback exists for environments where git
// cannot run against the source — most importantly the Docker image, whose
// .dockerignore drops every .git — but where a hash can still be written to a
// file that survives into the build context. Version is always a VERSION file,
// since there is no git equivalent of "the release name".
func captureAppBuild(ctx context.Context, sourceDir string) version.AppBuild {
	b := version.AppBuild{BuiltAt: time.Now().UTC().Format(time.RFC3339)}
	b.Version = readShortFile(sourceDir, "VERSION")
	if full, dirty, ok := gitCommit(ctx, sourceDir); ok {
		b.CommitFull = full
		b.Commit = short(full)
		b.Dirty = dirty
	} else if c := readShortFile(sourceDir, "COMMIT"); c != "" {
		b.CommitFull = c
		b.Commit = short(c)
	}
	// The origin remote, so the dashboard can turn the commit into a link. Same
	// best-effort rule as everything else here: no git, no origin, or an origin
	// this cannot make a browsable URL out of simply means no link. A REPO file
	// is the fallback for the same reason COMMIT is — the Docker build has no
	// .git to ask.
	if u, ok := runGit(ctx, sourceDir, "remote", "get-url", "origin"); ok {
		b.Repo = repoURL(u)
	}
	if b.Repo == "" {
		b.Repo = repoURL(readShortFile(sourceDir, "REPO"))
	}
	return b
}

// repoURL normalises a git remote into a browsable https URL, or returns "" if
// it cannot.
//
// Three forms arrive here: an https URL, an scp-style `git@host:owner/repo`, and
// an `ssh://git@host/owner/repo`. The last two are the ones a person actually
// pushes with, and neither is a URL a browser can follow, so both are rewritten.
//
// **Credentials are dropped, not carried through.** A remote of the form
// `https://token@github.com/owner/repo` is a real thing people have in build
// agents, and this string ends up in an anchor's href on a page other users can
// see. Stripping the userinfo is the whole reason this does not just return the
// input with `.git` trimmed.
func repoURL(remote string) string {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return ""
	}
	// scp-style: git@github.com:owner/repo.git — not parseable as a URL, so it
	// is converted before anything else looks at it.
	if !strings.Contains(remote, "://") {
		if at := strings.Index(remote, "@"); at >= 0 {
			if colon := strings.Index(remote[at:], ":"); colon >= 0 {
				host := remote[at+1 : at+colon]
				path := remote[at+colon+1:]
				remote = "ssh://" + host + "/" + strings.TrimPrefix(path, "/")
			}
		}
	}
	u, err := url.Parse(remote)
	if err != nil || u.Host == "" || u.Path == "" || u.Path == "/" {
		return ""
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
		// Every one of these names the same web-visible repository over https.
	default:
		return ""
	}
	return (&url.URL{
		Scheme: "https",
		Host:   u.Hostname(), // drops both userinfo and any port
		Path:   strings.TrimSuffix(u.Path, ".git"),
	}).String()
}

func short(full string) string {
	if len(full) > 9 {
		return full[:9]
	}
	return full
}

// readShortFile returns the trimmed first line of a named file in dir, or "" if
// there is none. A length cap keeps a stray large or binary file from becoming a
// nonsense badge.
func readShortFile(dir, name string) string {
	blob, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	line := blob
	if i := bytes.IndexByte(blob, '\n'); i >= 0 {
		line = blob[:i]
	}
	v := strings.TrimSpace(string(line))
	if len(v) > 64 {
		return ""
	}
	return v
}

// gitCommit returns the full HEAD hash and whether the tree has uncommitted
// changes to tracked files. ok is false when the directory is not a git
// checkout, git is not installed, or anything else goes wrong.
func gitCommit(ctx context.Context, dir string) (full string, dirty, ok bool) {
	full, ok = runGit(ctx, dir, "rev-parse", "HEAD")
	if !ok || full == "" {
		return "", false, false
	}
	// -uno: ignore untracked files (node_modules, editor droppings). A build is
	// "dirty" only if a tracked file was modified, which is what a reader of the
	// badge cares about.
	status, statusOK := runGit(ctx, dir, "status", "--porcelain", "-uno")
	dirty = statusOK && status != ""
	return full, dirty, true
}

func runGit(ctx context.Context, dir string, args ...string) (string, bool) {
	full := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	var out bytes.Buffer
	cmd.Stdout = &out
	// git chatters on stderr for the not-a-repository case; that is an expected
	// outcome here, not something to surface.
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return strings.TrimSpace(out.String()), true
}

// writeBuildInfo captures and persists an app's build metadata to
// runtime/apps/<name>/build.json. Best-effort: a failure here is noted in the
// build log but never fails the build, because a missing badge is a cosmetic
// loss and a failed build is not.
func (t *task) writeBuildInfo(ctx context.Context) {
	t.buildInfo = captureAppBuild(ctx, t.cfg.SourceDir(t.app))
	// The forge is declared, not discovered: nothing about a remote's hostname
	// says which software is behind it. It is carried into build.json so the
	// gateway can shape the commit link without reading apps.json for it.
	t.buildInfo.Forge = string(t.app.Forge)
	if err := os.MkdirAll(t.cfg.AppRuntimeDir(t.app), 0o755); err != nil {
		fmt.Fprintf(t.out, "# build.json: could not create runtime dir: %v\n", err)
		return
	}
	if err := version.WriteAppBuild(t.cfg.AppBuildPath(t.app), t.buildInfo); err != nil {
		fmt.Fprintf(t.out, "# build.json: %v\n", err)
		return
	}
	if !t.buildInfo.Empty() {
		fmt.Fprintf(t.out, "# build.json: %s\n", t.buildInfo.Badge())
	}
}

// writeNotes renders the app's CHANGELOG.md (if any) to HTML for the
// dashboard's release-notes modal, and its README.md (if any) for the "About"
// modal beside it. No file means any previously rendered one is removed, so
// deleting a changelog removes the button — the dashboard only offers either
// when there is something to show.
func (t *task) writeNotes() {
	src := t.cfg.SourceDir(t.app)
	n, err := renderMarkdownTo(filepath.Join(src, "CHANGELOG.md"), t.cfg.AppRuntimeDir(t.app), t.cfg.AppChangelogPath(t.app))
	if err != nil {
		fmt.Fprintf(t.out, "# changelog.html: %v\n", err)
	} else if n > 0 {
		t.hasChangelog = true
		fmt.Fprintf(t.out, "# changelog.html: %d bytes from CHANGELOG.md\n", n)
	}
	n, err = renderMarkdownTo(filepath.Join(src, "README.md"), t.cfg.AppRuntimeDir(t.app), t.cfg.AppReadmePath(t.app))
	if err != nil {
		fmt.Fprintf(t.out, "# readme.html: %v\n", err)
	} else if n > 0 {
		t.hasReadme = true
		fmt.Fprintf(t.out, "# readme.html: %d bytes from README.md\n", n)
	}
}

// renderMarkdownTo converts one markdown file to HTML at out, creating outDir
// if it is missing, and returns the number of bytes written. A missing source
// is not an error: it deletes any previously rendered copy and returns 0, so
// removing the file removes the button rather than leaving a stale one behind.
//
// The out/outDir pair is what lets one function serve every caller — an app's
// changelog and README write into runtime/apps/<name>/, the gateway's changelog
// into the root of runtime/.
func renderMarkdownTo(srcFile, outDir, out string) (int, error) {
	md, err := os.ReadFile(srcFile)
	if err != nil {
		_ = os.Remove(out)
		return 0, nil
	}
	htmlOut := markdown.Render(string(md))
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(out, []byte(htmlOut), 0o644); err != nil {
		return 0, err
	}
	return len(htmlOut), nil
}

// writeGatewayInfo records muxxerr's own build metadata and release notes, the
// same way every app gets them.
//
// It reads the directory apps.json was loaded from and writes
// runtime/gateway.json plus runtime/changelog.html.
//
// **That directory is usually the gateway's repository root, and is not
// guaranteed to be.** `-config` exists precisely so apps.json can live
// somewhere else, and when it does there is no CHANGELOG.md beside it — so the
// footer's version becomes plain text with nothing to open, and a previously
// rendered changelog is removed as stale. That is the correct outcome for a
// config that genuinely has no release notes, and a baffling one if you did not
// expect it, so it says so in the build log rather than happening quietly.
//
// Two things it deliberately does NOT do:
//
//   - It does not record a version. The gateway's version is the string embedded
//     from internal/version/VERSION at compile time, and a second source that
//     could disagree with it is exactly the bug this avoids. Only the commit,
//     the build time and the repository URL come from here.
//   - It does not fail the build. A gateway with no release-notes link is a
//     cosmetic loss; a failed build over one is not.
//
// This runs on every invocation, including `-only <app>`, because it describes
// the gateway rather than any app.
func writeGatewayInfo(ctx context.Context, cfg *config.Config) {
	b := captureAppBuild(ctx, cfg.Dir)
	b.Version = "" // see above: the embedded VERSION is the only source
	b.Forge = string(cfg.Site.Forge)
	if err := os.MkdirAll(filepath.Dir(cfg.GatewayBuildPath()), 0o755); err != nil {
		slog.Warn("gateway build info", "error", err)
		return
	}
	if err := version.WriteAppBuild(cfg.GatewayBuildPath(), b); err != nil {
		slog.Warn("gateway build info", "error", err)
		return
	}
	n, err := renderMarkdownTo(filepath.Join(cfg.Dir, "CHANGELOG.md"), filepath.Dir(cfg.GatewayChangelogPath()), cfg.GatewayChangelogPath())
	if err != nil {
		slog.Warn("gateway changelog", "error", err)
	} else if n == 0 {
		slog.Info("no CHANGELOG.md beside apps.json; the footer version will not open release notes",
			"looked_in", cfg.Dir)
	}
}
