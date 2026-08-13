package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A source directory with no git but with VERSION and COMMIT files is exactly
// the Docker case: .dockerignore drops .git, and CI writes the commit to a file.
// captureAppBuild must fall back to those files.
func TestCaptureAppBuildFileFallback(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "VERSION"), "2.3.1\n")
	writeFile(t, filepath.Join(dir, "COMMIT"), "abcdef1234567890\n")

	b := captureAppBuild(context.Background(), dir)
	if b.Version != "2.3.1" {
		t.Errorf("Version = %q, want 2.3.1", b.Version)
	}
	if b.Commit != "abcdef123" {
		t.Errorf("Commit = %q, want abcdef123 (short)", b.Commit)
	}
	if b.CommitFull != "abcdef1234567890" {
		t.Errorf("CommitFull = %q, want the full file contents", b.CommitFull)
	}
	if b.BuiltAt == "" {
		t.Error("BuiltAt is empty; it should always be stamped")
	}
}

// No version and no commit anywhere: an empty build, which the dashboard renders
// as no badge at all.
func TestCaptureAppBuildNothingAvailable(t *testing.T) {
	b := captureAppBuild(context.Background(), t.TempDir())
	if !b.Empty() {
		t.Fatalf("expected empty build, got %+v", b)
	}
}

func TestReadShortFileCaps(t *testing.T) {
	dir := t.TempDir()
	// Multi-line: only the first line, trimmed.
	writeFile(t, filepath.Join(dir, "VERSION"), "  1.0.0  \nignored second line\n")
	if got := readShortFile(dir, "VERSION"); got != "1.0.0" {
		t.Errorf("readShortFile = %q, want 1.0.0", got)
	}
	// Absurdly long first line is rejected rather than shown.
	long := make([]byte, 200)
	for i := range long {
		long[i] = 'x'
	}
	writeFile(t, filepath.Join(dir, "COMMIT"), string(long))
	if got := readShortFile(dir, "COMMIT"); got != "" {
		t.Errorf("readShortFile(overlong) = %q, want empty", got)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Normalising a git remote into something a browser can follow. The credential
// case is the one that matters: that string ends up in an href on a page other
// people can see.
func TestRepoURL(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"https as-is", "https://github.com/o/r", "https://github.com/o/r"},
		{"https with .git", "https://github.com/o/r.git", "https://github.com/o/r"},
		{"credentials are dropped", "https://ghp_secret@github.com/o/r.git", "https://github.com/o/r"},
		{"user:pass dropped", "https://user:pw@gitlab.example.com/o/r.git", "https://gitlab.example.com/o/r"},
		{"scp style", "git@github.com:o/r.git", "https://github.com/o/r"},
		{"scp style, nested path", "git@github.com:group/sub/r.git", "https://github.com/group/sub/r"},
		{"ssh url", "ssh://git@github.com/o/r.git", "https://github.com/o/r"},
		{"ssh url with port", "ssh://git@git.example.com:2222/o/r.git", "https://git.example.com/o/r"},
		{"git protocol", "git://github.com/o/r.git", "https://github.com/o/r"},
		{"http stays browsable", "http://git.local/o/r", "https://git.local/o/r"},
		{"empty", "", ""},
		{"no path", "https://github.com", ""},
		{"root path only", "https://github.com/", ""},
		{"local path is not a URL", "/srv/git/r", ""},
		{"file url", "file:///srv/git/r", ""},
	}
	for _, c := range cases {
		if got := repoURL(c.in); got != c.want {
			t.Errorf("%s: repoURL(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
