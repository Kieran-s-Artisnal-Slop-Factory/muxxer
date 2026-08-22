// muxbuild turns the apps declared in apps.json into the artifacts the gateway
// serves out of runtime/: a built frontend whose internal URLs carry the
// /__MUX__ sentinel, a compiled Go backend for each app of kind sync (a static
// app has neither process nor binary), and the build.json + changelog.html +
// readme.html set that puts a version badge, release notes and an About page on
// the dashboard. muxxerr's own
// two — runtime/gateway.json and runtime/changelog.html — are written on every
// run as well; see writeGatewayInfo in buildinfo.go.
//
// This is a Go program rather than a shell script (or a Makefile, or an npm
// "build:all") for one reason: verification. The gateway's whole trick is
// rewriting a placeholder base path into /<user>/<app>/ on the way out. If a
// frontend is ever built without --base — a typo, a stale astro.config, a
// shell that ate the leading slash of "/__MUX__" — the build still succeeds,
// the dist still looks fine, and the app breaks only later, in the browser, as
// 404s on assets that were emitted with the wrong prefix. So after every Astro
// build this program walks the output and refuses to pass unless the
// placeholder actually made it into the files. A shell script would happily
// hand you a broken dist with exit code 0.
//
// The refusal is limited to that path, and to apps that asked for a sentinel:
// a frontend with no package.json is copied rather than built (copyFrontend),
// where a hand-written app may legitimately use relative URLs throughout, so
// the placeholder is counted and reported instead of enforced — and an app
// that sets "base_placeholder": "" has opted out of rewriting entirely.
//
// The second reason is argument handling. `--base=/__MUX__` has to arrive at
// astro byte for byte. Every argument here goes through exec.Command's
// argument slice, so no shell — not cmd.exe, not PowerShell, not whatever
// wrapper someone invokes muxbuild from — ever gets a chance to reinterpret a
// slash, an equals sign or a leading dash.
//
// Usage:
//
//	muxbuild                        # build everything in apps.json
//	muxbuild -only readerr          # one app (repeatable, or comma-separated)
//	muxbuild -skip-frontend -v      # backends only, streaming child output
//	muxbuild -clean                 # wipe runtime/apps/<name> first
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"muxxerr/internal/config"
	"muxxerr/internal/version"
)

// scanLimit caps how much of a dist file we are willing to read when looking
// for the base placeholder. The sentinel lives in HTML, JS and CSS, all of
// which are small; a 30MB font or video that happens to contain the byte
// sequence would be evidence of nothing, and reading it would only make the
// check slow.
const scanLimit = 8 << 20

func main() {
	// Text rather than JSON logs: muxbuild is a thing a human runs at a
	// terminal and reads immediately. The gateway, which ships its logs
	// somewhere, uses the JSON handler.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	var (
		configPath   = flag.String("config", "", "path to apps.json (default: search the working directory, then next to the binary)")
		only         stringList
		skipFrontend = flag.Bool("skip-frontend", false, "do not build frontends")
		skipBackend  = flag.Bool("skip-backend", false, "do not compile Go backends")
		verbose      = flag.Bool("v", false, "show child process output")
		clean        = flag.Bool("clean", false, "delete each app's runtime directory before building")
	)
	flag.Var(&only, "only", "build only this app; repeatable or comma-separated")
	flag.Parse()

	if err := run(*configPath, only, *skipFrontend, *skipBackend, *verbose, *clean); err != nil {
		// Printed, not logged. The errors that end a build here are
		// deliberately multi-line — the config validator lists every problem,
		// the toolchain check explains what to install, the placeholder check
		// is a paragraph about why the dist is unusable — and slog escapes
		// newlines into a literal \n, which turns the single most important
		// message this program emits into an unreadable smear.
		fmt.Fprintf(os.Stderr, "\nmuxbuild: %v\n", err)
		os.Exit(1)
	}
}

func run(configPath string, only stringList, skipFrontend, skipBackend, verbose, clean bool) error {
	cfg, err := config.LoadDefault(configPath)
	if err != nil {
		return err
	}

	apps, err := selectApps(cfg, only)
	if err != nil {
		return err
	}

	// Remote sources are fetched before anything else, because the planning
	// below decides what to build by looking at what is on disk — and for a
	// git+ app, nothing is, until we put it there.
	if err := fetchRemoteSources(cfg, apps, verbose); err != nil {
		return err
	}

	// Plan first, then check the toolchain, then build. Knowing up front
	// exactly which steps will run is what lets us say "npm is missing and you
	// need it for readerr's frontend" instead of dying halfway through with
	// exec: "npm": executable file not found in %PATH%.
	tasks := make([]*task, 0, len(apps))
	for _, a := range apps {
		t := &task{cfg: cfg, app: a}
		t.wantBackend = a.Kind == config.KindSync && !skipBackend
		t.wantFrontend = !skipFrontend && dirExists(cfg.FrontendSrc(a))
		t.framework = resolveFramework(a, cfg.FrontendSrc(a))
		if !skipFrontend && !t.wantFrontend {
			// A sync app without a frontend directory is legitimate (an API-only
			// service); a static app without one is a config error, since the
			// frontend is the entire app.
			if a.Kind == config.KindStatic {
				return fmt.Errorf("app %q is static but has no frontend at %s", a.Name, cfg.FrontendSrc(a))
			}
			slog.Warn("no frontend directory, skipping frontend build",
				"app", a.Name, "dir", cfg.FrontendSrc(a))
		}
		if t.wantBackend && !dirExists(cfg.BackendSrc(a)) {
			return fmt.Errorf("app %q: backend source %s does not exist", a.Name, cfg.BackendSrc(a))
		}
		tasks = append(tasks, t)
	}

	tc, err := findToolchain(tasks)
	if err != nil {
		return err
	}

	if clean {
		for _, t := range tasks {
			dir := filepath.Dir(t.cfg.BinaryPath(t.app))
			slog.Info("cleaning", "app", t.app.Name, "dir", dir)
			if err := os.RemoveAll(dir); err != nil {
				return fmt.Errorf("clean %s: %w", dir, err)
			}
		}
	}

	// Ctrl-C should take the whole tree down, not orphan a running `go build`
	// or a node process holding the dist directory open. CommandContext kills
	// each child when this context is cancelled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Half the cores: `go build` and astro/vite are each already internally
	// parallel, so running one build per core mostly makes them fight over the
	// same cores and thrash memory. Half leaves the machine usable too.
	workers := runtime.NumCPU() / 2
	if workers < 1 {
		workers = 1
	}
	if workers > len(tasks) {
		workers = len(tasks)
	}

	// Child output is captured into a per-app buffer and flushed in one piece
	// when that app finishes. Truly streaming several concurrent builds to the
	// same terminal produces interleaved nonsense; grouped-but-late output is
	// far more useful than live-but-shredded. The exception is a single build,
	// where there is nothing to interleave with, so -v streams for real.
	stream := verbose && len(tasks) == 1
	started := time.Now()
	slog.Info("building", "apps", len(tasks), "workers", workers)

	var (
		wg      sync.WaitGroup
		sem     = make(chan struct{}, workers)
		printMu sync.Mutex
	)
	for _, t := range tasks {
		wg.Add(1)
		go func(t *task) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			t.buf = &bytes.Buffer{}
			t.out = io.Writer(t.buf)
			if stream {
				t.out = io.MultiWriter(t.buf, os.Stderr)
			}
			t.build(ctx, tc)

			printMu.Lock()
			defer printMu.Unlock()
			if t.err != nil {
				// Just the fact, here. The error text itself is reproduced in
				// full at the end, where it can span lines without slog
				// flattening it.
				slog.Error("app failed", "app", t.app.Name, "elapsed", t.elapsed.Round(time.Millisecond))
			} else {
				slog.Info("app done", "app", t.app.Name, "elapsed", t.elapsed.Round(time.Millisecond))
			}
			if verbose && !stream && t.buf.Len() > 0 {
				fmt.Fprintf(os.Stderr, "\n----- %s output -----\n%s-----\n\n", t.app.Name, ensureNewline(t.buf.String()))
			}
		}(t)
	}
	wg.Wait()

	// The gateway's own build metadata and release notes, recorded on every run
	// including -only, because they describe muxxerr rather than any app.
	writeGatewayInfo(ctx, cfg)

	// The summary is a table, so it goes to stdout through tabwriter rather
	// than through slog: key=value pairs do not line up, and lining up is the
	// entire point of a summary.
	printSummary(os.Stdout, tasks, time.Since(started))

	var failed []*task
	for _, t := range tasks {
		if t.err != nil {
			failed = append(failed, t)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	// Report every failure. One run should tell you everything that is broken,
	// not make you fix, rebuild, discover the next one, repeat.
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d app(s) failed:", len(failed), len(tasks))
	for _, t := range failed {
		fmt.Fprintf(&b, "\n\n  %s: %v", t.app.Name, t.err)
		if tail := tailLines(t.buf.String(), 25); tail != "" && !stream {
			fmt.Fprintf(&b, "\n%s", indent(tail, "    | "))
		}
	}
	return errors.New(b.String())
}

// task is one app's build: the plan, the captured output, and the measurements
// that end up in the summary table.
type task struct {
	cfg *config.Config
	app *config.App

	wantBackend  bool
	wantFrontend bool
	// framework is resolved during planning, not at config load: a git+ source
	// has not been fetched when the config is parsed, so detecting there would
	// see an empty directory and copy the app instead of building it. Never
	// FrameworkDetect by the time build runs.
	framework config.Framework

	buf *bytes.Buffer
	out io.Writer

	binSize      int64
	dist         distStats
	buildInfo    version.AppBuild
	hasChangelog bool
	hasReadme    bool
	elapsed      time.Duration
	err          error
}

func (t *task) build(ctx context.Context, tc *toolchain) {
	start := time.Now()
	defer func() { t.elapsed = time.Since(start) }()

	if t.wantBackend {
		if t.err = t.buildBackend(ctx, tc); t.err != nil {
			return
		}
	}
	if t.wantFrontend {
		if t.err = t.buildFrontend(ctx, tc); t.err != nil {
			return
		}
	}
	// Reached only on success (both steps above return early on error), so the
	// metadata we write always describes artifacts that were actually produced.
	t.writeBuildInfo(ctx)
	t.writeNotes()
}

// buildBackend compiles the app's Go module to <runtime>/apps/<name>/<name>.
//
// CGO_ENABLED=0 is not an optimisation, it is the contract: every app here
// uses modernc.org/sqlite, a pure-Go driver, so there is nothing to link
// against and the result is a static binary that the supervisor can spawn on
// any machine with the same GOOS/GOARCH. It also means the build never depends
// on a C toolchain being installed, which on Windows it usually is not.
func (t *task) buildBackend(ctx context.Context, tc *toolchain) error {
	bin := t.cfg.BinaryPath(t.app)
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(bin), err)
	}
	args := []string{
		"build",
		"-trimpath", // absolute paths from this machine do not belong in the binary
		// One argument, not three: the shell form -ldflags="-s -w" collapses to
		// a single argv entry, and splitting it would make `go` treat -w as a
		// package path.
		"-ldflags=-s -w",
		"-o", bin,
		".",
	}
	if err := t.exec(ctx, t.cfg.BackendSrc(t.app), tc.goBin, args, "CGO_ENABLED=0"); err != nil {
		return err
	}
	st, err := os.Stat(bin)
	if err != nil {
		return fmt.Errorf("go build reported success but %s is missing: %w", bin, err)
	}
	t.binSize = st.Size()
	return nil
}

// buildFrontend produces the app's dist directory, and then refuses to publish
// one that would not work.
//
// The build itself belongs to a Builder chosen by the app's framework; what
// stays here is the part that must hold whoever built it. Universal checks run
// before per-framework ones so that "there is no index.html" is never reported
// as a SvelteKit trailing-slash problem.
func (t *task) buildFrontend(ctx context.Context, tc *toolchain) error {
	b, ok := builders[t.framework]
	if !ok {
		// Unreachable through the config, which validates the value at load;
		// reachable if a builder is dropped from the registry without updating
		// config.Frameworks, which is what TestRegistryCoversEveryFramework
		// catches before a build has to.
		return fmt.Errorf("no builder registered for framework %q", t.framework)
	}
	env := &BuildEnv{
		Src:         t.cfg.FrontendSrc(t.app),
		Dist:        t.cfg.DistDir(t.app),
		Placeholder: t.app.BasePlaceholder,
		Tools:       tc.tools,
		Out:         t.out,
	}
	if err := os.MkdirAll(filepath.Dir(env.Dist), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(env.Dist), err)
	}
	fmt.Fprintf(t.out, "# framework: %s\n", t.framework)
	if err := b.Build(ctx, env); err != nil {
		return err
	}

	stats, err := inspectDist(env.Dist, env.Placeholder)
	if err != nil {
		return err
	}
	t.dist = stats

	for _, check := range append(universalChecks(), b.Checks()...) {
		if err := check(env, stats); err != nil {
			return err
		}
	}
	return nil
}

// npmInstall runs `npm ci`, but only when there is no node_modules at all.
//
// It is slow (tens of seconds) and wipes node_modules, so paying for it on every
// build to catch the rare changed-package.json case is the wrong trade: rerun
// with -clean, or delete the directory. Shared by every builder that needs a
// node toolchain, so two of them cannot disagree about it.
func npmInstall(ctx context.Context, env *BuildEnv) error {
	if dirExists(filepath.Join(env.Src, "node_modules")) {
		fmt.Fprintf(env.Out, "# node_modules present, skipping npm ci\n")
		return nil
	}
	npm, err := env.tool("npm")
	if err != nil {
		return err
	}
	if err := execIn(ctx, env, npm, []string{"ci"}, nil); err != nil {
		return fmt.Errorf("npm ci: %w", err)
	}
	return nil
}

// execIn is a builder's way to run a child process: in the frontend source
// directory, with the same no-shell discipline as everything else here.
func execIn(ctx context.Context, env *BuildEnv, bin string, args []string, extraEnv []string) error {
	return runChild(ctx, env.Out, env.Src, bin, args, extraEnv)
}

// exec runs one child process with its arguments passed as a slice. The echoed
// command line above the output is for reading, not for copy-pasting: it is
// not shell-quoted, precisely because nothing here goes through a shell.
func (t *task) exec(ctx context.Context, dir, bin string, args []string, extraEnv ...string) error {
	return runChild(ctx, t.out, dir, bin, args, extraEnv)
}

// runChild is that same thing without a task: a builder holds a BuildEnv rather
// than a *task, and both need identical process handling.
func runChild(ctx context.Context, out io.Writer, dir, bin string, args []string, extraEnv []string) error {
	fmt.Fprintf(out, "# in %s\n$ %s %s\n", dir, bin, strings.Join(args, " "))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	// Nil stdin becomes the null device. npx will offer to install a missing
	// package if it can prompt; with no stdin it fails fast instead of hanging
	// a parallel build forever on a question nobody can see.
	cmd.Stdin = nil
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s: interrupted", filepath.Base(bin))
		}
		return fmt.Errorf("%s %s: %w", filepath.Base(bin), strings.Join(args, " "), err)
	}
	return nil
}

// distStats is what a built frontend looks like from the gateway's point of
// view: how much there is, and whether it is rewritable.
type distStats struct {
	files           int
	bytes           int64
	withPlaceholder int
	hasIndex        bool
}

// inspectDist walks the built output. It is deliberately dumb — count files,
// count bytes, look for a literal byte sequence — because the failure it
// guards against is equally dumb and equally invisible.
func inspectDist(dir, placeholder string) (distStats, error) {
	var st distStats
	needle := []byte(placeholder)

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		st.files++
		st.bytes += info.Size()
		if strings.EqualFold(d.Name(), "index.html") {
			st.hasIndex = true
		}
		if len(needle) == 0 || info.Size() > scanLimit {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		if bytes.Contains(body, needle) {
			st.withPlaceholder++
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return st, fmt.Errorf("frontend build left no output directory at %s", dir)
		}
		return st, fmt.Errorf("inspect %s: %w", dir, err)
	}
	if st.files == 0 {
		return st, fmt.Errorf("frontend build left %s empty", dir)
	}
	return st, nil
}

// toolchain holds resolved absolute paths to the external programs we shell
// out to. Resolving once up front means the error for a missing tool is a
// sentence about what to install, and means every child is launched by full
// path rather than re-searching PATH per invocation.
type toolchain struct {
	goBin string
	// tools maps a program name to its resolved absolute path, for whatever the
	// planned builders asked for. A map rather than named fields because the set
	// is now open: adding a builder that needs a different program should not
	// mean editing this struct.
	tools map[string]string
}

func findToolchain(tasks []*task) (*toolchain, error) {
	var needGo []string
	// Which programs, and which apps want them — so the error can name both.
	wantedBy := map[string][]string{}
	for _, t := range tasks {
		if t.wantBackend {
			needGo = append(needGo, t.app.Name)
		}
		if !t.wantFrontend {
			continue
		}
		// Ask the builder, not the task. Before this, any app with a frontend
		// directory made npm and npx mandatory, so a folder of hand-written HTML
		// that shells out to nothing refused to build on a machine without Node
		// — with a message about building frontends.
		if b, ok := builders[t.framework]; ok {
			for _, name := range b.Tools() {
				wantedBy[name] = append(wantedBy[name], t.app.Name)
			}
		}
	}

	tc := &toolchain{tools: map[string]string{}}
	var missing []string
	if len(needGo) > 0 {
		p, err := lookTool("go")
		if err != nil {
			missing = append(missing, fmt.Sprintf(
				"go — needed to compile the sync backends (%s). Install Go 1.25+ and make sure it is on PATH, or pass -skip-backend",
				strings.Join(needGo, ", ")))
		}
		tc.goBin = p
	}
	// Sorted so the error message is stable rather than map-ordered.
	names := make([]string, 0, len(wantedBy))
	for name := range wantedBy {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p, err := lookTool(name)
		if err != nil {
			missing = append(missing, fmt.Sprintf(
				"%s — needed to build the frontends of %s. Install it (Node.js 22+ provides npm and npx) and make sure it is on PATH, or pass -skip-frontend",
				name, strings.Join(dedupe(wantedBy[name]), ", ")))
			continue
		}
		tc.tools[name] = p
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing build tools:\n  - %s", strings.Join(missing, "\n  - "))
	}
	return tc, nil
}

// dedupe keeps the first occurrence of each string, so an app that wants both
// npm and npx is not listed twice against one of them.
func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// lookTool resolves an external program, with a Windows wrinkle.
//
// On Windows npm and npx are not executables. They are `npm.cmd` batch shims
// sitting next to extensionless shell scripts of the same name (which exist
// for Git Bash / MSYS). exec.LookPath does consult PATHEXT and will normally
// find the .cmd, but the outcome depends on how PATHEXT happens to be set in
// whichever shell launched muxbuild — and if the extensionless script is
// picked instead, CreateProcess fails with a baffling "%1 is not a valid Win32
// application". Probing the .cmd shim explicitly, first, removes the
// ambiguity, and makes the not-found error name the thing that is genuinely
// absent.
//
// Batch shims are also why arguments matter here: cmd.exe re-parses the
// command line the shim receives. Go's os/exec applies cmd.exe quoting rules
// when the target is a .bat/.cmd, so `--base=/__MUX__` arrives intact — but
// only because we hand it over as one element of an argument slice and never
// build a command string ourselves.
func lookTool(name string) (string, error) {
	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = []string{name + ".cmd", name + ".exe", name + ".bat", name}
	}
	var firstErr error
	for _, c := range candidates {
		p, err := exec.LookPath(c)
		if err == nil {
			return p, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return "", firstErr
}

// selectApps resolves -only into the set of apps to build, rejecting unknown
// names instead of silently building nothing — a typo in -only should not look
// like a successful no-op build.
func selectApps(cfg *config.Config, only stringList) ([]*config.App, error) {
	if len(only) == 0 {
		apps := make([]*config.App, 0, len(cfg.Apps))
		for i := range cfg.Apps {
			apps = append(apps, &cfg.Apps[i])
		}
		return apps, nil
	}
	var (
		apps []*config.App
		seen = map[string]bool{}
	)
	for _, name := range only {
		if seen[name] {
			continue
		}
		seen[name] = true
		a, ok := cfg.App(name)
		if !ok {
			var names []string
			for i := range cfg.Apps {
				names = append(names, cfg.Apps[i].Name)
			}
			return nil, fmt.Errorf("unknown app %q; configured apps: %s", name, strings.Join(names, ", "))
		}
		apps = append(apps, a)
	}
	return apps, nil
}

func printSummary(w io.Writer, tasks []*task, total time.Duration) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\nAPP\tKIND\tBINARY\tDIST FILES\tDIST SIZE\tPLACEHOLDER\tBUILD\tTIME\tSTATUS")
	for _, t := range tasks {
		bin := "-"
		if t.binSize > 0 {
			bin = humanBytes(t.binSize)
		} else if !t.wantBackend {
			bin = "skipped"
		}

		files, size, ph := "-", "-", "-"
		switch {
		case !t.wantFrontend:
			files, size, ph = "skipped", "skipped", "skipped"
		case t.dist.files > 0:
			files = fmt.Sprintf("%d", t.dist.files)
			size = humanBytes(t.dist.bytes)
			if t.app.BasePlaceholder == "" {
				ph = "disabled"
			} else {
				ph = fmt.Sprintf("%d/%d", t.dist.withPlaceholder, t.dist.files)
			}
		}

		status := "ok"
		if t.err != nil {
			status = "FAILED"
		}
		build := "-"
		if b := t.buildInfo.Badge(); b != "" {
			build = b
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			t.app.Name, t.app.Kind, bin, files, size, ph, build,
			t.elapsed.Round(time.Millisecond), status)
	}
	tw.Flush()
	fmt.Fprintf(w, "\ntotal %s\n", total.Round(time.Millisecond))
}

// stringList collects a repeatable flag that also accepts comma-separated
// values, so -only a -only b and -only a,b mean the same thing.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		// Symlinks are skipped rather than followed: a link pointing outside
		// the source tree would stage a file the operator never meant to
		// publish, and the gateway serves this directory to logged-in users.
		if !d.Type().IsRegular() {
			fmt.Fprintf(os.Stderr, "# skipping non-regular file %s\n", rel)
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		defer out.Close()
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
		return out.Close()
	})
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

// tailLines returns the last n non-empty-trimmed lines, which for a failed
// build is where the compiler or vite actually said what went wrong.
func tailLines(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

func ensureNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}
