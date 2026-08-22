package web

// An in-process gateway for handler tests: a real store in a temp directory,
// the real router, real cookies — everything except a listening socket and a
// child process. The integration suites under test/ cover the socket and the
// children; this is for the handlers whose behaviour depends on who is signed
// in and what is in the database, which the template-only tests cannot reach.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muxxerr/internal/auth"
	"muxxerr/internal/backup"
	"muxxerr/internal/config"
	"muxxerr/internal/gateway"
	"muxxerr/internal/store"
	"muxxerr/internal/supervisor"
)

type testEnv struct {
	t   *testing.T
	cfg *config.Config
	st  *store.Store
	srv *Server
	h   http.Handler
	dir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Dir: dir,
		Site: config.Site{
			Addr:       "127.0.0.1:0",
			DataDir:    filepath.Join(dir, "data"),
			RuntimeDir: filepath.Join(dir, "runtime"),
			SessionTTL: config.Duration(time.Hour),
		},
		Apps: []config.App{
			{
				Name: "readerr", Title: "Readerr", Kind: config.KindSync, Source: "apps/readerr",
				DBFile: "readerr.db", HealthPath: "/healthz", APIPrefixes: []string{"/sync/", "/healthz"},
				BasePlaceholder: config.DefaultPlaceholder,
			},
			{
				Name: "notes", Title: "Notes", Kind: config.KindStatic, Source: "apps/notes",
				BasePlaceholder: config.DefaultPlaceholder,
			},
		},
	}
	if err := os.MkdirAll(cfg.Site.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.AuthDBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	sup := supervisor.New(cfg)
	t.Cleanup(sup.StopAll)

	pepper := auth.Pepper([]byte("0123456789abcdef0123456789abcdef"))
	srv, err := New(cfg, st, pepper, sup, nil)
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	gw := gateway.New(cfg, st, sup, srv)
	srv.SetExporter(gw)
	srv.SetBackups(backup.New(cfg, st))
	return &testEnv{t: t, cfg: cfg, st: st, srv: srv, h: Routes(srv, gw, cfg), dir: dir}
}

// user creates an account with the password "correct-horse-battery".
func (e *testEnv) user(name string, admin bool) *store.User {
	e.t.Helper()
	hash, err := auth.Hash(e.srv.pepper, "correct-horse-battery")
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.st.CreateUser(e.t.Context(), name, hash, hash, admin)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// session signs u in: a session cookie backed by a real row, plus a CSRF cookie
// whose value do() echoes into every POST, the way the templates do.
func (e *testEnv) session(u *store.User) []*http.Cookie {
	e.t.Helper()
	token, err := auth.NewSessionToken()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.CreateSession(e.t.Context(), token, u, time.Hour, "test", "127.0.0.1"); err != nil {
		e.t.Fatal(err)
	}
	return []*http.Cookie{
		{Name: sessionCookie, Value: token},
		{Name: csrfCookie, Value: strings.Repeat("c", 40)},
	}
}

// do performs one request through the full router. A non-nil form makes it a
// form POST with the CSRF token filled in; nil with a POST method sends an
// empty form (so a missing token can be tested by passing cookies without one).
func (e *testEnv) do(method, path string, cookies []*http.Cookie, form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	var body *strings.Reader
	if form != nil {
		for _, c := range cookies {
			if c.Name == csrfCookie && form.Get("csrf_token") == "" {
				form.Set("csrf_token", c.Value)
			}
		}
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// doJSON posts a JSON body, for the endpoints a page script calls.
func (e *testEnv) doJSON(path string, cookies []*http.Cookie, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}
