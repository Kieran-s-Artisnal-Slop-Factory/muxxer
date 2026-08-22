package web

import (
	"html/template"
	"strings"
	"testing"
)

// The dashboard badge is the whole point of the app-build feature, so pin that
// it renders when there is build info and — just as important — leaves the card
// untouched when there is not.
func TestChooserRendersBuildBadge(t *testing.T) {
	tmpl, err := template.New("chooser").Funcs(funcs).
		ParseFS(templateFS, "templates/layout.html", "templates/chooser.html")
	if err != nil {
		t.Fatalf("parse chooser: %v", err)
	}

	v := chooserView{
		Page:     PageData{Title: "Your apps", SiteName: "Muxxerr"},
		Username: "alice",
		Installed: []installedApp{{
			Name: "readerr", Title: "Readerr", Description: "Reading list",
			URL: "/alice/readerr/", Running: true, Added: "1 Jan 2026", Size: "1 KB",
			Build: "1.4.0 · 3035d7f2a", BuildTitle: "commit 3035d7f2a6b1",
			Notes: &releaseNotes{Kind: "notes", Label: "release notes", ID: "readerr", Title: "Readerr",
				HTML: template.HTML("<h1>1.4.0</h1>\n<ul>\n<li>a change</li>\n</ul>\n")},
		}},
		Available: []availableApp{{
			Name: "workoutt", Title: "Workoutt", Description: "Workouts",
			Build: "2a516fce8", BuildTitle: "commit 2a516fce80a4",
		}},
	}

	render := func() string {
		var buf strings.Builder
		if err := tmpl.ExecuteTemplate(&buf, "layout", v); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}

	out := render()
	for _, want := range []string{
		`class="build-badge"`,
		"1.4.0 · 3035d7f2a", // installed card badge
		"2a516fce8",         // available item badge
		`title="commit 3035d7f2a6b1"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered dashboard is missing %q", want)
		}
	}

	// No build info → no badge, card unchanged.
	v.Installed[0].Build = ""
	v.Available[0].Build = ""
	if strings.Contains(render(), "build-badge") {
		t.Error("badge rendered even though Build was empty")
	}
}

// A static app's card must not offer Logs, Explore database or Download data.
// All three 404 for an app with no child process and no database, and the last
// one is the one that matters: "Download data" on a card that stores everything
// in the browser reads as a backup that exists.
func TestChooserHidesDatabaseLinksForStaticApps(t *testing.T) {
	tmpl, err := template.New("chooser").Funcs(funcs).
		ParseFS(templateFS, "templates/layout.html", "templates/chooser.html")
	if err != nil {
		t.Fatalf("parse chooser: %v", err)
	}
	v := chooserView{
		Page:     PageData{Title: "Your apps", SiteName: "Muxxerr"},
		Username: "alice",
		Installed: []installedApp{
			{
				Name: "readerr", Title: "Readerr", URL: "/alice/readerr/",
				Size: "1 KB", LogsURL: "/apps/readerr/logs",
				ExploreURL: "/tools/sqlite?app=readerr",
				ExportURL:  "/apps/readerr/export",
			},
			{
				Name: "local-sync-template", Title: "Local Sync Template",
				URL: "/alice/local-sync-template/", Size: "no database",
			},
		},
	}
	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "layout", v); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()

	// The sync card keeps all three.
	for _, want := range []string{
		`href="/apps/readerr/logs"`,
		`href="/tools/sqlite?app=readerr"`,
		`href="/apps/readerr/export"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sync card lost %q", want)
		}
	}
	// The static card gets none of them, and is still on the page.
	for _, unwanted := range []string{
		"/apps/local-sync-template/logs",
		"app=local-sync-template",
		"/apps/local-sync-template/export",
	} {
		if strings.Contains(out, unwanted) {
			t.Errorf("static card offers %q, which is a dead end", unwanted)
		}
	}
	if !strings.Contains(out, "Local Sync Template") || !strings.Contains(out, "no database") {
		t.Error("static card should still render, with its database line reading 'no database'")
	}
	// Remove is per-app and has nothing to do with kind, so it stays.
	if !strings.Contains(out, `action="/apps/local-sync-template/remove"`) {
		t.Error("static card lost its Remove form")
	}
}

func TestChooserRendersReleaseNotesDialog(t *testing.T) {
	tmpl, err := template.New("chooser").Funcs(funcs).
		ParseFS(templateFS, "templates/layout.html", "templates/chooser.html")
	if err != nil {
		t.Fatalf("parse chooser: %v", err)
	}
	v := chooserView{
		Page:     PageData{Title: "Your apps", SiteName: "Muxxerr"},
		Username: "alice",
		Installed: []installedApp{{
			Name: "readerr", Title: "Readerr", URL: "/alice/readerr/",
			Notes: &releaseNotes{
				Kind: "notes", Label: "release notes", ID: "readerr", Title: "Readerr",
				Built: "July 22nd, 2026", Commit: "fd8dc21f2",
				CommitURL: "https://github.com/example/readerr/tree/fd8dc21f27f69417db07fd0f1e08390e129ceb4b",
				HTML:      template.HTML("<h1>1.4.0</h1>\n<ul>\n<li>a change</li>\n</ul>\n"),
			},
		}},
	}
	render := func() string {
		var buf strings.Builder
		if err := tmpl.ExecuteTemplate(&buf, "layout", v); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}

	out := render()
	for _, want := range []string{
		`data-open-dialog="notes-readerr"`,                    // the trigger button
		`<dialog class="changelog-dialog" id="notes-readerr"`, // the modal
		`<li>a change</li>`,                                   // the rendered changelog HTML, unescaped
		`method="dialog"`,                                     // the no-JS close button
		"Built July 22nd, 2026",                               // the build line, as prose
		`class="build-chip"`,                                  // the commit chip
		`href="https://github.com/example/readerr/tree/fd8dc21f27f69417db07fd0f1e08390e129ceb4b"`,
		`rel="noopener noreferrer"`, // it leaves the gateway, so it leaves safely
	} {
		if !strings.Contains(out, want) {
			t.Errorf("release-notes modal missing %q", want)
		}
	}

	// No changelog → no trigger button and no dialog element. (Check the actual
	// markup, not the bare class name, which also appears in the always-present
	// wiring script.)
	v.Installed[0].Notes = nil
	out = render()
	if strings.Contains(out, `data-open-dialog="notes-`) ||
		strings.Contains(out, `<dialog class="changelog-dialog"`) {
		t.Error("release-notes UI rendered even though there was no changelog")
	}
}

// The About button is the release-notes modal with the README in it, so it must
// get its own dialog id — an app with both would otherwise open whichever came
// first — and it must appear in both sections, because the list of apps you do
// not have yet is where "what is this?" matters most.
func TestChooserRendersAboutDialogInBothSections(t *testing.T) {
	tmpl, err := template.New("chooser").Funcs(funcs).
		ParseFS(templateFS, "templates/layout.html", "templates/chooser.html")
	if err != nil {
		t.Fatalf("parse chooser: %v", err)
	}
	about := func(id, title string) *releaseNotes {
		return &releaseNotes{Kind: "about", Label: "about", ID: id, Title: title,
			HTML: template.HTML("<h1>" + title + "</h1>\n<p>What it is.</p>\n")}
	}
	v := chooserView{
		Page:     PageData{Title: "Your apps", SiteName: "Muxxerr"},
		Username: "alice",
		Installed: []installedApp{{
			Name: "readerr", Title: "Readerr", URL: "/alice/readerr/",
			Notes: &releaseNotes{Kind: "notes", Label: "release notes", ID: "readerr", Title: "Readerr",
				HTML: template.HTML("<ul><li>a change</li></ul>")},
			About: about("readerr", "Readerr"),
		}},
		Available: []availableApp{{
			Name: "workoutt", Title: "Workoutt", About: about("workoutt", "Workoutt"),
		}},
	}
	render := func() string {
		var buf strings.Builder
		if err := tmpl.ExecuteTemplate(&buf, "layout", v); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	out := render()
	for _, want := range []string{
		// installed card: both buttons, both dialogs, distinct ids
		`data-open-dialog="notes-readerr"`,
		`data-open-dialog="about-readerr"`,
		`<dialog class="changelog-dialog" id="notes-readerr"`,
		`<dialog class="changelog-dialog" id="about-readerr"`,
		`Readerr &mdash; about</h2>`,
		`Readerr &mdash; release notes</h2>`,
		// available item: About without release notes
		`data-open-dialog="about-workoutt"`,
		`<dialog class="changelog-dialog" id="about-workoutt"`,
		`<p>What it is.</p>`,
		`aria-label="Close about"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dashboard is missing %q", want)
		}
	}
	if strings.Contains(out, `data-open-dialog="notes-workoutt"`) {
		t.Error("an app with no changelog grew a release-notes button")
	}

	// No README → no About anywhere; the release-notes button is unaffected.
	v.Installed[0].About = nil
	v.Available[0].About = nil
	out = render()
	if strings.Contains(out, `data-open-dialog="about-`) || strings.Contains(out, `id="about-`) {
		t.Error("About UI rendered even though there was no README")
	}
	if !strings.Contains(out, `data-open-dialog="notes-readerr"`) {
		t.Error("removing the README took the release-notes button with it")
	}
}
