// The browser interface: the same questions as the CLI, as one page.
//
// One embedded HTML file, no build step and no external requests — the same
// rules the gateway's own UI follows, for the same reason. A tool whose job is
// to help you configure a self-hosted gateway has no business fetching a
// stylesheet from someone else's CDN.
//
// The handlers hold no state. The form posts its whole draft to api/render and
// gets back the JSON block, the commands and any problems; refreshing loses
// nothing that was not already in the page. The URL is relative on purpose: the
// page is served at / by `muxaddapp --web` and at /tools/addapp/ inside the
// gateway, and the same bytes have to work from both. That is the one thing a
// caller mounting these must get right — the form lives at a path ending in a
// slash, and the render endpoint is api/render beneath it.
package addapp

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
)

//go:embed form.html
var formHTML []byte

// backMarker is where the page accepts a link back to whatever mounted it. The
// standalone tool has nowhere to go back to and leaves it empty; the gateway
// puts its dashboard there.
const backMarker = "<!--ADDAPP_BACK-->"

// FormOptions is what differs between the two places the form is served.
type FormOptions struct {
	// BackURL and BackLabel render a link under the page title. Both empty means
	// no link, which is what the standalone tool wants.
	BackURL   string
	BackLabel string
}

// ServeForm writes the page. It answers only the exact path it is mounted on:
// anything deeper is a 404, so a typo cannot be mistaken for a second page.
func ServeForm(w http.ResponseWriter, r *http.Request, opts FormOptions) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(Form(opts))
}

// Form is the page as bytes, with the back link filled in. Exposed so a test can
// check the page without a request.
func Form(opts FormOptions) []byte {
	link := ""
	if opts.BackURL != "" {
		label := opts.BackLabel
		if label == "" {
			label = "Back"
		}
		link = fmt.Sprintf(`<p class="back"><a href="%s">&larr; %s</a></p>`,
			html.EscapeString(opts.BackURL), html.EscapeString(label))
	}
	return bytes.Replace(formHTML, []byte(backMarker), []byte(link), 1)
}

// RenderResponse is what the Result tab renders. Problems travel with the
// output rather than instead of it: seeing the block you would get, next to
// what is wrong with it, is more useful than being refused.
type RenderResponse struct {
	JSON     string    `json:"json"`
	Commands []Command `json:"commands"`
	Problems []Problem `json:"problems"`
	Summary  []Pair    `json:"summary"`
}

// Pair is one row of the review tab, and of the CLI's summary.
type Pair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ServeRender turns a posted draft into the block, the commands and the
// problems. It is a pure function of its input dressed as an endpoint.
func ServeRender(w http.ResponseWriter, r *http.Request) {
	// A megabyte is far more than any draft, and bounding it means a stray
	// upload cannot make this the reason the machine runs out of memory.
	var d Draft
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&d); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	Normalise(&d)

	block, err := d.JSON()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, RenderResponse{
		JSON:     block,
		Commands: d.Commands(),
		Problems: d.Validate(),
		Summary:  Summarise(&d),
	})
}

// Handler is the standalone mounting: the form at / and the render endpoint at
// /api/render, with nothing else served. The gateway mounts the two functions
// itself, behind its own authentication, at its own paths.
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		ServeForm(w, r, FormOptions{})
	})
	mux.HandleFunc("POST /api/render", ServeRender)
	return mux
}

// Normalise fills in what the form leaves out, so a half-completed draft renders
// something sensible rather than a block full of empty strings. It is the same
// set of defaults NewDraft applies; the form starts from those, and this is the
// backstop for a field somebody cleared.
func Normalise(d *Draft) {
	def := NewDraft()
	if d.Kind == "" {
		d.Kind = def.Kind
	}
	if d.SourceKind == "" {
		d.SourceKind = def.SourceKind
	}
	if d.FrontendDir == "" {
		d.FrontendDir = def.FrontendDir
	}
	if d.Kind == "sync" && d.BackendDir == "" {
		d.BackendDir = def.BackendDir
	}
	if d.BasePlaceholder == "" {
		d.BasePlaceholder = def.BasePlaceholder
	}
	if d.Kind == "sync" {
		if d.HealthPath == "" {
			d.HealthPath = def.HealthPath
		}
		if d.BackupPath == "" {
			d.BackupPath = def.BackupPath
		}
		if len(d.APIPrefixes) == 0 {
			d.APIPrefixes = def.APIPrefixes
		}
		if d.IdleTimeout == "" {
			d.IdleTimeout = def.IdleTimeout
		}
	}
	if d.Env == nil {
		d.Env = map[string]string{}
	}
}

// Summarise is the review table: every field that ended up in the draft, in
// the order the annotated example in adding-an-app.md lists them. The CLI prints
// the same rows, so the two interfaces cannot disagree about what was entered.
func Summarise(d *Draft) []Pair {
	out := []Pair{
		{"name", d.Name},
		{"title", d.titleOrName()},
		{"description", d.Description},
		{"kind", string(d.Kind)},
		{"framework", orDetect(d.Framework)},
		{"forge", orDefault(string(d.Forge), "github (default)")},
		{"source", d.SourcePath()},
		{"frontend_dir", d.FrontendDir},
	}
	if d.Kind == "sync" {
		out = append(out,
			Pair{"backend_dir", d.BackendDir},
			Pair{"api_prefixes", joinStrings(d.APIPrefixes, ", ")},
			Pair{"db_file", d.dbFileOrDefault()},
			Pair{"idle_timeout", d.IdleTimeout},
			Pair{"always_on", fmt.Sprintf("%t", d.AlwaysOn)},
		)
		if len(d.Env) > 0 {
			out = append(out, Pair{"env", joinStrings(sortedEnvKeys(d.Env), ", ")})
		}
		for _, g := range d.Guarded {
			out = append(out, Pair{"guarded route", g.Path + "?" + g.Param + " (" + g.Policy + ")"})
		}
	}
	return out
}

func joinStrings(in []string, sep string) string {
	out := ""
	for i, s := range in {
		if i > 0 {
			out += sep
		}
		out += s
	}
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
