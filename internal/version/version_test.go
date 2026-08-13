package version

import (
	"path/filepath"
	"testing"
)

func TestGatewayVersionFromEmbeddedFile(t *testing.T) {
	// The VERSION file next to this package is the single source of truth. If it
	// is ever emptied, "dev" is the floor rather than "".
	if got := GatewayVersion(); got == "" {
		t.Fatal("GatewayVersion() is empty; it must never be")
	}
}

func TestGatewayLabelIncludesVersion(t *testing.T) {
	label := GatewayLabel()
	if label == "" || label[0] != 'v' {
		t.Fatalf("GatewayLabel() = %q, want a v-prefixed version", label)
	}
}

func TestBannerMentionsName(t *testing.T) {
	b := Banner()
	if !contains(b, "muxxerr") {
		t.Fatalf("Banner() does not name muxxerr:\n%s", b)
	}
}

func TestAppBuildBadge(t *testing.T) {
	cases := []struct {
		name string
		b    AppBuild
		want string
		empt bool
	}{
		{"both", AppBuild{Version: "1.4.0", Commit: "3035d7f2a"}, "1.4.0 · 3035d7f2a", false},
		{"commit only", AppBuild{Commit: "3035d7f2a"}, "3035d7f2a", false},
		{"version only", AppBuild{Version: "1.4.0"}, "1.4.0", false},
		{"verbatim v", AppBuild{Version: "v2.0"}, "v2.0", false},
		{"date version", AppBuild{Version: "2024-06"}, "2024-06", false},
		{"dirty", AppBuild{Commit: "abc1234"}, "abc1234", false},
		{"dirty flag", AppBuild{Version: "1.0", Commit: "abc1234", Dirty: true}, "1.0 · abc1234-dirty", false},
		{"empty", AppBuild{}, "", true},
		{"builtAt only is still empty", AppBuild{BuiltAt: "2026-01-01T00:00:00Z"}, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.b.Badge(); got != c.want {
				t.Errorf("Badge() = %q, want %q", got, c.want)
			}
			if got := c.b.Empty(); got != c.empt {
				t.Errorf("Empty() = %v, want %v", got, c.empt)
			}
		})
	}
}

func TestAppBuildTooltip(t *testing.T) {
	b := AppBuild{CommitFull: "3035d7f2a6b191fc", Dirty: true, BuiltAt: "2026-07-22T16:07:08Z"}
	got := b.Tooltip()
	for _, want := range []string{"commit 3035d7f2a6b191fc", "uncommitted changes", "built 2026-07-22T16:07:08Z"} {
		if !contains(got, want) {
			t.Errorf("Tooltip() = %q, missing %q", got, want)
		}
	}
}

func TestReadWriteAppBuildRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "build.json")
	in := AppBuild{Version: "1.4.0", Commit: "3035d7f2a", CommitFull: "3035d7f2a6b191fc", Dirty: true, BuiltAt: "2026-07-22T16:07:08Z"}
	if err := WriteAppBuild(path, in); err != nil {
		t.Fatalf("WriteAppBuild: %v", err)
	}
	out := ReadAppBuild(path)
	if out != in {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", out, in)
	}
}

func TestReadAppBuildMissingIsZero(t *testing.T) {
	// A missing or malformed file must be the zero value, never an error, so the
	// dashboard simply shows no badge.
	if b := ReadAppBuild(filepath.Join(t.TempDir(), "nope.json")); !b.Empty() {
		t.Fatalf("ReadAppBuild(missing) = %+v, want empty", b)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// The commit link in the release-notes modal. The interesting cases are the
// ones that must NOT produce a link: an ssh remote that was never normalised,
// and a build with no commit at all.
func TestCommitURL(t *testing.T) {
	cases := []struct {
		name string
		b    AppBuild
		want string
	}{
		{"full hash preferred", AppBuild{Repo: "https://github.com/o/r", Commit: "abc1234", CommitFull: "abc1234def"}, "https://github.com/o/r/tree/abc1234def"},
		{"short hash when that is all there is", AppBuild{Repo: "https://github.com/o/r", Commit: "abc1234"}, "https://github.com/o/r/tree/abc1234"},
		{"trailing slash on the repo", AppBuild{Repo: "https://github.com/o/r/", CommitFull: "abc"}, "https://github.com/o/r/tree/abc"},
		{"no repo", AppBuild{CommitFull: "abc"}, ""},
		{"no commit", AppBuild{Repo: "https://github.com/o/r"}, ""},
		{"unnormalised ssh remote is not a link", AppBuild{Repo: "git@github.com:o/r.git", CommitFull: "abc"}, ""},
		{"file url is not a link", AppBuild{Repo: "file:///srv/r", CommitFull: "abc"}, ""},

		// Per-forge URL shapes. Getting one wrong 404s on a host the reader has
		// no reason to doubt, which is why each is pinned rather than assumed.
		{"github, named", AppBuild{Repo: "https://github.com/o/r", CommitFull: "abc", Forge: "github"}, "https://github.com/o/r/tree/abc"},
		{"gitlab keeps its /-/ separator", AppBuild{Repo: "https://gitlab.com/g/s/r", CommitFull: "abc", Forge: "gitlab"}, "https://gitlab.com/g/s/r/-/tree/abc"},
		{"gitea", AppBuild{Repo: "https://git.example.com/o/r", CommitFull: "abc", Forge: "gitea"}, "https://git.example.com/o/r/src/commit/abc"},
		{"forgejo matches gitea", AppBuild{Repo: "https://code.example.com/o/r", CommitFull: "abc", Forge: "forgejo"}, "https://code.example.com/o/r/src/commit/abc"},
		{"case is not significant", AppBuild{Repo: "https://gitlab.com/o/r", CommitFull: "abc", Forge: "GitLab"}, "https://gitlab.com/o/r/-/tree/abc"},
		{"local never links", AppBuild{Repo: "https://example.com/o/r", CommitFull: "abc", Forge: "local"}, ""},
		{"an unknown forge refuses to guess", AppBuild{Repo: "https://example.com/o/r", CommitFull: "abc", Forge: "sourcehut"}, ""},
	}
	for _, c := range cases {
		if got := c.b.CommitURL(); got != c.want {
			t.Errorf("%s: CommitURL() = %q, want %q", c.name, got, c.want)
		}
	}
}

// The build date, as prose. Ordinals are the whole reason this is not a call to
// time.Format, and the teens are the whole reason ordinals are not a switch on
// the last digit.
func TestBuiltOn(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2026-07-22T10:00:00Z", "July 22nd"},
		{"2026-07-01T10:00:00Z", "July 1st"},
		{"2026-07-03T10:00:00Z", "July 3rd"},
		{"2026-07-04T10:00:00Z", "July 4th"},
		{"2026-07-11T10:00:00Z", "July 11th"}, // not 11st
		{"2026-07-12T10:00:00Z", "July 12th"}, // not 12nd
		{"2026-07-13T10:00:00Z", "July 13th"}, // not 13rd
		{"2026-07-21T10:00:00Z", "July 21st"},
		{"2026-07-23T10:00:00Z", "July 23rd"},
		{"2026-07-31T10:00:00Z", "July 31st"},
	}
	for _, c := range cases {
		// Rendered in local time, so assert on the parts that cannot shift: a
		// timestamp at 10:00 UTC is the same calendar day in every zone this
		// runs in.
		got := AppBuild{BuiltAt: c.in}.BuiltOn()
		if !contains(got, c.want) || !contains(got, "2026") {
			t.Errorf("BuiltOn(%s) = %q, want it to contain %q and the year", c.in, got, c.want)
		}
	}
	// No timestamp, or one that does not parse: no line at all rather than a
	// wrong one.
	for _, bad := range []string{"", "not a time", "2026-07-22"} {
		if got := (AppBuild{BuiltAt: bad}).BuiltOn(); got != "" {
			t.Errorf("BuiltOn(%q) = %q, want empty", bad, got)
		}
	}
}
