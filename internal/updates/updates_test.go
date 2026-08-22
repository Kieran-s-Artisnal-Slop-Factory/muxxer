package updates

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"muxxerr/internal/config"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An "upstream" repository and a checkout of it, the way apps/ is laid out: the
// config's Dir is the gateway root, the app's source is a directory under it.
func setup(t *testing.T) (cfg *config.Config, app *config.App, upstream, checkout string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	upstream = filepath.Join(root, "upstream")
	os.MkdirAll(upstream, 0o755)
	git(t, upstream, "init", "-q", "-b", "main")
	write(t, upstream, "CHANGELOG.md", "# 1.0.0\n\n- first\n")
	write(t, upstream, "VERSION", "1.0.0\n")
	git(t, upstream, "add", ".")
	git(t, upstream, "commit", "-q", "-m", "1.0.0")

	checkout = filepath.Join(root, "apps", "thing")
	os.MkdirAll(filepath.Dir(checkout), 0o755)
	git(t, root, "clone", "-q", upstream, checkout)
	// A submodule checkout is detached; make this one so too, to test the path
	// that matters.
	git(t, checkout, "checkout", "-q", "--detach")

	cfg = &config.Config{Dir: root, Apps: []config.App{{Name: "thing", Kind: config.KindSync, Source: "apps/thing"}}}
	return cfg, &cfg.Apps[0], upstream, checkout
}

func TestCheckUpToDateThenBehind(t *testing.T) {
	cfg, app, upstream, _ := setup(t)
	ctx := context.Background()

	r := Check(ctx, cfg, app)
	if r.State != UpToDate || r.BehindBy != 0 || r.Upstream != "origin/main" {
		t.Fatalf("fresh clone: %+v", r)
	}

	// Two commits land upstream, one of them a new changelog entry on top.
	write(t, upstream, "CHANGELOG.md", "# 1.1.0\n\n- a new thing\n- and another\n\n# 1.0.0\n\n- first\n")
	git(t, upstream, "commit", "-q", "-am", "1.1.0: the changelog")
	write(t, upstream, "README.md", "hi\n")
	git(t, upstream, "add", ".")
	git(t, upstream, "commit", "-q", "-m", "add a readme")

	r = Check(ctx, cfg, app)
	if r.State != Behind || r.BehindBy != 2 {
		t.Fatalf("after upstream commits: %+v", r)
	}
	if len(r.Commits) != 2 || !strings.HasSuffix(r.Commits[0], "add a readme") || !strings.HasSuffix(r.Commits[1], "1.1.0: the changelog") {
		t.Errorf("commits: %v", r.Commits)
	}
	if r.ChangelogNew != "# 1.1.0\n\n- a new thing\n- and another" || r.ChangelogWhole != "" {
		t.Errorf("new changelog entries = %q (whole %q)", r.ChangelogNew, r.ChangelogWhole)
	}
	if r.Local == "" || r.Remote == "" || r.Local == r.Remote {
		t.Errorf("hashes: %q %q", r.Local, r.Remote)
	}
	// The check fetched but did not move the checkout.
	if head := git(t, filepath.Join(cfg.Dir, "apps", "thing"), "rev-parse", "--short=9", "HEAD"); head != r.Local {
		t.Errorf("the check moved HEAD to %s", head)
	}
}

func TestCheckExplainsWhyItCannot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// Not a checkout at all.
	plain := filepath.Join(root, "apps", "plain")
	os.MkdirAll(plain, 0o755)
	cfg := &config.Config{Dir: root, Apps: []config.App{{Name: "plain", Source: "apps/plain"}}}
	if r := Check(ctx, cfg, &cfg.Apps[0]); r.State != Unknown || !strings.Contains(r.Reason, "not a git checkout") {
		t.Errorf("plain dir: %+v", r)
	}

	// A git+ source that muxbuild has never fetched.
	cfg2 := &config.Config{Dir: root, Site: config.Site{RuntimeDir: "runtime"}, Apps: []config.App{{Name: "remote", Source: "git+https://example.invalid/x.git"}}}
	if r := Check(ctx, cfg2, &cfg2.Apps[0]); r.State != Unknown || !strings.Contains(r.Reason, "not been fetched yet") {
		t.Errorf("unfetched remote: %+v", r)
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	// A checkout with no remote.
	lonely := filepath.Join(root, "apps", "lonely")
	os.MkdirAll(lonely, 0o755)
	git(t, lonely, "init", "-q")
	cfg3 := &config.Config{Dir: root, Apps: []config.App{{Name: "lonely", Source: "apps/lonely"}}}
	if r := Check(ctx, cfg3, &cfg3.Apps[0]); r.State != Unknown || !strings.Contains(r.Reason, "no origin remote") {
		t.Errorf("no remote: %+v", r)
	}

	// A remote that cannot be reached: the reason names the fetch, not a hang.
	gone := filepath.Join(root, "apps", "gone")
	os.MkdirAll(gone, 0o755)
	git(t, gone, "init", "-q")
	git(t, gone, "remote", "add", "origin", filepath.Join(root, "does-not-exist"))
	cfg4 := &config.Config{Dir: root, Apps: []config.App{{Name: "gone", Source: "apps/gone"}}}
	if r := Check(ctx, cfg4, &cfg4.Apps[0]); r.State != Unknown || !strings.Contains(r.Reason, "git fetch failed") {
		t.Errorf("unreachable remote: %+v", r)
	}
}

func TestNewEntries(t *testing.T) {
	ours := "# 1.0.0\n\n- first\n"
	cases := []struct {
		name, theirs, wantNew, wantWhole string
	}{
		{"unchanged", ours, "", ""},
		{"entries on top", "# 1.1.0\n\n- new\n\n" + ours, "# 1.1.0\n\n- new", ""},
		{"crlf upstream", "# 1.1.0\r\n\r\n- new\r\n\r\n# 1.0.0\r\n\r\n- first\r\n", "# 1.1.0\n\n- new", ""},
		{"top entry was dated, rest intact", "# 1.1.0\n\n- new\n\n# 1.0.0 August 1st\n\n- first, reworded\n", "", "# 1.1.0\n\n- new\n\n# 1.0.0 August 1st\n\n- first, reworded"},
	}
	for _, c := range cases {
		gotNew, gotWhole := NewEntries(c.theirs, ours)
		if gotNew != c.wantNew || gotWhole != c.wantWhole {
			t.Errorf("%s: NewEntries = (%q, %q), want (%q, %q)", c.name, gotNew, gotWhole, c.wantNew, c.wantWhole)
		}
	}
	if n, w := NewEntries("# 1.0.0\n\n- first\n", ""); n != "" || w != "# 1.0.0\n\n- first" {
		t.Errorf("no local changelog: (%q, %q)", n, w)
	}
	// The heading-alignment case: ours starts "# 0.2.0 (unreleased)" and theirs
	// dated it and added 0.3.0 on top — everything above the shared heading is
	// new. Here the shared heading must be exact, so use one that is.
	ours2 := "# 0.2.0\n\n- a\n"
	theirs2 := "# 0.3.0\n\n- b\n\n# 0.2.0\n\n- a, edited\n"
	if n, w := NewEntries(theirs2, ours2); n != "# 0.3.0\n\n- b" || w != "" {
		t.Errorf("heading alignment: (%q, %q)", n, w)
	}
}

func TestRedact(t *testing.T) {
	if got := redact("https://token@github.com/x/y.git"); got != "https://github.com/x/y.git" {
		t.Errorf("redact = %q", got)
	}
	if got := redact("git@github.com:x/y.git"); got != "git@github.com:x/y.git" {
		t.Errorf("scp form changed: %q", got)
	}
}
