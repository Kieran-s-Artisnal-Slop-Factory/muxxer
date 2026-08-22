package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderMarkdownTo is what writes both changelog.html and readme.html. Pin the
// contract: a present file renders, an absent one removes a stale render.
func TestRenderMarkdownToWritesAndRemoves(t *testing.T) {
	src := t.TempDir()
	outDir := filepath.Join(t.TempDir(), "apps", "x")
	out := filepath.Join(outDir, "readme.html")

	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("# Hello\n\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := renderMarkdownTo(filepath.Join(src, "README.md"), outDir, out)
	if err != nil || n == 0 {
		t.Fatalf("renderMarkdownTo = %d, %v", n, err)
	}
	blob, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(blob), "<h1>Hello</h1>") {
		t.Fatalf("readme.html not written: %v\n%s", err, blob)
	}

	// Delete the source: the rendered copy must go too, so the dashboard drops
	// the button rather than showing last build's README.
	os.Remove(filepath.Join(src, "README.md"))
	if n, err := renderMarkdownTo(filepath.Join(src, "README.md"), outDir, out); err != nil || n != 0 {
		t.Fatalf("absent source: %d, %v", n, err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("stale readme.html survived the source's removal")
	}
}
