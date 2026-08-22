// Package addapp is the model behind muxaddapp — describing one app for
// apps.json — and the browser form that drives it.
//
// It is a package rather than part of cmd/muxaddapp because the form is served
// from two places: the standalone `muxaddapp --web` tool, and the gateway's own
// Tools menu, where an administrator can reach it without a second terminal.
// Both mount the same two handlers (ServeForm and ServeRender) and the same
// embedded page; neither writes anything or runs a git command.
//
// A Draft is everything the CLI asks and the web form collects, which is a
// superset of config.App: the repository URL and "is this a submodule?" are not
// gateway configuration, they are what the git commands need. Keeping them here
// rather than in config.App is deliberate — apps.json should not grow a field
// the gateway never reads.
//
// Validation defers to internal/config wherever it can. A name this tool accepts
// and the gateway then rejects would be worse than having no tool at all, so the
// rule lives in one place and this calls it.
package addapp

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"muxxerr/internal/config"
)

// SourceKind is how the app's code reaches the build, which decides what the
// git commands at the end look like.
type SourceKind string

const (
	// SourceSubmodule vendors the app into apps/<name> at an exact commit. The
	// default, and the only one that makes a build reproducible from this
	// repository's history alone.
	SourceSubmodule SourceKind = "submodule"
	// SourceLocal points at a checkout that already exists somewhere else —
	// right for an app you are actively editing, wrong for anything deployed.
	SourceLocal SourceKind = "local"
	// SourceRemote is a git+ URL fetched at build time, pinned or not.
	SourceRemote SourceKind = "remote"
)

// Draft is one app being described. Zero values are meaningful: an empty
// Framework means "detect", which is what omitting the key does.
type Draft struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`

	Kind      config.Kind      `json:"kind"`
	Framework config.Framework `json:"framework"`
	Forge     config.Forge     `json:"forge"`

	// SourceKind and RepoURL exist for the commands, not for apps.json.
	SourceKind SourceKind `json:"source_kind"`
	RepoURL    string     `json:"repo_url"`
	// Branch is the submodule's tracking branch. It matters more than it looks:
	// without it, `git submodule update --remote` has no branch to follow.
	Branch string `json:"branch"`
	// Ref pins a git+ source to a tag, branch or commit. Empty means the tip of
	// the default branch, which is not reproducible and says so in the output.
	Ref string `json:"ref"`
	// Source is the path written into apps.json. Derived for a submodule,
	// typed by hand for a local path.
	Source string `json:"source"`

	FrontendDir     string `json:"frontend_dir"`
	BackendDir      string `json:"backend_dir"`
	BasePlaceholder string `json:"base_placeholder"`

	// Sync-only. Collected but dropped from the JSON for a static app, because
	// a static app that carries them is silently inert rather than wrong — see
	// docs/dev/the-kinds-system.md — and printing them would teach the reader
	// something untrue.
	HealthPath  string            `json:"health_path"`
	BackupPath  string            `json:"backup_path"`
	DBFile      string            `json:"db_file"`
	APIPrefixes []string          `json:"api_prefixes"`
	Env         map[string]string `json:"env"`
	IdleTimeout string            `json:"idle_timeout"`
	AlwaysOn    bool              `json:"always_on"`
	Guarded     []GuardedRoute    `json:"guarded_routes"`
}

// GuardedRoute mirrors config.GuardedRoute with string fields, so a half-filled
// form is representable without being valid.
type GuardedRoute struct {
	Path   string `json:"path"`
	Param  string `json:"param"`
	Policy string `json:"policy"`
}

// NewDraft is the starting point both interfaces begin from: the defaults a
// person would otherwise have to know.
func NewDraft() *Draft {
	return &Draft{
		Kind:            config.KindSync,
		SourceKind:      SourceSubmodule,
		Branch:          "main",
		FrontendDir:     "frontend",
		BackendDir:      "backend",
		BasePlaceholder: config.DefaultPlaceholder,
		HealthPath:      "/healthz",
		BackupPath:      "/backup",
		APIPrefixes:     []string{"/sync/", "/healthz", "/backup"},
		IdleTimeout:     "30m",
		Env:             map[string]string{},
	}
}

// Problem is one thing wrong with a draft. Field is the form control to
// highlight; it is empty for a problem that belongs to the whole app.
type Problem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Validate reports every problem rather than the first, matching what
// config.Validate does and for the same reason: a person filling in a form
// should not have to submit it six times to find six mistakes.
func (d *Draft) Validate() []Problem {
	var out []Problem
	add := func(field, format string, args ...any) {
		out = append(out, Problem{Field: field, Message: fmt.Sprintf(format, args...)})
	}

	// The name rules are the gateway's, asked of the gateway.
	switch {
	case strings.TrimSpace(d.Name) == "":
		add("name", "a name is required — it is the URL segment /<user>/<name>/")
	case !config.ValidAppName(d.Name):
		add("name", "%q must be lowercase letters, digits and dashes, start with a letter or digit, and be at most 31 characters", d.Name)
	case config.Reserved(d.Name):
		add("name", "%q is reserved by the gateway and can be neither an app nor a username", d.Name)
	}

	if d.Kind != config.KindSync && d.Kind != config.KindStatic {
		add("kind", "kind must be %q or %q", config.KindSync, config.KindStatic)
	}
	if !config.ValidFramework(d.Framework) {
		add("framework", "unknown framework %q", d.Framework)
	}
	if !config.ValidForge(d.Forge) {
		add("forge", "unknown forge %q", d.Forge)
	}

	switch d.SourceKind {
	case SourceSubmodule, SourceRemote:
		if strings.TrimSpace(d.RepoURL) == "" {
			add("repo_url", "a repository URL is required for a %s source", d.SourceKind)
		}
		if strings.Contains(d.RepoURL, "@") && strings.HasPrefix(d.RepoURL, "http") {
			// config.Remote rejects these outright for git+ sources; the same
			// reasoning applies to a URL that will end up in .gitmodules.
			add("repo_url", "the URL appears to contain credentials — they would end up in build logs and in .gitmodules")
		}
	case SourceLocal:
		if strings.TrimSpace(d.Source) == "" {
			add("source", "a path is required for a local source, relative to apps.json")
		}
	default:
		add("source_kind", "source must be a submodule, a local path or a git+ URL")
	}

	if d.BasePlaceholder != "" && !strings.HasPrefix(d.BasePlaceholder, "/") {
		add("base_placeholder", "must start with /")
	}
	if strings.TrimSpace(d.FrontendDir) == "" {
		add("frontend_dir", `required; use "." when the repository is itself the frontend`)
	}

	if d.Kind == config.KindSync {
		if strings.TrimSpace(d.BackendDir) == "" {
			add("backend_dir", "required for a sync app — it is what gets compiled")
		}
		for _, p := range d.APIPrefixes {
			if !strings.HasPrefix(p, "/") {
				add("api_prefixes", "%q must start with /", p)
			}
		}
		if d.IdleTimeout != "" {
			if _, err := time.ParseDuration(d.IdleTimeout); err != nil {
				add("idle_timeout", "%v — write it like 30m, 2h or 0s", err)
			}
		}
		// The pairing people get wrong, and only find out about at 6am when a
		// reminder does not arrive.
		if d.AlwaysOn && d.IdleTimeout != "" && d.IdleTimeout != "0s" && d.IdleTimeout != "0" {
			add("idle_timeout", `always_on with a non-zero idle_timeout: the janitor will stop the app anyway. Set "0s"`)
		}
		for i, g := range d.Guarded {
			if g.Path == "" || !strings.HasPrefix(g.Path, "/") {
				add("guarded_routes", "route %d: path must start with /", i+1)
			}
			if g.Param == "" {
				add("guarded_routes", "route %d: needs the query parameter holding the URL", i+1)
			}
			if g.Policy != "block-private" && g.Policy != "allow" {
				add("guarded_routes", "route %d: policy must be block-private or allow", i+1)
			}
		}
		for k := range d.Env {
			switch strings.ToUpper(strings.TrimSpace(k)) {
			case "DB_PATH", "PORT", "STATIC_DIR":
				add("env", "%s is set by the supervisor and always wins; setting it here does nothing", k)
			case "":
				add("env", "an environment variable needs a name")
			}
		}
	}
	return out
}

// SourcePath is what goes in the `source` field: apps/<name> for a submodule,
// the typed path for a local checkout, git+<url> (optionally #ref) for a remote.
func (d *Draft) SourcePath() string {
	switch d.SourceKind {
	case SourceSubmodule:
		return "apps/" + d.Name
	case SourceRemote:
		u := "git+" + strings.TrimSpace(d.RepoURL)
		if r := strings.TrimSpace(d.Ref); r != "" {
			u += "#" + r
		}
		return u
	default:
		return strings.TrimSpace(d.Source)
	}
}

// JSON renders the apps.json block.
//
// It is built as an ordered slice of key/value pairs rather than by marshalling
// a config.App, for two reasons: the field order should match the annotated
// example people are reading, and an app must be able to OMIT a key rather than
// emit its zero value — `omitempty` cannot express "static apps have no
// db_file" without also hiding a deliberate empty string elsewhere.
func (d *Draft) JSON() (string, error) {
	type kv struct {
		k string
		v any
	}
	fields := []kv{
		{"name", d.Name},
		{"title", d.titleOrName()},
		{"description", d.Description},
		{"kind", string(d.Kind)},
		{"source", d.SourcePath()},
	}
	if d.Forge != config.ForgeDefault && d.Forge != config.ForgeGitHub {
		fields = append(fields, kv{"forge", string(d.Forge)})
	}
	if d.Framework != config.FrameworkDetect {
		fields = append(fields, kv{"framework", string(d.Framework)})
	}
	if d.Kind == config.KindSync {
		fields = append(fields, kv{"backend_dir", d.BackendDir})
	}
	fields = append(fields,
		kv{"frontend_dir", d.FrontendDir},
		kv{"base_placeholder", d.BasePlaceholder},
	)
	if d.Kind == config.KindSync {
		prefixes := d.APIPrefixes
		if prefixes == nil {
			prefixes = []string{}
		}
		env := d.Env
		if env == nil {
			env = map[string]string{}
		}
		guarded := make([]map[string]string, 0, len(d.Guarded))
		for _, g := range d.Guarded {
			guarded = append(guarded, map[string]string{"path": g.Path, "param": g.Param, "policy": g.Policy})
		}
		fields = append(fields,
			kv{"health_path", d.HealthPath},
			kv{"backup_path", d.BackupPath},
			kv{"db_file", d.dbFileOrDefault()},
			kv{"api_prefixes", prefixes},
			kv{"env", env},
			kv{"idle_timeout", d.IdleTimeout},
			kv{"always_on", d.AlwaysOn},
			kv{"guarded_routes", guarded},
		)
	}

	var b strings.Builder
	b.WriteString("{\n")
	for i, f := range fields {
		val, err := json.MarshalIndent(f.v, "  ", "  ")
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "  %q: %s", f.k, val)
		if i < len(fields)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}")
	return b.String(), nil
}

func (d *Draft) titleOrName() string {
	if t := strings.TrimSpace(d.Title); t != "" {
		return t
	}
	return d.Name
}

func (d *Draft) dbFileOrDefault() string {
	if f := strings.TrimSpace(d.DBFile); f != "" {
		return f
	}
	return d.Name + ".db"
}

// Command is one shell line with the reason it is there. Both interfaces render
// these; neither runs them.
type Command struct {
	Run  string `json:"run"`
	Why  string `json:"why"`
	Note string `json:"note,omitempty"`
}

// Commands is what to do in the terminal after pasting the block.
func (d *Draft) Commands() []Command {
	var out []Command
	switch d.SourceKind {
	case SourceSubmodule:
		branch := strings.TrimSpace(d.Branch)
		add := "git submodule add"
		if branch != "" {
			add += " -b " + branch
		}
		add += " " + strings.TrimSpace(d.RepoURL) + " apps/" + d.Name
		out = append(out, Command{
			Run: add,
			Why: "vendors the app at an exact commit, which is what makes a rebuild reproducible",
			Note: func() string {
				if branch == "" {
					return "without -b there is no tracking branch, so `git submodule update --remote` later has nothing to follow"
				}
				return ""
			}(),
		})
		out = append(out, Command{
			Run:  "git submodule update --init --recursive apps/" + d.Name,
			Why:  "in case the app has submodules of its own — a non-recursive checkout fails later, not now",
			Note: "",
		})
	case SourceRemote:
		out = append(out, Command{
			Run: "# nothing to do — muxbuild clones " + strings.TrimSpace(d.RepoURL) + " into runtime/sources/" + d.Name + " on first build",
			Why: "a git+ source is fetched at build time rather than vendored",
			Note: func() string {
				if strings.TrimSpace(d.Ref) == "" {
					return "unpinned: two builds a week apart can produce different software from identical inputs. Add #tag to pin it"
				}
				return ""
			}(),
		})
	case SourceLocal:
		out = append(out, Command{
			Run:  "# nothing to do — " + d.SourcePath() + " is built where it is",
			Why:  "a local path is right while you are editing the app",
			Note: "the built artifact then depends on a directory outside this repository's history, so do not deploy from it",
		})
	}
	out = append(out,
		Command{
			Run: "go run ./cmd/muxbuild -only " + d.Name,
			Why: "builds just this app, and refuses to publish a dist whose base path did not take",
		},
		Command{
			Run: "go run ./cmd/mux",
			Why: "start the gateway, then add the app to your account from the dashboard",
		},
	)
	if d.SourceKind == SourceSubmodule {
		out = append(out, Command{
			Run:  "git add .gitmodules apps/" + d.Name + " apps.json && git commit -m \"Add " + d.Name + "\"",
			Why:  "until this is committed the pinned commit exists only in your working tree",
			Note: "",
		})
	}
	return out
}

// sortedEnvKeys keeps rendered output stable; map order would otherwise change
// between runs and make two identical drafts look different.
func sortedEnvKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// orDetect spells out what an empty framework means, so a summary never shows a
// blank where a person expects an answer.
func orDetect(f config.Framework) string {
	if f == config.FrameworkDetect {
		return "detect (package.json → astro, otherwise none)"
	}
	return string(f)
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
