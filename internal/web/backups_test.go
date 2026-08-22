package web

import (
	"database/sql"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxxerr/internal/backup"
)

// seedInstance gives a user a readerr instance with a real database on disk,
// which is what a backup has to find.
func (e *testEnv) seedInstance(username string, rows int) string {
	e.t.Helper()
	u, err := e.st.UserByName(e.t.Context(), username)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.AddInstance(e.t.Context(), u.ID, "readerr"); err != nil {
		e.t.Fatal(err)
	}
	dir := e.cfg.InstanceDir(username, "readerr")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.t.Fatal(err)
	}
	p := filepath.Join(dir, "readerr.db")
	db, err := sql.Open("sqlite", "file:"+p+"?_pragma=journal_mode(WAL)")
	if err != nil {
		e.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE links (id INTEGER PRIMARY KEY, url TEXT)`); err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i < rows; i++ {
		if _, err := db.Exec(`INSERT INTO links (url) VALUES (?)`, "https://example.com/"); err != nil {
			e.t.Fatal(err)
		}
	}
	return p
}

// The whole admin journey through the real router: set a schedule up from the
// form, see it in the table, run it, find the file on the listing page, download
// it, remove the schedule and find the file still there.
func TestBackupScheduleLifecycle(t *testing.T) {
	e := newTestEnv(t)
	admin := e.session(e.user("kieran", true))
	e.user("alex", false)
	e.seedInstance("alex", 7)

	// The card is there, with its form, before any schedule exists.
	rec := e.do(http.MethodGet, "/admin", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin = %d", rec.Code)
	}
	for _, want := range []string{`id="backups"`, `action="/admin/backups"`, `name="label"`, `name="every"`, `name="keep"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("admin page is missing %q", want)
		}
	}

	// Bad input comes back as a flash on the admin page, not an error page.
	for name, form := range map[string]url.Values{
		"no label":   {"label": {""}, "every": {"1d"}, "keep": {"3"}},
		"bad every":  {"label": {"Daily"}, "every": {"sometimes"}, "keep": {"3"}},
		"too often":  {"label": {"Daily"}, "every": {"1m"}, "keep": {"3"}},
		"keep zero":  {"label": {"Daily"}, "every": {"1d"}, "keep": {"0"}},
		"keep words": {"label": {"Daily"}, "every": {"1d"}, "keep": {"three"}},
	} {
		rec := e.do(http.MethodPost, "/admin/backups", admin, form)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin#backups" {
			t.Errorf("%s: %d %s, want a redirect back to the card", name, rec.Code, rec.Header().Get("Location"))
		}
		if !strings.Contains(rec.Header().Get("Set-Cookie"), flashCookie+"=") {
			t.Errorf("%s: no flash explaining the problem", name)
		}
	}
	if list, _ := e.st.ListBackupSchedules(t.Context()); len(list) != 0 {
		t.Fatalf("a rejected form created a schedule: %+v", list)
	}

	// A good one.
	rec = e.do(http.MethodPost, "/admin/backups", admin, url.Values{"label": {"Daily"}, "every": {"1d"}, "keep": {"2"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	list, _ := e.st.ListBackupSchedules(t.Context())
	if len(list) != 1 || list[0].Label != "Daily" || list[0].Keep != 2 || list[0].Every.Hours() != 24 {
		t.Fatalf("stored schedule: %+v", list)
	}
	id := list[0].ID
	rec = e.do(http.MethodGet, "/admin", admin, nil)
	for _, want := range []string{"Daily", "every day", "nothing yet", "within a minute", `action="/admin/backups/1/run"`, `action="/admin/backups/1/delete"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("admin page after create is missing %q", want)
		}
	}

	// Run it. The file lands under the schedule's directory and the table says so.
	rec = e.do(http.MethodPost, "/admin/backups/1/run", admin, url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("run = %d: %s", rec.Code, rec.Body.String())
	}
	snaps, err := backup.List(backup.ScheduleDir(e.cfg.BackupsDir(), id, "Daily"))
	if err != nil || len(snaps) != 1 || snaps[0].Username != "alex" || snaps[0].App != "readerr" {
		t.Fatalf("after run: %+v, %v", snaps, err)
	}
	rec = e.do(http.MethodGet, "/admin", admin, nil)
	if body := rec.Body.String(); !strings.Contains(body, "1 file,") || !strings.Contains(body, "1 snapshot") {
		t.Errorf("admin page does not reflect the run")
	}

	// The listing page shows the file with a download link; the download is
	// the database, intact.
	rec = e.do(http.MethodGet, "/admin/backups", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/backups = %d", rec.Code)
	}
	dl := "/admin/backups/1/alex/readerr/" + snaps[0].Name
	if !strings.Contains(rec.Body.String(), `href="`+dl+`"`) {
		t.Errorf("listing page has no download link %s:\n%s", dl, rec.Body.String())
	}
	rec = e.do(http.MethodGet, dl, admin, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/vnd.sqlite3" {
		t.Fatalf("download = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="alex-readerr-`) {
		t.Errorf("Content-Disposition = %q", rec.Header().Get("Content-Disposition"))
	}
	got := filepath.Join(t.TempDir(), "dl.db")
	os.WriteFile(got, rec.Body.Bytes(), 0o600)
	db, _ := sql.Open("sqlite", "file:"+got+"?mode=ro")
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM links`).Scan(&n); err != nil || n != 7 {
		t.Errorf("downloaded snapshot has %d rows, %v; want 7", n, err)
	}
	db.Close()

	// Downloads are audited, like exports; the run and the creation too.
	audit, _ := e.st.RecentAudit(t.Context(), 10)
	seen := map[string]bool{}
	for _, a := range audit {
		seen[a.Action] = true
	}
	for _, want := range []string{"backup.schedule.add", "backup.run", "backup.download"} {
		if !seen[want] {
			t.Errorf("no %s audit entry", want)
		}
	}

	// Anything that is not a snapshot name is a 404, whatever it resolves to.
	for _, bad := range []string{
		"/admin/backups/1/alex/readerr/readerr.db",
		"/admin/backups/1/alex/readerr/..%2F..%2F..%2Fmux.db",
		"/admin/backups/9/alex/readerr/" + snaps[0].Name,
	} {
		if rec := e.do(http.MethodGet, bad, admin, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", bad, rec.Code)
		}
	}

	// Remove the schedule: the row goes, the file stays, the flash says where.
	rec = e.do(http.MethodPost, "/admin/backups/1/delete", admin, url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d", rec.Code)
	}
	if list, _ := e.st.ListBackupSchedules(t.Context()); len(list) != 0 {
		t.Error("schedule not deleted")
	}
	if _, err := os.Stat(filepath.Join(backup.ScheduleDir(e.cfg.BackupsDir(), id, "Daily"), "alex", "readerr", snaps[0].Name)); err != nil {
		t.Error("deleting the schedule deleted its snapshot")
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "still+on+disk") {
		t.Errorf("flash does not say the files were kept: %s", rec.Header().Get("Set-Cookie"))
	}
}

// Two schedules keep separate sets. Run a keep-1 and a keep-3 rule three times
// each through the handlers and count what each has.
func TestBackupSchedulesKeepSeparateSets(t *testing.T) {
	e := newTestEnv(t)
	admin := e.session(e.user("kieran", true))
	e.user("alex", false)
	e.seedInstance("alex", 1)

	e.do(http.MethodPost, "/admin/backups", admin, url.Values{"label": {"Monthly"}, "every": {"30d"}, "keep": {"1"}})
	e.do(http.MethodPost, "/admin/backups", admin, url.Values{"label": {"Daily"}, "every": {"1d"}, "keep": {"3"}})
	for i := 0; i < 3; i++ {
		for _, id := range []string{"1", "2"} {
			if rec := e.do(http.MethodPost, "/admin/backups/"+id+"/run", admin, url.Values{}); rec.Code != http.StatusSeeOther {
				t.Fatalf("run %s = %d", id, rec.Code)
			}
		}
	}
	monthly, _ := backup.List(backup.ScheduleDir(e.cfg.BackupsDir(), 1, "Monthly"))
	daily, _ := backup.List(backup.ScheduleDir(e.cfg.BackupsDir(), 2, "Daily"))
	if len(monthly) != 1 || len(daily) != 3 {
		t.Errorf("monthly kept %d, daily kept %d; want 1 and 3", len(monthly), len(daily))
	}
}

// Only administrators see or touch any of this.
func TestBackupsAreAdminOnly(t *testing.T) {
	e := newTestEnv(t)
	user := e.session(e.user("alex", false))
	for _, c := range []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodGet, "/admin/backups", nil},
		{http.MethodPost, "/admin/backups", url.Values{"label": {"x"}, "every": {"1d"}, "keep": {"1"}}},
		{http.MethodPost, "/admin/backups/1/run", url.Values{}},
		{http.MethodPost, "/admin/backups/1/delete", url.Values{}},
		{http.MethodGet, "/admin/backups/1/alex/readerr/20260821T030000Z.db", nil},
	} {
		if rec := e.do(c.method, c.path, user, c.form); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as a user = %d, want 403", c.method, c.path, rec.Code)
		}
		if rec := e.do(c.method, c.path, nil, c.form); rec.Code != http.StatusSeeOther {
			t.Errorf("%s %s anonymous = %d, want a login redirect", c.method, c.path, rec.Code)
		}
	}
	// A POST without the CSRF token is refused even for an admin.
	admin := e.session(e.user("kieran", true))
	noCSRF := admin[:1]
	if rec := e.do(http.MethodPost, "/admin/backups", noCSRF, url.Values{"label": {"x"}, "every": {"1d"}, "keep": {"1"}}); rec.Code != http.StatusForbidden {
		t.Errorf("POST without CSRF = %d, want 403", rec.Code)
	}
}
