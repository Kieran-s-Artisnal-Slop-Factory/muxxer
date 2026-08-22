// Package config loads apps.json — the single declaration of which apps this
// muxxerr can serve, where their sources live, and how each one must be
// run and proxied.
//
// The file is deliberately plain JSON with no dependencies: the build
// orchestrator (cmd/muxbuild) and the gateway (cmd/mux) read the same file, and
// an entry can be written by hand with nothing but a text editor. Emitting one
// from a generator is the case that motivated the choice — see
// patches/04-generator.md §4.4, which is still a proposal — and it costs that
// generator no YAML library.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Kind distinguishes apps that have a Go sync backend from purely static
// frontends, which the gateway serves from disk with no child process.
type Kind string

const (
	KindSync   Kind = "sync"
	KindStatic Kind = "static"
)

// Forge names the git hosting software behind an app's origin remote. It exists
// for one reason: the URL that shows a commit differs per forge, and the
// remote's hostname cannot be used to work it out — a self-hosted Forgejo at
// git.example.com is indistinguishable from anything else at that address.
//
// It affects nothing but the link on the release-notes chip. Getting it wrong
// costs a 404 on a link nobody has reason to doubt, which is why the value is
// declared rather than sniffed, and why an unrecognised one is a config error
// rather than a fallback to a guess.
type Forge string

const (
	// ForgeDefault is the empty value: GitHub, which is what every app here
	// assumed before this key existed.
	ForgeDefault Forge = ""
	ForgeGitHub  Forge = "github"
	ForgeGitLab  Forge = "gitlab"
	ForgeGitea   Forge = "gitea"
	ForgeForgejo Forge = "forgejo"
	// ForgeLocal is a checkout with no hosting behind it — a path, a bare repo
	// on the same machine, a remote nobody can browse. The commit hash is still
	// shown; it just is not a link.
	ForgeLocal Forge = "local"
)

// Forges are the accepted values of a `forge` key, for validation and for the
// error message that lists them. ForgeDefault is deliberately absent: it is
// "the key was omitted", not something to type.
var Forges = []Forge{ForgeGitHub, ForgeGitLab, ForgeGitea, ForgeForgejo, ForgeLocal}

// forgeList renders Forges for an error message: `"github", "gitlab", …`.
func forgeList() string {
	quoted := make([]string, len(Forges))
	for i, f := range Forges {
		quoted[i] = fmt.Sprintf("%q", string(f))
	}
	return strings.Join(quoted, ", ")
}

// ValidForge reports whether f is one of Forges, or empty.
func ValidForge(f Forge) bool {
	if f == ForgeDefault {
		return true
	}
	for _, known := range Forges {
		if f == known {
			return true
		}
	}
	return false
}

// Framework selects which builder muxbuild uses for an app's frontend.
//
// It is orthogonal to Kind, and the two answer different questions: Kind decides
// whether there is a child process to supervise, Framework decides how dist/
// gets made. A sync app and a static app can be built by the same builder, and
// both shipped static apps are — which is why this is a second key rather than
// more values of the first. Folding it into Kind would give you astro-static,
// sveltekit-static, plain-static, and still no way to say "SvelteKit frontend,
// Go sync backend".
//
// The empty value means "detect", not "invalid". Detection needs the source tree
// on disk, so it happens in muxbuild's planning loop rather than in
// applyDefaults — a git+ source has not been fetched when the config loads. See
// docs/improvements/static-kind-expansion.md.
type Framework string

const (
	FrameworkDetect    Framework = ""
	FrameworkAstro     Framework = "astro"
	FrameworkSvelteKit Framework = "sveltekit"
	// FrameworkNone is a directory of files with no build step, copied verbatim.
	// Named "none" rather than "static" so it cannot be confused with the kind
	// of the same name, which means something else entirely.
	FrameworkNone Framework = "none"
)

// Frameworks are the accepted values of a `framework` key. FrameworkDetect is
// absent for the same reason ForgeDefault is: it means "the key was omitted".
var Frameworks = []Framework{FrameworkAstro, FrameworkSvelteKit, FrameworkNone}

// ValidFramework reports whether f is one of Frameworks, or empty.
func ValidFramework(f Framework) bool {
	if f == FrameworkDetect {
		return true
	}
	for _, known := range Frameworks {
		if f == known {
			return true
		}
	}
	return false
}

func frameworkList() string {
	quoted := make([]string, len(Frameworks))
	for i, f := range Frameworks {
		quoted[i] = fmt.Sprintf("%q", string(f))
	}
	return strings.Join(quoted, ", ")
}

// DefaultPlaceholder is the sentinel base path apps are built with
// (`astro build --base=/__MUX__`). The gateway replaces it with the real
// per-user mount prefix on the way out. See internal/gateway/rewrite.go.
const DefaultPlaceholder = "/__MUX__"

// Config is the whole of apps.json.
type Config struct {
	Site Site  `json:"site"`
	Apps []App `json:"apps"`

	// Dir is the directory apps.json was loaded from; all relative paths in
	// the file resolve against it. Not serialised.
	Dir string `json:"-"`
}

// Site holds gateway-wide settings.
type Site struct {
	// Addr is the listen address, e.g. ":8080" or "127.0.0.1:8080".
	Addr string `json:"addr"`
	// DataDir holds the auth database and every per-user app database.
	DataDir string `json:"data_dir"`
	// RuntimeDir holds everything muxbuild produces: per app a compiled
	// backend, a built frontend, build.json and changelog.html; at its root
	// the gateway's own gateway.json and changelog.html; and under sources/
	// the checkout of any git+ source.
	RuntimeDir string `json:"runtime_dir"`
	// SignupsEnabled lets anyone register. Admins can flip this at runtime;
	// the value here is only the initial default seeded on first boot.
	SignupsEnabled bool `json:"signups_enabled"`
	// SecureCookies forces the Secure flag on session cookies. Leave false
	// for plain-HTTP LAN use; set true behind TLS.
	SecureCookies bool `json:"secure_cookies"`
	// SessionTTL is how long a session lasts, e.g. "720h".
	SessionTTL Duration `json:"session_ttl"`
	// AllowAdminImpersonation lets an admin open another user's app instance.
	// Off by default: admins can already export any database, and silently
	// browsing as someone else is a bigger power than this needs.
	AllowAdminImpersonation bool `json:"allow_admin_impersonation"`

	// TrustedProxies are CIDR ranges (or bare addresses) whose
	// X-Forwarded-For header is believed. Loopback is always trusted and does
	// not need listing.
	//
	// This matters more than it looks. The login throttle counts failures per
	// IP; behind a reverse proxy on a container network every request appears
	// to come from one bridge address, so without this one person's typos lock
	// out everybody. Naming the proxy fixes it. Naming something you do not
	// control lets that thing forge the key the throttle counts against, so
	// name only proxies you run.
	TrustedProxies []string `json:"trusted_proxies"`

	// SQLConsole enables the live SQL console — arbitrary statements against a
	// real instance database, with no undo. Off by default and deliberately
	// not toggleable from the admin UI: on a server with open sign-ups this
	// would otherwise hand a data-destruction tool to every new account, and
	// the decision to accept that belongs in a file the operator edits, not
	// behind a checkbox somebody can reach by accident.
	//
	// The read-only snapshot viewer at /tools/sqlite is always available and
	// is what most people actually want; this is for the times it is not.
	SQLConsole bool `json:"sql_console"`

	// Forge is the git hosting behind muxxerr's OWN repository, for the commit
	// link in the footer's release-notes modal. It is here rather than on an app
	// because the gateway is not one. Same values as an app's; omitted means
	// GitHub, "local" means show the hash without linking it.
	Forge Forge `json:"forge"`
}

// App declares one multiplexable application.
type App struct {
	// The name that shows up in the URL: /<user>/<name>/. Lowercase letters, digits and dashes (title comes later)
	Name string `json:"name"`
	// Title and Description are shown in the app chooser.
	Title       string `json:"title"`
	Description string `json:"description"`
	// Kind is "sync" (Go backend + frontend) or "static" (frontend only).
	//
	// Static means no child process and therefore no instance database, which
	// the rest of the gateway has to agree about: the dashboard offers a static
	// app no logs, no database explorer and no data download, and both export
	// routes refuse one outright rather than let it reach a snapshot of a
	// database that was never going to exist. The sync-only fields below are
	// accepted on a static app and silently inert — see
	// docs/dev/the-kinds-system.md.
	Kind Kind `json:"kind"`

	// Source is the app's repository root, relative to apps.json.
	Source string `json:"source"`
	// Forge is the git hosting behind that source, and decides the shape of the
	// commit link on the app's release-notes chip. Omitted means GitHub; "local"
	// means show the hash without linking it. See Forge.
	Forge Forge `json:"forge"`
	// BackendDir and FrontendDir are relative to Source. BackendDir is
	// ignored for static apps. FrontendDir is "." for a repository that is
	// itself the frontend — an Astro project vendored whole, which is what both
	// static apps here are.
	BackendDir  string `json:"backend_dir"`
	FrontendDir string `json:"frontend_dir"`
	// Framework selects the builder for FrontendDir. Empty means muxbuild picks
	// one by looking for a package.json, which is what it did before this key
	// existed — so every apps.json written before it keeps building the same
	// way. See Framework.
	Framework Framework `json:"framework"`

	// BasePlaceholder is the sentinel the frontend was built with. Empty
	// disables rewriting entirely — only correct for apps whose assets are
	// addressed purely relatively.
	BasePlaceholder string `json:"base_placeholder"`

	// HealthPath is polled after spawning to decide the instance is ready.
	HealthPath string `json:"health_path"`
	// BackupPath names an app endpoint that hands back a copy of the instance
	// database. Nothing in the gateway reads it: exports are taken here, with
	// VACUUM INTO against the file, precisely because an app's own /backup can
	// serve a body spliced from two points in time — the reasoning is in
	// internal/gateway/export.go. The field stays because apps.json declares it
	// and Load runs with DisallowUnknownFields, so deleting it would turn a
	// working config into a parse error.
	BackupPath string `json:"backup_path"`
	// DBFile is the database filename inside the instance's data directory.
	DBFile string `json:"db_file"`

	// APIPrefixes are the request paths that are API rather than frontend.
	// They get no-store cache headers, are exempt from HTML rewriting, and
	// are what the root-absolute compatibility shim recognises. See
	// internal/gateway/shim.go.
	APIPrefixes []string `json:"api_prefixes"`

	// Env is extra environment for the child process. DB_PATH, PORT and
	// STATIC_DIR are always set by the supervisor and win over these.
	Env map[string]string `json:"env"`

	// IdleTimeout stops an instance after this long with no requests.
	// Zero means never stop.
	IdleTimeout Duration `json:"idle_timeout"`
	// AlwaysOn keeps the instance running from gateway start. Required for
	// apps that do background work — workoutt's push-notification scheduler
	// only fires while its process is alive.
	AlwaysOn bool `json:"always_on"`

	// GuardedRoutes are server-side-fetch endpoints that must not be usable
	// to reach the private network. See internal/gateway/guard.go.
	GuardedRoutes []GuardedRoute `json:"guarded_routes"`
}

// GuardedRoute blocks SSRF through an endpoint that fetches a caller-supplied
// URL — readerr's GET /title?url=... being the motivating case.
type GuardedRoute struct {
	// Path is matched exactly against the instance-relative request path.
	Path string `json:"path"`
	// Param is the query parameter holding the target URL.
	Param string `json:"param"`
	// Policy is "block-private" (reject loopback, RFC1918, link-local and
	// unique-local targets) or "allow".
	Policy string `json:"policy"`
}

// Duration is a time.Duration that unmarshals from a Go duration string.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if s == "" {
		*d = 0
		return nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

func (d Duration) D() time.Duration { return time.Duration(d) }

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

// ValidAppName reports whether a name is a legal URL segment for an app.
//
// Exported so a tool that helps somebody write an entry can apply the gateway's
// own rule rather than a copy of it: a name accepted by such a tool and then
// rejected at startup would be worse than no help at all. Being reserved is a
// separate question — see Reserved.
func ValidAppName(name string) bool { return nameRe.MatchString(name) }

// Load reads and validates apps.json, filling in defaults.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	c.Dir = filepath.Dir(abs)
	if err := c.applyDefaults(); err != nil {
		return nil, err
	}
	return &c, c.Validate()
}

func (c *Config) applyDefaults() error {
	if c.Site.Addr == "" {
		c.Site.Addr = ":8080"
	}
	if c.Site.DataDir == "" {
		c.Site.DataDir = "data"
	}
	if c.Site.RuntimeDir == "" {
		c.Site.RuntimeDir = "runtime"
	}
	if c.Site.SessionTTL == 0 {
		c.Site.SessionTTL = Duration(30 * 24 * time.Hour)
	}
	for i := range c.Apps {
		a := &c.Apps[i]
		if a.Kind == "" {
			a.Kind = KindSync
		}
		if a.Title == "" {
			a.Title = a.Name
		}
		if a.FrontendDir == "" {
			a.FrontendDir = "frontend"
		}
		if a.Kind == KindSync {
			if a.BackendDir == "" {
				a.BackendDir = "backend"
			}
			if a.HealthPath == "" {
				a.HealthPath = "/healthz"
			}
			if a.DBFile == "" {
				a.DBFile = a.Name + ".db"
			}
			if a.APIPrefixes == nil {
				a.APIPrefixes = []string{"/sync/", "/healthz", "/backup"}
			}
		}
		if a.BasePlaceholder == "" {
			a.BasePlaceholder = DefaultPlaceholder
		}
	}
	return nil
}

// Validate reports every problem it finds rather than only the first, because
// a config typo should not take three restarts to diagnose.
func (c *Config) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if !ValidForge(c.Site.Forge) {
		add("site: unknown forge %q; use one of %s, or omit it for %s",
			c.Site.Forge, forgeList(), ForgeGitHub)
	}
	if len(c.Apps) == 0 {
		add("no apps configured")
	}
	seen := map[string]bool{}
	for _, a := range c.Apps {
		if !nameRe.MatchString(a.Name) {
			add("app %q: name must be lowercase letters, digits and dashes", a.Name)
		}
		if reservedNames[a.Name] {
			add("app %q: name is reserved by the gateway", a.Name)
		}
		if seen[a.Name] {
			add("app %q: duplicate name", a.Name)
		}
		seen[a.Name] = true
		if a.Kind != KindSync && a.Kind != KindStatic {
			add("app %q: kind must be %q or %q", a.Name, KindSync, KindStatic)
		}
		if !ValidFramework(a.Framework) {
			add("app %q: unknown framework %q; use one of %s, or omit it to detect",
				a.Name, a.Framework, frameworkList())
		}
		if !ValidForge(a.Forge) {
			add("app %q: unknown forge %q; use one of %s, or omit it for %s",
				a.Name, a.Forge, forgeList(), ForgeGitHub)
		}
		if a.Source == "" {
			add("app %q: source is required", a.Name)
		} else if a.IsRemote() {
			if _, err := a.Remote(); err != nil {
				add("%s", err.Error())
			}
		}
		if a.BasePlaceholder != "" && !strings.HasPrefix(a.BasePlaceholder, "/") {
			add("app %q: base_placeholder must start with /", a.Name)
		}
		for _, p := range a.APIPrefixes {
			if !strings.HasPrefix(p, "/") {
				add("app %q: api_prefix %q must start with /", a.Name, p)
			}
		}
		for _, g := range a.GuardedRoutes {
			if g.Policy != "block-private" && g.Policy != "allow" {
				add("app %q: guarded route %q has unknown policy %q", a.Name, g.Path, g.Policy)
			}
			if g.Param == "" {
				add("app %q: guarded route %q needs a param", a.Name, g.Path)
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid config:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// reservedNames are URL segments the gateway itself owns. They can never be an
// app name, and (in internal/store) can never be a username either — otherwise
// /login would become a user's namespace.
var reservedNames = map[string]bool{
	"login": true, "logout": true, "signup": true, "reset": true,
	"admin": true, "api": true, "assets": true, "static": true,
	"healthz": true, "favicon.ico": true, "robots.txt": true,
	"account": true, "apps": true, "_mux": true, "sync": true,
	"tools": true,
}

// Reserved reports whether a URL segment is owned by the gateway.
func Reserved(name string) bool { return reservedNames[name] }

// App looks up a configured app by name.
func (c *Config) App(name string) (*App, bool) {
	for i := range c.Apps {
		if c.Apps[i].Name == name {
			return &c.Apps[i], true
		}
	}
	return nil, false
}

// SourceDir is the app's repository root as an absolute path.
//
// For a git+ source this is the build cache, which only exists after muxbuild
// has fetched it — see source.go. Everything downstream of this point treats
// all three source forms identically, which is the point of resolving here.
func (c *Config) SourceDir(a *App) string {
	if a.IsRemote() {
		return c.CacheDir(a)
	}
	return c.abs(a.Source)
}

// FrontendSrc is where the frontend is built from.
func (c *Config) FrontendSrc(a *App) string {
	return filepath.Join(c.SourceDir(a), a.FrontendDir)
}

// BackendSrc is where the Go backend is built from.
func (c *Config) BackendSrc(a *App) string {
	return filepath.Join(c.SourceDir(a), a.BackendDir)
}

// AppRuntimeDir is where muxbuild puts everything it produces for one app: the
// built frontend (dist/), the compiled backend, and the build.json metadata.
func (c *Config) AppRuntimeDir(a *App) string {
	return filepath.Join(c.abs(c.Site.RuntimeDir), "apps", a.Name)
}

// DistDir is where muxbuild puts the app's built frontend.
func (c *Config) DistDir(a *App) string {
	return filepath.Join(c.AppRuntimeDir(a), "dist")
}

// BinaryPath is where muxbuild puts the app's compiled backend.
func (c *Config) BinaryPath(a *App) string {
	name := a.Name
	if isWindows {
		name += ".exe"
	}
	return filepath.Join(c.AppRuntimeDir(a), name)
}

// AppBuildPath is the per-app build metadata — version, commit, build time and
// repository — that muxbuild writes and the dashboard reads. See
// internal/version.AppBuild.
func (c *Config) AppBuildPath(a *App) string {
	return filepath.Join(c.AppRuntimeDir(a), "build.json")
}

// AppChangelogPath is the app's CHANGELOG.md rendered to HTML by muxbuild, shown
// in a modal from the dashboard. Absent when the app has no CHANGELOG.md.
func (c *Config) AppChangelogPath(a *App) string {
	return filepath.Join(c.AppRuntimeDir(a), "changelog.html")
}

// AppReadmePath is the app's README.md rendered to HTML by muxbuild, shown in
// the dashboard's "About" modal — the same renderer and the same modal as the
// changelog, for the same reason: a person deciding whether to add an app wants
// to read what it is before they have it. Absent when the app has no README.md.
func (c *Config) AppReadmePath(a *App) string {
	return filepath.Join(c.AppRuntimeDir(a), "readme.html")
}

// GatewayBuildPath and GatewayChangelogPath are muxxerr's own build metadata and
// rendered release notes — the same two artefacts every app gets, for the
// gateway itself, which is what the version link in the footer opens.
//
// They sit at the root of the runtime directory rather than under apps/ because
// the gateway is not an app: nothing serves it at /<user>/<name>/ and it has no
// instance. Note that the version shown beside them comes from the embedded
// VERSION file, never from gateway.json — see writeGatewayInfo.
func (c *Config) GatewayBuildPath() string {
	return filepath.Join(c.abs(c.Site.RuntimeDir), "gateway.json")
}

func (c *Config) GatewayChangelogPath() string {
	return filepath.Join(c.abs(c.Site.RuntimeDir), "changelog.html")
}

// InstanceDir is the private data directory for one (user, app) pair.
func (c *Config) InstanceDir(username, app string) string {
	return filepath.Join(c.abs(c.Site.DataDir), "instances", username, app)
}

// BackupsDir is where scheduled backups of the instance databases are kept:
// one directory per schedule beneath it, one per (user, app) beneath that. It
// lives under the data directory so that "back up data/" still means
// everything, and so a container's one volume carries it.
func (c *Config) BackupsDir() string {
	return filepath.Join(c.abs(c.Site.DataDir), "backups")
}

// AuthDBPath is the gateway's own database.
func (c *Config) AuthDBPath() string {
	return filepath.Join(c.abs(c.Site.DataDir), "mux.db")
}

func (c *Config) abs(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.Dir, p)
}
