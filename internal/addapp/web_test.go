package addapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFormIsSelfContained(t *testing.T) {
	rec := httptest.NewRecorder()
	ServeForm(rec, httptest.NewRequest("GET", "/", nil), FormOptions{})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()

	// The same rule the gateway's own UI follows: no external requests. A tool
	// for configuring a self-hosted gateway has no business fetching anything
	// from someone else's server.
	for _, forbidden := range []string{"http://", "https://cdn", "<script src=", "<link rel=\"stylesheet\" href=\"http"} {
		if strings.Contains(body, forbidden) {
			// http:// appears in placeholder repository URLs, which is fine —
			// only a fetched resource matters.
			if forbidden == "http://" && !strings.Contains(body, "src=\"http") && !strings.Contains(body, "href=\"http") {
				continue
			}
			t.Errorf("the page reaches outside itself: %q", forbidden)
		}
	}
	for _, want := range []string{`id="tab-basic"`, `id="tab-settings"`, `id="tab-review"`, `id="tab-result"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the multi-step form is missing %s", want)
		}
	}
}

func TestRenderEndpoint(t *testing.T) {
	post := func(t *testing.T, body string) RenderResponse {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/render", strings.NewReader(body))
		rec := httptest.NewRecorder()
		ServeRender(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/render = %d: %s", rec.Code, rec.Body.String())
		}
		var out RenderResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return out
	}

	// A nearly-empty draft must still render something useful rather than
	// erroring: the form posts on every step, including the first.
	got := post(t, `{"name":"notes"}`)
	if !strings.Contains(got.JSON, `"name": "notes"`) {
		t.Errorf("block does not carry the name:\n%s", got.JSON)
	}
	if !strings.Contains(got.JSON, `"kind": "sync"`) {
		t.Error("an unset kind should normalise to sync, matching the config default")
	}
	if len(got.Problems) == 0 {
		t.Error("a draft with no repository URL should report a problem")
	}

	// The static path, complete.
	got = post(t, `{"name":"notes","kind":"static","framework":"sveltekit","forge":"gitea",
		"source_kind":"submodule","repo_url":"https://git.example.com/me/notes.git",
		"branch":"master","frontend_dir":"."}`)
	if len(got.Problems) != 0 {
		t.Errorf("a complete static draft reported problems: %+v", got.Problems)
	}
	if strings.Contains(got.JSON, "db_file") || strings.Contains(got.JSON, "api_prefixes") {
		t.Errorf("static block carries sync-only keys:\n%s", got.JSON)
	}
	if len(got.Commands) == 0 || !strings.Contains(got.Commands[0].Run, "git submodule add -b master") {
		t.Errorf("commands are wrong: %+v", got.Commands)
	}
	if len(got.Summary) == 0 {
		t.Error("the review tab has nothing to show")
	}

	// Malformed input is a 400, not a panic.
	req := httptest.NewRequest("POST", "/api/render", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	ServeRender(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body = %d, want 400", rec.Code)
	}
}

// The gateway fills the back marker with a link to its dashboard; the standalone
// tool leaves it empty. Either way the marker itself must not ship, and a
// hostile label must not become markup.
func TestFormBackLink(t *testing.T) {
	plain := string(Form(FormOptions{}))
	if strings.Contains(plain, backMarker) {
		t.Error("the back marker leaked into the standalone page")
	}
	if strings.Contains(plain, `class="back"`) {
		t.Error("standalone page has a back link with nowhere to go")
	}
	linked := string(Form(FormOptions{BackURL: "/", BackLabel: `Back to <b>Muxxerr</b>`}))
	if !strings.Contains(linked, `<p class="back"><a href="/">&larr; Back to &lt;b&gt;Muxxerr&lt;/b&gt;</a></p>`) {
		t.Errorf("back link not rendered, or not escaped:\n%s", linked[:600])
	}
	if strings.Contains(linked, backMarker) {
		t.Error("the back marker leaked into the gateway page")
	}
}

// The standalone mounting serves exactly two things. A typo'd path must be a
// 404 and not the form again, or a person would think there was a second page.
func TestHandlerServesOnlyTheFormAndTheEndpoint(t *testing.T) {
	h := Handler()
	get := func(path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code
	}
	if got := get("/"); got != http.StatusOK {
		t.Errorf("GET / = %d", got)
	}
	if got := get("/nope"); got != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", got)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/render", strings.NewReader(`{"name":"x"}`)))
	if rec.Code != http.StatusOK {
		t.Errorf("POST /api/render = %d", rec.Code)
	}
	// The page's one fetch must be relative, or mounting it anywhere but / breaks.
	if body := string(Form(FormOptions{})); !strings.Contains(body, `fetch("api/render"`) || strings.Contains(body, `fetch("/api/render"`) {
		t.Error("the form's fetch is not relative; it would break under the gateway's /tools/addapp/ mount")
	}
}
