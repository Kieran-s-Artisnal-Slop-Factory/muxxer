package addapp

import (
	"encoding/json"
	"strings"
	"testing"

	"muxxerr/internal/config"
)

// A draft that validates here must load in the gateway. This is the test that
// keeps the two from drifting: it runs the produced block through the real
// config loader rather than eyeballing the JSON.
func TestGeneratedBlockLoadsInTheGateway(t *testing.T) {
	for _, d := range []*Draft{syncDraft(), staticDraft()} {
		if problems := d.Validate(); len(problems) != 0 {
			t.Fatalf("%s: draft did not validate: %v", d.Name, problems)
		}
		block, err := d.JSON()
		if err != nil {
			t.Fatal(err)
		}
		// The gateway parses with DisallowUnknownFields, so a key this tool
		// invents is a startup error rather than a warning — which is exactly
		// what this catches.
		var app config.App
		dec := json.NewDecoder(strings.NewReader(block))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&app); err != nil {
			t.Fatalf("%s: the block does not decode as a config.App: %v\n%s", d.Name, err, block)
		}
		if app.Name != d.Name || app.Kind != d.Kind {
			t.Errorf("%s: decoded to %+v", d.Name, app)
		}
	}
}

// A static app must not carry sync-only keys. They would parse and validate,
// then be silently ignored — so printing them would teach the reader something
// untrue about their own config.
func TestStaticBlockOmitsSyncOnlyKeys(t *testing.T) {
	block, err := staticDraft().JSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"db_file", "api_prefixes", "health_path", "backup_path", "always_on", "idle_timeout", "backend_dir", "env", "guarded_routes"} {
		if strings.Contains(block, `"`+unwanted+`"`) {
			t.Errorf("static block contains sync-only key %q:\n%s", unwanted, block)
		}
	}
	for _, want := range []string{`"kind": "static"`, `"frontend_dir": "."`, `"base_placeholder"`} {
		if !strings.Contains(block, want) {
			t.Errorf("static block is missing %q", want)
		}
	}
}

// Omitted-means-default keys are left out rather than written, so the block does
// not imply a choice nobody made.
func TestDefaultsAreOmittedFromTheBlock(t *testing.T) {
	d := syncDraft()
	d.Forge = config.ForgeGitHub // the default
	d.Framework = config.FrameworkDetect
	block, err := d.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(block, `"forge"`) {
		t.Error("forge github should be omitted; it is what an absent key means")
	}
	if strings.Contains(block, `"framework"`) {
		t.Error("framework detect should be omitted; it is what an absent key means")
	}

	d.Forge = config.ForgeGitea
	d.Framework = config.FrameworkSvelteKit
	block, _ = d.JSON()
	if !strings.Contains(block, `"forge": "gitea"`) || !strings.Contains(block, `"framework": "sveltekit"`) {
		t.Errorf("a chosen forge/framework must be written:\n%s", block)
	}
}

func TestValidateCatchesTheMistakesPeopleMake(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*Draft)
		field string
	}{
		{"reserved name", func(d *Draft) { d.Name = "admin" }, "name"},
		{"upper case name", func(d *Draft) { d.Name = "Notes" }, "name"},
		{"empty name", func(d *Draft) { d.Name = "" }, "name"},
		{"no repo for a submodule", func(d *Draft) { d.RepoURL = "" }, "repo_url"},
		{"credentials in the url", func(d *Draft) { d.RepoURL = "https://token@github.com/me/app.git" }, "repo_url"},
		{"unknown framework", func(d *Draft) { d.Framework = "nuxt" }, "framework"},
		{"unknown forge", func(d *Draft) { d.Forge = "bitbucket" }, "forge"},
		{"api prefix without a slash", func(d *Draft) { d.APIPrefixes = []string{"sync/"} }, "api_prefixes"},
		{"unparseable idle timeout", func(d *Draft) { d.IdleTimeout = "half an hour" }, "idle_timeout"},
		// The pairing that silently stops a background app overnight.
		{"always_on with a live idle timer", func(d *Draft) { d.AlwaysOn = true; d.IdleTimeout = "30m" }, "idle_timeout"},
		{"env var the supervisor owns", func(d *Draft) { d.Env = map[string]string{"DB_PATH": "/tmp/x.db"} }, "env"},
		{"guarded route with no param", func(d *Draft) {
			d.Guarded = []GuardedRoute{{Path: "/title", Policy: "block-private"}}
		}, "guarded_routes"},
		{"empty frontend dir", func(d *Draft) { d.FrontendDir = "" }, "frontend_dir"},
		{"base placeholder without a slash", func(d *Draft) { d.BasePlaceholder = "__MUX__" }, "base_placeholder"},
	}
	for _, c := range cases {
		d := syncDraft()
		c.mut(d)
		problems := d.Validate()
		found := false
		for _, p := range problems {
			if p.Field == c.field {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected a problem on %q, got %v", c.name, c.field, problems)
		}
	}
}

// always_on with idle_timeout "0s" is the correct pairing and must not warn.
func TestAlwaysOnWithZeroTimeoutIsFine(t *testing.T) {
	d := syncDraft()
	d.AlwaysOn = true
	d.IdleTimeout = "0s"
	for _, p := range d.Validate() {
		if p.Field == "idle_timeout" {
			t.Errorf("the correct always_on pairing was flagged: %s", p.Message)
		}
	}
}

func TestSourcePathAndCommands(t *testing.T) {
	sub := syncDraft()
	if got := sub.SourcePath(); got != "apps/notes" {
		t.Errorf("submodule source = %q, want apps/notes", got)
	}
	cmds := renderCommands(sub)
	if !strings.Contains(cmds, "git submodule add -b main https://github.com/me/notes.git apps/notes") {
		t.Errorf("submodule command missing or malformed:\n%s", cmds)
	}
	if !strings.Contains(cmds, "--init --recursive") {
		t.Error("the recursive init is what stops a nested submodule failing later")
	}
	if !strings.Contains(cmds, "muxbuild -only notes") {
		t.Error("commands should build just this app")
	}

	remote := syncDraft()
	remote.SourceKind = SourceRemote
	if got := remote.SourcePath(); got != "git+https://github.com/me/notes.git" {
		t.Errorf("remote source = %q", got)
	}
	remote.Ref = "v1.2.0"
	if got := remote.SourcePath(); got != "git+https://github.com/me/notes.git#v1.2.0" {
		t.Errorf("pinned remote source = %q", got)
	}
	if strings.Contains(renderCommands(remote), "git submodule add") {
		t.Error("a git+ source needs no submodule command")
	}

	// An unpinned remote is legal and worth warning about, since two builds a
	// week apart can then differ.
	unpinned := syncDraft()
	unpinned.SourceKind = SourceRemote
	if !strings.Contains(renderCommands(unpinned), "unpinned") {
		t.Error("an unpinned git+ source should say so")
	}

	local := syncDraft()
	local.SourceKind = SourceLocal
	local.Source = "../notes"
	if got := local.SourcePath(); got != "../notes" {
		t.Errorf("local source = %q", got)
	}
	if strings.Contains(renderCommands(local), "git submodule add") {
		t.Error("a local path needs no submodule command")
	}
}

func renderCommands(d *Draft) string {
	var b strings.Builder
	for _, c := range d.Commands() {
		b.WriteString(c.Run + "\n" + c.Why + "\n" + c.Note + "\n")
	}
	return b.String()
}

func syncDraft() *Draft {
	d := NewDraft()
	d.Name = "notes"
	d.Title = "Notes"
	d.Description = "Notes, synced."
	d.RepoURL = "https://github.com/me/notes.git"
	d.Framework = config.FrameworkAstro
	return d
}

func staticDraft() *Draft {
	d := syncDraft()
	d.Kind = config.KindStatic
	d.FrontendDir = "."
	return d
}
