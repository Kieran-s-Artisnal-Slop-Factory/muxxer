// Tests for the loader, which until now had none.
//
// The defaulting table in applyDefaults is the most load-bearing behaviour in
// the system — it is what decides that a static app has no database, that an
// app with no `kind` is a sync app, and that every frontend is built with the
// sentinel — and every one of those facts was pinned by nothing. These tests
// pin the ones other packages read as guarantees.
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// write puts an apps.json in a temp dir and loads it, returning the config or
// the error. Loading through the real Load is deliberate: applyDefaults and
// Validate are only ever reached that way, and a test that called them directly
// could pass while the wiring between them was broken.
func load(t *testing.T, body string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "apps.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func mustLoad(t *testing.T, body string) *Config {
	t.Helper()
	c, err := load(t, body)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return c
}

func TestDefaultsForASyncApp(t *testing.T) {
	c := mustLoad(t, `{"apps":[{"name":"readerr","source":"../readerr"}]}`)
	a := c.Apps[0]

	// An omitted kind is a sync app. The larger behaviour, not the smaller —
	// see docs/dev/the-kinds-system.md on why that is the right default and
	// what it costs.
	if a.Kind != KindSync {
		t.Errorf("kind = %q, want %q for an app that omitted it", a.Kind, KindSync)
	}
	for _, tc := range []struct{ name, got, want string }{
		{"title", a.Title, "readerr"}, // falls back to the name
		{"backend_dir", a.BackendDir, "backend"},
		{"frontend_dir", a.FrontendDir, "frontend"},
		{"health_path", a.HealthPath, "/healthz"},
		{"db_file", a.DBFile, "readerr.db"},
		{"base_placeholder", a.BasePlaceholder, DefaultPlaceholder},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	if want := []string{"/sync/", "/healthz", "/backup"}; strings.Join(a.APIPrefixes, ",") != strings.Join(want, ",") {
		t.Errorf("api_prefixes = %v, want %v", a.APIPrefixes, want)
	}
	if c.Site.SessionTTL.D() != 30*24*time.Hour {
		t.Errorf("session_ttl = %v, want 30 days", c.Site.SessionTTL.D())
	}
}

// The other half of the same table, and the half other packages depend on:
// nothing sync-only is defaulted for a static app. instanceinfo, export.go and
// the SQL console all treat a non-empty DBFile as "there is a database here".
func TestNoSyncDefaultsForAStaticApp(t *testing.T) {
	c := mustLoad(t, `{"apps":[{"name":"notes","kind":"static","source":"../notes"}]}`)
	a := c.Apps[0]

	if a.BackendDir != "" || a.HealthPath != "" || a.DBFile != "" || a.APIPrefixes != nil {
		t.Errorf("static app picked up sync defaults: backend_dir=%q health_path=%q db_file=%q api_prefixes=%v",
			a.BackendDir, a.HealthPath, a.DBFile, a.APIPrefixes)
	}
	// Both kinds are built, so both are defaulted here.
	if a.FrontendDir != "frontend" || a.BasePlaceholder != DefaultPlaceholder {
		t.Errorf("static app missed a shared default: frontend_dir=%q base_placeholder=%q",
			a.FrontendDir, a.BasePlaceholder)
	}
}

func TestValidateRejectsUnknownKindAndForge(t *testing.T) {
	_, err := load(t, `{"apps":[{"name":"a","source":"../a","kind":"magic","forge":"sourcehut"}]}`)
	if err == nil {
		t.Fatal("load succeeded with an unknown kind and forge")
	}
	msg := err.Error()
	// Validate reports every problem rather than the first, so both must appear.
	for _, want := range []string{"kind must be", "unknown forge", `"sourcehut"`, `"gitea"`, `"local"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("error is missing %q:\n%s", want, msg)
		}
	}
}

func TestValidateRejectsAnUnknownSiteForge(t *testing.T) {
	_, err := load(t, `{"site":{"forge":"bitbucket"},"apps":[{"name":"a","source":"../a"}]}`)
	if err == nil || !strings.Contains(err.Error(), "site: unknown forge") {
		t.Fatalf("site forge not validated, err = %v", err)
	}
}

func TestEveryNamedForgeLoads(t *testing.T) {
	for _, f := range Forges {
		body := `{"apps":[{"name":"a","source":"../a","forge":"` + string(f) + `"}]}`
		c, err := load(t, body)
		if err != nil {
			t.Errorf("forge %q rejected: %v", f, err)
			continue
		}
		// Never defaulted: "" and "github" both mean GitHub, and collapsing them
		// here would lose the ability to tell "omitted" from "chosen".
		if c.Apps[0].Forge != f {
			t.Errorf("forge %q became %q", f, c.Apps[0].Forge)
		}
	}
	if !ValidForge(ForgeDefault) {
		t.Error("an omitted forge must be valid; it means github")
	}
}

// DisallowUnknownFields is what turns a mistyped key into a startup error that
// names it. It is per key NAME and knows nothing about kinds — a sync-only key
// on a static app parses cleanly and is then ignored.
func TestUnknownKeyIsRejectedButSyncOnlyKeysAreNot(t *testing.T) {
	_, err := load(t, `{"apps":[{"name":"a","source":"../a","frontent_dir":"x"}]}`)
	if err == nil || !strings.Contains(err.Error(), "frontent_dir") {
		t.Fatalf("a mistyped key should be a load error naming it, got %v", err)
	}
	if _, err := load(t, `{"apps":[{"name":"a","kind":"static","source":"../a","db_file":"x.db","always_on":true}]}`); err != nil {
		t.Fatalf("sync-only keys on a static app must load (and be ignored), got %v", err)
	}
}

func TestValidateRejectsReservedAndMalformedNames(t *testing.T) {
	for _, name := range []string{"admin", "Login", "has space", "", "tools"} {
		if _, err := load(t, `{"apps":[{"name":"`+name+`","source":"../a"}]}`); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
}
