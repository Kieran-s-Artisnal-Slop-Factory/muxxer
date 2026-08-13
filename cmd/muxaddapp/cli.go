// The terminal interface: one question at a time, defaults in brackets, Enter
// to accept.
//
// Two rules shape it. Questions the answer makes irrelevant are never asked — a
// static app is not asked for api_prefixes, because a static app that carries
// them is silently inert and asking would teach the reader something untrue.
// And every question that has a wrong answer people actually give carries the
// reason with it rather than a bare prompt.
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"muxxerr/internal/config"
)

type asker struct {
	in  *bufio.Scanner
	out io.Writer
	// eof is set the first time the input runs out. Every question then takes
	// its default and stops asking — without it the review loop, whose whole
	// job is to ask again, spins forever on a closed stdin. Found by a test
	// that piped a fixed script and never terminated.
	eof bool
}

func runCLI(stdin io.Reader, stdout io.Writer) error {
	// A pipe would be consumed one line per question and produce a confident,
	// wrong draft. Refuse rather than guess.
	if f, ok := stdin.(*os.File); ok {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
			return fmt.Errorf("this asks questions, so it needs a terminal.\n" +
				"For a scripted entry, copy the annotated block from docs/dev/adding-an-app.md,\n" +
				"or run `muxaddapp --web` and use the form")
		}
	}

	a := &asker{in: bufio.NewScanner(stdin), out: stdout}
	d := NewDraft()

	fmt.Fprint(stdout, banner)

	// ---- basic details
	a.section("Basic details")
	d.Name = a.ask("Name", "", "The name that shows up in the URL: /<user>/<name>/. Lowercase letters, digits and dashes (title comes later)")
	d.Title = a.ask("Title", d.Name, "shown on the dashboard card")
	d.Description = a.ask("Description", "", "one line, also on the card")
	d.Forge = config.Forge(a.choose("Git host", string(config.ForgeGitHub),
		[]string{"github", "gitlab", "gitea", "forgejo", "local"},
		"decides the shape of the commit link in the release-notes modal; \"local\" shows the hash without linking it"))

	// ---- where the code comes from
	a.section("Where the code comes from")
	d.SourceKind = SourceKind(a.choose("Source", string(SourceSubmodule),
		[]string{"submodule", "local", "remote"},
		"submodule pins an exact commit (recommended); local is a path you are editing; remote is a git+ URL fetched at build time"))
	switch d.SourceKind {
	case SourceSubmodule:
		d.RepoURL = a.ask("Repository URL", "", "cloned into apps/"+d.Name)
		d.Branch = a.ask("Branch to track", d.Branch, "written into .gitmodules; without it `git submodule update --remote` has nothing to follow")
	case SourceRemote:
		d.RepoURL = a.ask("Repository URL", "", "muxbuild clones this into runtime/sources/ on first build")
		d.Ref = a.ask("Pin to a tag, branch or commit", "", "leave empty to track the default branch — two builds a week apart can then differ")
	case SourceLocal:
		d.Source = a.ask("Path", "../"+d.Name, "relative to apps.json")
	}

	// ---- project settings
	a.section("Project settings")
	d.Kind = config.Kind(a.choose("Kind", string(config.KindSync), []string{"sync", "static"},
		"sync = Go backend plus frontend, one child process and one database per user; static = frontend only"))
	d.Framework = config.Framework(a.choose("Frontend framework", string(config.FrameworkAstro),
		[]string{"astro", "sveltekit", "none", "detect"},
		"how dist/ is built; \"none\" copies the directory verbatim, \"detect\" looks for a package.json"))
	if d.Framework == "detect" {
		d.Framework = config.FrameworkDetect
	}
	d.FrontendDir = a.ask("Frontend directory", d.FrontendDir,
		`relative to the source; use "." when the repository IS the Astro/SvelteKit project`)
	if d.Kind == config.KindSync {
		d.BackendDir = a.ask("Backend directory", d.BackendDir, "relative to the source; this is what gets compiled")
	}

	if d.Kind == config.KindSync {
		a.section("The backend")
		d.APIPrefixes = splitList(a.ask("API paths", strings.Join(d.APIPrefixes, ", "),
			"comma-separated. THE FIELD PEOPLE GET WRONG: every path that is API rather than frontend. "+
				"Trailing slash = prefix match. Cross-check against the app's route table"))
		d.HealthPath = a.ask("Health path", d.HealthPath, "polled after spawn; answering it is what \"ready\" means")
		d.DBFile = a.ask("Database filename", d.Name+".db", "inside data/instances/<user>/"+d.Name+"/")
		if a.yesNo("Does anything happen in this app that no HTTP request triggered?", false,
			"timers, schedulers, background reconciliation, outbound webhooks") {
			d.AlwaysOn = true
			d.IdleTimeout = "0s"
			fmt.Fprintln(a.out, "    → always_on: true and idle_timeout: \"0s\". Both, together: one without the other is a bug you find at 6am")
		} else {
			d.IdleTimeout = a.ask("Idle timeout", d.IdleTimeout, "stop the instance after this long with no requests; \"0s\" never stops it")
		}
		for !a.eof && a.yesNo("Add an environment variable?", false, "DB_PATH, PORT and STATIC_DIR are set by the supervisor and always win") {
			k := a.ask("  Name", "", "")
			v := a.ask("  Value", "", "")
			if k != "" {
				d.Env[k] = v
			}
		}
		for !a.eof && a.yesNo("Does an endpoint fetch a URL the caller supplies?", false,
			"if so it can be pointed at your private network; the gateway can block that") {
			g := GuardedRoute{Policy: "block-private"}
			g.Path = a.ask("  Path", "/title", "matched exactly against the instance-relative path")
			g.Param = a.ask("  Query parameter holding the URL", "url", "")
			g.Policy = a.choose("  Policy", "block-private", []string{"block-private", "allow"},
				"block-private rejects loopback, RFC1918, link-local and unique-local targets")
			d.Guarded = append(d.Guarded, g)
		}
	}

	if d.Framework == config.FrameworkSvelteKit {
		fmt.Fprint(a.out, svelteKitNotice)
	}

	// ---- review
	a.section("Review")
	for {
		printSummary(a.out, d)
		problems := d.Validate()
		if len(problems) > 0 {
			fmt.Fprintf(a.out, "\n  %d problem(s):\n", len(problems))
			for _, p := range problems {
				if p.Field != "" {
					fmt.Fprintf(a.out, "    - %s: %s\n", p.Field, p.Message)
				} else {
					fmt.Fprintf(a.out, "    - %s\n", p.Message)
				}
			}
		}
		if a.eof {
			// Input exhausted: print what we have rather than asking into a
			// closed pipe. The problems, if any, were listed above.
			break
		}
		if !a.yesNo("Change something?", len(problems) > 0, "") {
			if len(problems) > 0 && !a.yesNo("There are unresolved problems. Print anyway?", false,
				"the gateway will refuse to start on a config with these") {
				continue
			}
			break
		}
		// No default: Enter here means "nothing, actually". Defaulting to a
		// field name would make the most common keypress in the loop silently
		// re-ask for the name.
		field := a.ask("Which field (Enter to cancel)", "", "the key as it appears above")
		if field == "" {
			continue
		}
		if err := setField(d, field, a); err != nil {
			fmt.Fprintf(a.out, "    %v\n", err)
		}
	}

	return printResult(a.out, d)
}

const banner = `
muxaddapp — describes one app for apps.json.

Nothing is written and no git command is run: this prints a block to paste and
the commands to run, and you stay in charge of both.

`

const svelteKitNotice = `
  SvelteKit needs three things from the APP, because it has no CLI flag for the
  base path and muxbuild cannot impose one:

    svelte.config.js   paths: { base: process.env.BASE_PATH || '', relative: false }
                       adapter-static pages/assets: process.env.OUT_DIR || 'build'
                       precompress: false
    +layout.js         export const prerender = true
                       export const trailingSlash = 'always'

  Miss trailingSlash and every inner route 404s. Miss relative: false and the
  build works by a mechanism the gateway knows nothing about. muxbuild checks
  both and fails the build rather than shipping either.

`

func (a *asker) section(title string) {
	fmt.Fprintf(a.out, "\n── %s %s\n", title, strings.Repeat("─", max(0, 60-len(title))))
}

// ask prints a prompt with its default and reads one line. An empty answer
// takes the default, which is what makes Enter-through-everything produce a
// working sync app.
func (a *asker) ask(label, def, why string) string {
	if why != "" {
		fmt.Fprintf(a.out, "\n  %s\n", why)
	}
	if def != "" {
		fmt.Fprintf(a.out, "%s [%s]: ", label, def)
	} else {
		fmt.Fprintf(a.out, "%s: ", label)
	}
	if !a.in.Scan() {
		a.eof = true
		return def
	}
	v := strings.TrimSpace(a.in.Text())
	if v == "" {
		return def
	}
	return v
}

func (a *asker) choose(label, def string, options []string, why string) string {
	for {
		v := a.ask(label+" ("+strings.Join(options, "/")+")", def, why)
		for _, o := range options {
			if strings.EqualFold(v, o) {
				return o
			}
		}
		fmt.Fprintf(a.out, "    not one of %s\n", strings.Join(options, ", "))
		why = "" // said once is enough
	}
}

func (a *asker) yesNo(label string, def bool, why string) bool {
	d := "n"
	if def {
		d = "y"
	}
	v := strings.ToLower(a.ask(label+" (y/n)", d, why))
	return strings.HasPrefix(v, "y")
}

// setField is the review loop's editor. It covers the fields worth correcting
// rather than every field: anything not listed here is quicker to fix in the
// printed block than through a second round of prompts.
func setField(d *Draft, field string, a *asker) error {
	switch strings.ToLower(strings.TrimSpace(field)) {
	case "name":
		d.Name = a.ask("Name", d.Name, "")
	case "title":
		d.Title = a.ask("Title", d.Title, "")
	case "description":
		d.Description = a.ask("Description", d.Description, "")
	case "kind":
		d.Kind = config.Kind(a.choose("Kind", string(d.Kind), []string{"sync", "static"}, ""))
	case "framework":
		d.Framework = config.Framework(a.choose("Framework", string(d.Framework), []string{"astro", "sveltekit", "none"}, ""))
	case "forge":
		d.Forge = config.Forge(a.choose("Forge", string(d.Forge), []string{"github", "gitlab", "gitea", "forgejo", "local"}, ""))
	case "source", "repo_url", "url":
		d.RepoURL = a.ask("Repository URL", d.RepoURL, "")
		d.Source = a.ask("Path (local sources only)", d.Source, "")
	case "frontend_dir":
		d.FrontendDir = a.ask("Frontend directory", d.FrontendDir, "")
	case "backend_dir":
		d.BackendDir = a.ask("Backend directory", d.BackendDir, "")
	case "base_placeholder":
		d.BasePlaceholder = a.ask("Base placeholder", d.BasePlaceholder, "")
	case "api_prefixes":
		d.APIPrefixes = splitList(a.ask("API paths", strings.Join(d.APIPrefixes, ", "), ""))
	case "db_file":
		d.DBFile = a.ask("Database filename", d.DBFile, "")
	case "health_path":
		d.HealthPath = a.ask("Health path", d.HealthPath, "")
	case "idle_timeout":
		d.IdleTimeout = a.ask("Idle timeout", d.IdleTimeout, "")
	case "always_on":
		d.AlwaysOn = a.yesNo("Always on", d.AlwaysOn, "")
	default:
		return fmt.Errorf("no field %q to change; edit the printed block instead", field)
	}
	return nil
}

func printSummary(w io.Writer, d *Draft) {
	fmt.Fprintf(w, "\n  name             %s\n", d.Name)
	fmt.Fprintf(w, "  title            %s\n", d.titleOrName())
	fmt.Fprintf(w, "  description      %s\n", d.Description)
	fmt.Fprintf(w, "  kind             %s\n", d.Kind)
	fmt.Fprintf(w, "  framework        %s\n", orDetect(d.Framework))
	fmt.Fprintf(w, "  forge            %s\n", orDefault(string(d.Forge), "github (default)"))
	fmt.Fprintf(w, "  source           %s\n", d.SourcePath())
	fmt.Fprintf(w, "  frontend_dir     %s\n", d.FrontendDir)
	if d.Kind == config.KindSync {
		fmt.Fprintf(w, "  backend_dir      %s\n", d.BackendDir)
		fmt.Fprintf(w, "  api_prefixes     %s\n", strings.Join(d.APIPrefixes, ", "))
		fmt.Fprintf(w, "  db_file          %s\n", d.dbFileOrDefault())
		fmt.Fprintf(w, "  idle_timeout     %s\n", d.IdleTimeout)
		fmt.Fprintf(w, "  always_on        %t\n", d.AlwaysOn)
		if len(d.Env) > 0 {
			fmt.Fprintf(w, "  env              %s\n", strings.Join(sortedEnvKeys(d.Env), ", "))
		}
		if len(d.Guarded) > 0 {
			for _, g := range d.Guarded {
				fmt.Fprintf(w, "  guarded route    %s?%s (%s)\n", g.Path, g.Param, g.Policy)
			}
		}
	}
}

func printResult(w io.Writer, d *Draft) error {
	block, err := d.JSON()
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "\n── Add this to the \"apps\" array in apps.json %s\n\n", strings.Repeat("─", 17))
	fmt.Fprintln(w, indent(block, "  "))

	fmt.Fprintf(w, "\n── Then run %s\n", strings.Repeat("─", 50))
	for _, c := range d.Commands() {
		fmt.Fprintf(w, "\n  %s\n", c.Run)
		fmt.Fprintf(w, "      %s\n", c.Why)
		if c.Note != "" {
			fmt.Fprintf(w, "      note: %s\n", c.Note)
		}
	}
	fmt.Fprintln(w)
	return nil
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// splitList turns "a, b ,c" into three entries, dropping empties so a trailing
// comma is not a path.
func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return false }) // preserve input order
	return out
}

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
