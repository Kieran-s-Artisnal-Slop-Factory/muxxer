package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"muxxerr/internal/updates"
)

// The Configured apps card before and after a check, with every state the
// check can produce, and the review modal carrying the commits and the new
// changelog entries through the escaping renderer.
func TestAdminUpdateCard(t *testing.T) {
	e := newTestEnv(t)
	admin := e.session(e.user("kieran", true))

	rec := e.do(http.MethodGet, "/admin", admin, nil)
	body := rec.Body.String()
	for _, want := range []string{`action="/admin/apps/check"`, "Check for updates", "not checked yet"} {
		if !strings.Contains(body, want) {
			t.Errorf("before a check, admin page is missing %q", want)
		}
	}
	if strings.Contains(body, "Review changes") {
		t.Error("a Review button before any check")
	}

	// Inject results as a finished check would have left them.
	e.srv.updates.mu.Lock()
	e.srv.updates.at = time.Now()
	e.srv.updates.results = map[string]updates.Result{
		"readerr": {App: "readerr", State: updates.Behind, BehindBy: 2, Local: "aaaaaaaaa", Remote: "bbbbbbbbb", Upstream: "origin/main",
			Commits:      []string{"bbbbbbb fix <script>alert(1)</script>", "ccccccc add a thing"},
			ChangelogNew: "# 1.1.0\n\n- **bold** news\n"},
		"notes": {App: "notes", State: updates.Unknown, Reason: "the checkout has no origin remote to fetch from"},
	}
	e.srv.updates.mu.Unlock()

	rec = e.do(http.MethodGet, "/admin", admin, nil)
	body = rec.Body.String()
	for _, want := range []string{
		"2 commits behind",
		"Could not check",
		"the checkout has no origin remote to fetch from",
		`data-open-dialog="update-readerr"`,
		`<dialog class="changelog-dialog" id="update-readerr"`,
		"Readerr &mdash; changes to review",
		"<h2>2 new commits on origin/main</h2>",
		"<li>ccccccc add a thing</li>",
		"<h2>New in CHANGELOG.md</h2>",
		"<strong>bold</strong> news",
		"Last checked",
		"<code>aaaaaaaaa</code> against <code>origin/main</code>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("after a check, admin page is missing %q", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Error("a commit subject became live markup")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the hostile commit subject is not shown escaped")
	}

	// An up-to-date app shows as such, with no review button.
	e.srv.updates.mu.Lock()
	e.srv.updates.results["notes"] = updates.Result{App: "notes", State: updates.UpToDate, Local: "ddddddddd", Remote: "ddddddddd", Upstream: "origin/main"}
	e.srv.updates.mu.Unlock()
	body = e.do(http.MethodGet, "/admin", admin, nil).Body.String()
	if !strings.Contains(body, "Up to date") || strings.Contains(body, `update-notes"`) {
		t.Error("up-to-date row is wrong")
	}
}

// The check itself runs real git against whatever the config points at. In the
// test config the sources do not exist, so every app is "could not check" with a
// reason — which is the honest answer and must not be an error page.
func TestAdminCheckUpdatesRunsAndReports(t *testing.T) {
	e := newTestEnv(t)
	admin := e.session(e.user("kieran", true))
	user := e.session(e.user("alex", false))

	if rec := e.do(http.MethodPost, "/admin/apps/check", user, url.Values{}); rec.Code != http.StatusForbidden {
		t.Errorf("non-admin check = %d", rec.Code)
	}
	rec := e.do(http.MethodPost, "/admin/apps/check", admin, url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin#apps" {
		t.Fatalf("check = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "could+not+be+checked") {
		t.Errorf("flash = %s", rec.Header().Get("Set-Cookie"))
	}
	body := e.do(http.MethodGet, "/admin", admin, nil).Body.String()
	if !strings.Contains(body, "Could not check") || !strings.Contains(body, "not a git checkout") {
		t.Error("admin page does not explain why the check could not be made")
	}
	audit, _ := e.st.RecentAudit(t.Context(), 5)
	if len(audit) == 0 || audit[0].Action != "apps.check" {
		t.Errorf("no apps.check audit entry: %+v", audit)
	}
}
