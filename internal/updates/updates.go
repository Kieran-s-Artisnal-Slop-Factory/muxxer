// Package updates answers one question an administrator asks of each app: is
// there a newer version upstream than the one built here, and what changed?
//
// It asks git, because git is what knows. An app's source is a checkout — a
// submodule under apps/, a local path, or the build cache of a git+ URL — with
// an origin remote; `git fetch` brings the remote's state down without moving
// anything, and comparing HEAD to the upstream branch says how far behind the
// checkout is. The new entries in the upstream CHANGELOG.md are then read
// straight out of the fetched objects (`git show <upstream>:CHANGELOG.md`), so
// the changes can be reviewed before anyone runs `git submodule update` or a
// rebuild. Nothing here writes to the checkout: a fetch updates remote-tracking
// refs and nothing else, and that is the whole of what this does to disk.
//
// Every step that can fail says why, because "could not check" with no reason
// is the one answer that helps nobody: no git on the box, not a checkout, no
// remote, no network, no upstream branch to compare against — each is a
// different thing to fix.
package updates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"muxxerr/internal/config"
)

// State is the one-word outcome.
type State string

const (
	// UpToDate means HEAD is the upstream tip (or ahead of it).
	UpToDate State = "up-to-date"
	// Behind means upstream has commits HEAD does not.
	Behind State = "behind"
	// Unknown means the check could not be made; Reason says why.
	Unknown State = "unknown"
)

// Result is one app's answer.
type Result struct {
	App       string
	State     State
	CheckedAt time.Time
	// Reason is set for Unknown: a sentence an operator can act on.
	Reason string
	// Local and Remote are short hashes; Upstream the ref compared against,
	// e.g. "origin/main".
	Local, Remote, Upstream string
	// Behind is how many upstream commits HEAD lacks; Commits lists them, newest
	// first, as "hash subject", capped at maxCommits.
	BehindBy int
	Commits  []string
	// ChangelogNew is the part of the upstream CHANGELOG.md that is not in the
	// local one — the entries to review — as markdown. Empty when upstream has no
	// changelog, or it is unchanged. ChangelogWhole is set instead when the two
	// could not be lined up (the local file was edited, say), so the reader gets
	// the whole upstream file rather than nothing.
	ChangelogNew   string
	ChangelogWhole string
}

// HasChangelog reports whether there is anything to read.
func (r Result) HasChangelog() bool { return r.ChangelogNew != "" || r.ChangelogWhole != "" }

const (
	maxCommits = 30
	// gitTimeout bounds one fetch. A remote that is down should cost a page
	// load a minute of waiting, not an hour.
	gitTimeout = 60 * time.Second
)

// Check inspects one app. It never returns an error: a failure to check is a
// Result with State Unknown and a Reason, because that is what the admin page
// shows and it is the common case for an offline box.
func Check(ctx context.Context, cfg *config.Config, app *config.App) Result {
	r := Result{App: app.Name, State: Unknown, CheckedAt: time.Now()}
	dir := cfg.SourceDir(app)

	if _, err := exec.LookPath("git"); err != nil {
		r.Reason = "git is not installed on the server, so there is no way to ask the repository"
		return r
	}
	if app.IsRemote() {
		if _, err := os.Stat(dir); err != nil {
			r.Reason = "the source has not been fetched yet — run muxbuild once and the checkout will be at " + dir
			return r
		}
	}
	if !isGitCheckout(dir) {
		r.Reason = fmt.Sprintf("%s is not a git checkout, so there is nothing to compare against", dir)
		return r
	}
	g := gitter{dir: dir}

	remote, ok := g.run(ctx, "remote", "get-url", "origin")
	if !ok || remote == "" {
		r.Reason = "the checkout has no origin remote to fetch from"
		return r
	}
	// Tags too, so a git+ source pinned to a tag can be compared to that tag.
	if out, ok := g.run(ctx, "fetch", "--quiet", "--tags", "origin"); !ok {
		r.Reason = "git fetch failed — the server may be offline, or " + redact(remote) + " unreachable: " + firstLine(out)
		return r
	}

	upstream, err := g.upstream(ctx, app)
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	r.Upstream = upstream

	local, ok := g.run(ctx, "rev-parse", "HEAD")
	if !ok || local == "" {
		r.Reason = "the checkout has no HEAD commit"
		return r
	}
	remoteHash, ok := g.run(ctx, "rev-parse", upstream)
	if !ok {
		r.Reason = "could not resolve " + upstream + " after fetching"
		return r
	}
	r.Local, r.Remote = short(local), short(remoteHash)

	count, ok := g.run(ctx, "rev-list", "--count", "HEAD.."+upstream)
	if !ok {
		r.Reason = "could not compare HEAD with " + upstream
		return r
	}
	n, _ := strconv.Atoi(strings.TrimSpace(count))
	r.BehindBy = n
	if n == 0 {
		r.State = UpToDate
		return r
	}
	r.State = Behind
	if log, ok := g.run(ctx, "log", "--format=%h %s", "-n", strconv.Itoa(maxCommits), "HEAD.."+upstream); ok && log != "" {
		r.Commits = strings.Split(log, "\n")
	}

	// The changelog at the upstream tip, minus the one we already have. The
	// local file is read from HEAD rather than the working tree, so an edit in
	// progress does not make the two fail to line up.
	theirs, ok := g.run(ctx, "show", upstream+":CHANGELOG.md")
	if !ok || strings.TrimSpace(theirs) == "" {
		return r
	}
	ours, _ := g.run(ctx, "show", "HEAD:CHANGELOG.md")
	r.ChangelogNew, r.ChangelogWhole = NewEntries(theirs, ours)
	return r
}

// NewEntries returns the part of theirs that precedes ours — the entries added
// on top — when ours is a suffix of theirs, which is what a changelog that only
// ever grows at the top looks like. When it is not (ours is empty, or an entry
// was edited), it returns the whole of theirs as the second value instead, so
// the caller can show everything rather than guess.
func NewEntries(theirs, ours string) (added, whole string) {
	t := normalise(theirs)
	o := normalise(ours)
	if o == "" {
		return "", t
	}
	if t == o {
		return "", ""
	}
	if strings.HasSuffix(t, o) {
		return strings.TrimSpace(t[:len(t)-len(o)]), ""
	}
	// The top of a changelog is sometimes rewritten — an "(unreleased)" heading
	// gets its date. Line the two up on the first heading ours and theirs share
	// and take everything above it.
	for _, line := range strings.Split(o, "\n") {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(t, "\n"+line+"\n"); i >= 0 {
			return strings.TrimSpace(t[:i]), ""
		}
		break // only the first heading counts; anything else is guessing
	}
	return "", t
}

func normalise(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(s)
}

// gitter runs git in one directory with the environment a non-interactive
// check needs: no credential prompts (a private remote without a key is a
// reason, not a hang), and a bounded lifetime.
type gitter struct{ dir string }

func (g gitter) run(ctx context.Context, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return msg, false
	}
	return strings.TrimSpace(out.String()), true
}

// upstream decides which ref HEAD is measured against.
//
// A branch with a tracking branch uses it. A detached HEAD — which is what every
// submodule checkout is — uses the remote's default branch if the clone recorded
// one, then main, then master. A git+ source pinned to a ref uses that ref:
// "origin/<ref>" if it is a branch there, the ref itself if it is a tag or
// commit, in which case "behind" means the pin has moved, which for a commit it
// never will.
func (g gitter) upstream(ctx context.Context, app *config.App) (string, error) {
	if app.IsRemote() {
		if rem, err := app.Remote(); err == nil && rem.Ref != "" {
			if _, ok := g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+rem.Ref); ok {
				return "origin/" + rem.Ref, nil
			}
			if _, ok := g.run(ctx, "rev-parse", "--verify", "--quiet", rem.Ref+"^{commit}"); ok {
				return rem.Ref, nil
			}
			return "", fmt.Errorf("the pinned ref %q is not a branch, tag or commit on origin", rem.Ref)
		}
	}
	if u, ok := g.run(ctx, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); ok && u != "" && u != "@{u}" {
		return u, nil
	}
	if ref, ok := g.run(ctx, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); ok && strings.HasPrefix(ref, "refs/remotes/") {
		return strings.TrimPrefix(ref, "refs/remotes/"), nil
	}
	for _, b := range []string{"origin/main", "origin/master"} {
		if _, ok := g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/"+b); ok {
			return b, nil
		}
	}
	return "", errors.New("could not tell which upstream branch to compare against — the checkout is detached and origin has neither a default branch, main nor master")
}

func isGitCheckout(dir string) bool {
	// .git is a directory for a clone and a file for a submodule.
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func short(h string) string {
	if len(h) > 9 {
		return h[:9]
	}
	return h
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// redact keeps a remote URL out of a message if it carries credentials; the
// page this ends up on is read by administrators, but a token in a flash is
// still a token in a flash.
func redact(remote string) string {
	if at := strings.Index(remote, "@"); at >= 0 && strings.Contains(remote, "://") {
		if i := strings.Index(remote, "://"); i >= 0 && i < at {
			return remote[:i+3] + remote[at+1:]
		}
	}
	return remote
}
