// The --web interface: the same questions as the CLI, in a browser.
//
// One page, one embedded HTML file, no build step and no external requests —
// the same rules the gateway's own UI follows, for the same reason. A tool whose
// job is to help you configure a self-hosted gateway has no business fetching a
// stylesheet from someone else's CDN.
//
// The server holds no state. The form posts its whole draft to /api/render and
// gets back the JSON block, the commands and any problems; refreshing loses
// nothing that was not already in the page. That also means two people could run
// it at once without interfering, though there is no reason to.
//
// It binds loopback by default. This prints shell commands and reads nothing,
// so it is not dangerous — but it is a tool, not a service, and a tool that
// listens on every interface by default is a habit worth not forming.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed form.html
var formHTML []byte

func serveWeb(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", handleForm)
	mux.HandleFunc("POST /api/render", handleRender)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	fmt.Fprintf(os.Stderr, "\nmuxaddapp — open http://%s\n\n"+
		"Nothing is written and no git command is run. Ctrl-C when you are done.\n\n", ln.Addr())

	srv := &http.Server{
		Handler: mux,
		// A form on localhost, but the timeouts are here because a server
		// without them is a habit, not because anyone is attacking this.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	return srv.Serve(ln)
}

func handleForm(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(formHTML)
}

// renderResponse is what the Result tab renders. Problems travel with the
// output rather than instead of it: seeing the block you would get, next to
// what is wrong with it, is more useful than being refused.
type renderResponse struct {
	JSON     string    `json:"json"`
	Commands []Command `json:"commands"`
	Problems []Problem `json:"problems"`
	Summary  []pair    `json:"summary"`
}

type pair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func handleRender(w http.ResponseWriter, r *http.Request) {
	// A megabyte is far more than any draft, and bounding it means a stray
	// upload cannot make this the reason the machine runs out of memory.
	var d Draft
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&d); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	normalise(&d)

	block, err := d.JSON()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, renderResponse{
		JSON:     block,
		Commands: d.Commands(),
		Problems: d.Validate(),
		Summary:  summarise(&d),
	})
}

// normalise fills in what the form leaves out, so a half-completed draft renders
// something sensible rather than a block full of empty strings. It is the same
// set of defaults NewDraft applies; the form starts from those, and this is the
// backstop for a field somebody cleared.
func normalise(d *Draft) {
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

func summarise(d *Draft) []pair {
	out := []pair{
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
			pair{"backend_dir", d.BackendDir},
			pair{"api_prefixes", joinStrings(d.APIPrefixes, ", ")},
			pair{"db_file", d.dbFileOrDefault()},
			pair{"idle_timeout", d.IdleTimeout},
			pair{"always_on", fmt.Sprintf("%t", d.AlwaysOn)},
		)
		if len(d.Env) > 0 {
			out = append(out, pair{"env", joinStrings(sortedEnvKeys(d.Env), ", ")})
		}
		for _, g := range d.Guarded {
			out = append(out, pair{"guarded route", g.Path + "?" + g.Param + " (" + g.Policy + ")"})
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
