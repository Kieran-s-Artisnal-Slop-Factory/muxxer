package web

import (
	"net/http"
	"strings"
	"testing"
)

// The muxaddapp form is mounted inside the gateway for administrators. Pin who
// can reach it, that the page arrives intact, and that the render endpoint
// answers a fetch with JSON in every case — a redirect to /login would be parsed
// as JSON by the page's script and fail with a message about a token.
func TestAddAppToolIsAdminOnly(t *testing.T) {
	e := newTestEnv(t)
	admin := e.session(e.user("kieran", true))
	user := e.session(e.user("alex", false))

	// Anonymous: the form redirects to login like every page.
	if rec := e.do(http.MethodGet, "/tools/addapp/", nil, nil); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anonymous GET /tools/addapp/ = %d %s, want a login redirect", rec.Code, rec.Header().Get("Location"))
	}
	// A signed-in non-admin is refused, not redirected.
	if rec := e.do(http.MethodGet, "/tools/addapp/", user, nil); rec.Code != http.StatusForbidden {
		t.Errorf("non-admin GET /tools/addapp/ = %d, want 403", rec.Code)
	}
	// An admin gets the page, with a way back to the dashboard.
	rec := e.do(http.MethodGet, "/tools/addapp/", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /tools/addapp/ = %d", rec.Code)
	}
	for _, want := range []string{`id="tab-basic"`, `id="tab-result"`, `fetch("api/render"`, `<a href="/">&larr; Back to Muxxerr</a>`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the mounted form is missing %q", want)
		}
	}
	// The bare path redirects to the slash form, because the page's fetch is
	// relative and would otherwise post to /tools/api/render.
	if rec := e.do(http.MethodGet, "/tools/addapp", admin, nil); rec.Code != http.StatusMovedPermanently ||
		rec.Header().Get("Location") != "/tools/addapp/" {
		t.Errorf("GET /tools/addapp = %d %s, want 301 to /tools/addapp/", rec.Code, rec.Header().Get("Location"))
	}

	// The render endpoint: JSON for everyone, 403 unless admin.
	for name, cookies := range map[string][]*http.Cookie{"anonymous": nil, "user": user} {
		rec := e.doJSON("/tools/addapp/api/render", cookies, `{"name":"notes"}`)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s POST api/render = %d, want 403", name, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s POST api/render content-type = %q, want JSON the page script can show", name, ct)
		}
	}
	rec = e.doJSON("/tools/addapp/api/render", admin, `{"name":"notes","kind":"static","source_kind":"submodule","repo_url":"https://example.com/notes.git","frontend_dir":"."}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `\"name\": \"notes\"`) {
		t.Errorf("admin POST api/render = %d: %s", rec.Code, rec.Body.String())
	}
}

// The Tools menu offers the form to administrators and to nobody else.
func TestToolsMenuOffersAddAppToAdminsOnly(t *testing.T) {
	e := newTestEnv(t)
	admin := e.session(e.user("kieran", true))
	user := e.session(e.user("alex", false))

	if rec := e.do(http.MethodGet, "/", admin, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/tools/addapp/"`) {
		t.Errorf("admin dashboard (%d) does not link to the add-app tool", rec.Code)
	}
	if rec := e.do(http.MethodGet, "/", user, nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `/tools/addapp/`) {
		t.Errorf("non-admin dashboard (%d) links to a tool it cannot use", rec.Code)
	}
}
