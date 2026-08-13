package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFormIsSelfContained(t *testing.T) {
	rec := httptest.NewRecorder()
	handleForm(rec, httptest.NewRequest("GET", "/", nil))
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
	post := func(t *testing.T, body string) renderResponse {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/render", strings.NewReader(body))
		rec := httptest.NewRecorder()
		handleRender(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/render = %d: %s", rec.Code, rec.Body.String())
		}
		var out renderResponse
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
	handleRender(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body = %d, want 400", rec.Code)
	}
}
