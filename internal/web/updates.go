// The update check on the admin page: is a newer version of each app upstream,
// and what would come with it.
//
// Results live in memory on the Server, not in the store. They describe the
// state of the network at one moment, they are cheap to regenerate, and a
// restart forgetting them is the right behaviour — the "Checked" time on the
// card is what tells an administrator how stale they are.
package web

import (
	"context"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"muxxerr/internal/markdown"
	"muxxerr/internal/updates"
)

// updateState is the last check's results, guarded because a check runs on a
// request and the admin page reads on another.
type updateState struct {
	mu      sync.Mutex
	results map[string]updates.Result
	at      time.Time
	running bool
}

// adminUpdate is one app's update status as the Configured apps card shows it.
type adminUpdate struct {
	// Checked is false until a check has run; the card then shows a hint
	// instead of a status.
	Checked bool
	State   updates.State
	// Summary is the one-line status: "up to date", "3 commits behind",
	// "could not check".
	Summary string
	// Reason explains an Unknown state.
	Reason   string
	Local    string
	Remote   string
	Upstream string
	// Review is the modal with the commits and the new changelog entries, or
	// nil when there is nothing to review.
	Review *releaseNotes
}

// updateFor shapes one app's result for the template.
func (s *Server) updateFor(name, title string) adminUpdate {
	s.updates.mu.Lock()
	r, ok := s.updates.results[name]
	s.updates.mu.Unlock()
	if !ok {
		return adminUpdate{}
	}
	u := adminUpdate{Checked: true, State: r.State, Reason: r.Reason, Local: r.Local, Remote: r.Remote, Upstream: r.Upstream}
	switch r.State {
	case updates.UpToDate:
		u.Summary = "up to date"
	case updates.Behind:
		u.Summary = fmt.Sprintf("%d %s behind", r.BehindBy, plural(r.BehindBy, "commit"))
		u.Review = reviewNotes(name, title, r)
	default:
		u.Summary = "could not check"
	}
	return u
}

// reviewNotes builds the review modal: the commits, then the changelog entries
// that are new upstream. It is assembled as markdown and rendered through the
// same escaping converter as every other app-authored text on the dashboard,
// so a commit subject cannot become markup.
func reviewNotes(name, title string, r updates.Result) *releaseNotes {
	var md strings.Builder
	fmt.Fprintf(&md, "## %d new %s on %s\n\n", r.BehindBy, plural(r.BehindBy, "commit"), r.Upstream)
	for _, c := range r.Commits {
		md.WriteString("- " + c + "\n")
	}
	if r.BehindBy > len(r.Commits) {
		fmt.Fprintf(&md, "- … and %d more\n", r.BehindBy-len(r.Commits))
	}
	switch {
	case r.ChangelogNew != "":
		md.WriteString("\n## New in CHANGELOG.md\n\n" + r.ChangelogNew + "\n")
	case r.ChangelogWhole != "":
		md.WriteString("\n## Upstream CHANGELOG.md\n\nThe local changelog could not be lined up with the upstream one — here is the whole file.\n\n" + r.ChangelogWhole + "\n")
	default:
		md.WriteString("\nThe update carries no CHANGELOG.md entries; the commits above are the whole story.\n")
	}
	return &releaseNotes{
		Kind: "update", Label: "changes to review", ID: name, Title: title,
		Commit: r.Local + " → " + r.Remote,
		HTML:   template.HTML(markdown.Render(md.String())),
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// HandleAdminCheckUpdates fetches every app's remote and records the results.
// It runs to completion before redirecting: the person pressed a button and is
// waiting for the answer, and a check is bounded per app. Two people pressing
// it at once get one check, not two fetches racing in the same checkout.
func (s *Server) HandleAdminCheckUpdates(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	s.updates.mu.Lock()
	if s.updates.running {
		s.updates.mu.Unlock()
		s.setFlash(w, "A check is already running — reload in a moment.")
		http.Redirect(w, r, "/admin#apps", http.StatusSeeOther)
		return
	}
	s.updates.running = true
	s.updates.mu.Unlock()
	defer func() {
		s.updates.mu.Lock()
		s.updates.running = false
		s.updates.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	results := make(map[string]updates.Result, len(s.cfg.Apps))
	behind, unknown := 0, 0
	for i := range s.cfg.Apps {
		a := &s.cfg.Apps[i]
		res := updates.Check(ctx, s.cfg, a)
		results[a.Name] = res
		switch res.State {
		case updates.Behind:
			behind++
		case updates.Unknown:
			unknown++
		}
		slog.Info("update check", "app", a.Name, "state", res.State, "behind", res.BehindBy, "reason", res.Reason)
	}
	s.updates.mu.Lock()
	s.updates.results, s.updates.at = results, time.Now()
	s.updates.mu.Unlock()

	s.audit(r, admin.Username, "apps.check", "", fmt.Sprintf("%d behind, %d could not be checked", behind, unknown))
	msg := fmt.Sprintf("Checked %d %s: ", len(results), plural(len(results), "app"))
	switch {
	case behind == 0 && unknown == 0:
		msg += "everything is up to date."
	case behind > 0:
		msg += fmt.Sprintf("%d %s an update to review", behind, map[bool]string{true: "has", false: "have"}[behind == 1])
		if unknown > 0 {
			msg += fmt.Sprintf(", %d could not be checked", unknown)
		}
		msg += "."
	default:
		msg += fmt.Sprintf("%d could not be checked — the reasons are on the card.", unknown)
	}
	s.setFlash(w, msg)
	http.Redirect(w, r, "/admin#apps", http.StatusSeeOther)
}

// updatesCheckedAt is when the last check ran, for the card; zero if never.
func (s *Server) updatesCheckedAt() string {
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	if s.updates.at.IsZero() {
		return ""
	}
	return s.updates.at.Local().Format("2006-01-02 15:04")
}
