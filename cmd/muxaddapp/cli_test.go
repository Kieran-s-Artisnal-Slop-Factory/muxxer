package main

import (
	"strings"
	"testing"
)

// Enter-through-everything must produce a working sync app, because that is
// what a first-time user does. Empty lines take every default.
func TestCLIDefaultsProduceAValidSyncApp(t *testing.T) {
	// Everything blank except the two questions that cannot have a default: the
	// name, and the repository URL. That is the shortest real run.
	answers := strings.Join([]string{
		"readerr", "", "", "", // name, title, description, forge
		"", "https://github.com/me/readerr.git", "", // source kind, repo url, branch
		"", "", "", "", // kind, framework, frontend dir, backend dir
		"", "", "", // api paths, health path, db file
		"n", "", // background work? then the idle timeout it asks for instead
		"n", "n", // env var? guarded route?
		"n", // review: change something?
	}, "\n") + "\n"
	var out strings.Builder
	if err := runCLI(strings.NewReader(answers), &out); err != nil {
		t.Fatalf("runCLI: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		`"name": "readerr"`,
		`"kind": "sync"`,
		`"source": "apps/readerr"`,
		`"db_file": "readerr.db"`,
		"git submodule add",
		"muxbuild -only readerr",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q", want)
		}
	}
	// A default run must not print a problem list; if it does, the defaults are
	// not a valid app and every new user starts from a broken one.
	if strings.Contains(got, "problem(s)") {
		t.Errorf("the default draft reported problems:\n%s", got)
	}
}

// The static path must skip the backend questions entirely. Asking them and
// discarding the answers would be worse than not asking: it implies a static app
// has an idle timeout.
func TestCLIStaticSkipsBackendQuestions(t *testing.T) {
	answers := strings.Join([]string{
		"notes",                            // name
		"Notes",                            // title
		"Offline-only notes.",              // description
		"gitea",                            // forge
		"submodule",                        // source kind
		"https://git.example.com/me/n.git", // repo url
		"master",                           // branch
		"static",                           // kind
		"astro",                            // framework
		".",                                // frontend dir
		"n",                                // review: change something?
	}, "\n") + "\n"
	var out strings.Builder
	if err := runCLI(strings.NewReader(answers), &out); err != nil {
		t.Fatalf("runCLI: %v", err)
	}
	got := out.String()
	for _, unwanted := range []string{"API paths", "Health path", "Database filename", "Idle timeout", "environment variable"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("a static app was asked about %q", unwanted)
		}
	}
	for _, want := range []string{`"kind": "static"`, `"forge": "gitea"`, `"frontend_dir": "."`, "-b master"} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q", want)
		}
	}
}

// Choosing sveltekit must print what the app itself has to provide, because
// muxbuild cannot impose the base path on it and the build fails later if the
// app does not cooperate.
func TestCLISvelteKitPrintsTheAppSideContract(t *testing.T) {
	answers := strings.Join([]string{
		"notes", "Notes", "d", "github", "submodule", "https://github.com/me/n.git", "main",
		"static", "sveltekit", ".", "n",
	}, "\n") + "\n"
	var out strings.Builder
	if err := runCLI(strings.NewReader(answers), &out); err != nil {
		t.Fatalf("runCLI: %v", err)
	}
	got := out.String()
	for _, want := range []string{"BASE_PATH", "OUT_DIR", "trailingSlash", "relative: false", "prerender"} {
		if !strings.Contains(got, want) {
			t.Errorf("the SvelteKit notice is missing %q", want)
		}
	}
}

// A reserved name is the failure people hit first, and it must be caught before
// anything is printed rather than at gateway startup.
func TestCLIReportsAReservedName(t *testing.T) {
	answers := "admin\n" + strings.Repeat("\n", 40) + "n\ny\n"
	var out strings.Builder
	if err := runCLI(strings.NewReader(answers), &out); err != nil {
		t.Fatalf("runCLI: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "reserved") {
		t.Errorf("a reserved name was not reported:\n%s", got)
	}
}

// The background-work question is the one that decides always_on, and getting
// it wrong is a bug found at 6am. Answering yes must set both halves.
func TestCLIBackgroundWorkSetsBothHalves(t *testing.T) {
	answers := strings.Join([]string{
		"workoutt", "Workoutt", "d", "github", "submodule", "https://github.com/me/w.git", "main",
		"sync", "astro", "frontend", "backend",
		"/sync/, /healthz, /backup", // api paths
		"/healthz",                  // health path
		"workoutt.db",               // db file
		"y",                         // does anything happen with no request?
		"n",                         // add an env var?
		"n",                         // guarded route?
		"n",                         // review
	}, "\n") + "\n"
	var out strings.Builder
	if err := runCLI(strings.NewReader(answers), &out); err != nil {
		t.Fatalf("runCLI: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `"always_on": true`) || !strings.Contains(got, `"idle_timeout": "0s"`) {
		t.Errorf("background work must set always_on AND idle_timeout 0s:\n%s", got)
	}
}
