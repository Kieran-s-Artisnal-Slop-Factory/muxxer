// The administrator's backup schedules: set them up, see what they have kept,
// run one by hand, download a snapshot.
//
// Everything destructive is deliberately absent or soft. Deleting a schedule
// leaves its snapshots on disk, the same way deleting a user leaves their
// instance directory: a backup is the thing you want to still exist after a
// mis-click, so no control here removes one. Pruning is the only deletion, and
// it is the schedule's own retention rule doing its job.
package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"muxxerr/internal/backup"
	"muxxerr/internal/config"
	"muxxerr/internal/store"
)

// SetBackups wires the scheduler after construction, the same way the exporter
// is: the service is built and started by cmd/mux, which also owns its
// lifetime, and the admin pages only borrow it.
func (s *Server) SetBackups(b *backup.Service) { s.backups = b }

// adminBackup is one schedule as the admin table shows it.
type adminBackup struct {
	ID    int64
	Label string
	// Every is prose ("every day"); EveryShort the form value ("1d").
	Every      string
	EveryShort string
	Keep       int
	LastRun    string // "" until the first run
	LastResult string
	NextRun    string
	Count      int
	Size       string
	Dir        string
}

// adminBackupsView is the data for both the card on /admin and the listing
// page at /admin/backups.
type adminBackupsView struct {
	Page PageData
	// Schedules in the order they were created.
	Schedules []adminBackup
	// Snapshots maps a schedule id to what it has kept — only filled for the
	// listing page, which is the one that shows files.
	Snapshots map[int64][]adminSnapshot
	// Root is the backups directory on disk, shown so an operator knows where
	// the files are for their own off-site copy.
	Root string
	// SyncApps says whether there is anything a backup could ever contain; a
	// server with only static apps gets a sentence instead of a form.
	SyncApps bool
}

type adminSnapshot struct {
	Username string
	App      string
	Name     string
	Taken    string
	Size     string
	URL      string
}

// backupsView assembles the schedule table. withFiles also lists every
// snapshot, which the dashboard card does not need and the listing page does.
// Page is the caller's to fill: the admin page embeds this in its own view.
func (s *Server) backupsView(ctx context.Context, withFiles bool) (adminBackupsView, error) {
	v := adminBackupsView{Root: s.backups.Root()}
	for i := range s.cfg.Apps {
		if s.cfg.Apps[i].Kind == config.KindSync {
			v.SyncApps = true
			break
		}
	}
	schedules, err := s.store.ListBackupSchedules(ctx)
	if err != nil {
		return v, err
	}
	now := time.Now()
	for _, sc := range schedules {
		row := adminBackup{
			ID: sc.ID, Label: sc.Label,
			Every: backup.FormatEvery(sc.Every), EveryShort: backup.ShortEvery(sc.Every),
			Keep: sc.Keep, LastResult: sc.LastResult, Dir: s.backups.Dir(sc),
		}
		if sc.LastRunAt != nil {
			row.LastRun = sc.LastRunAt.Local().Format("2006-01-02 15:04")
		}
		next := backup.NextRun(sc, now)
		if next.Before(now) || next.Equal(now) {
			row.NextRun = "within a minute"
		} else {
			row.NextRun = next.Local().Format("2006-01-02 15:04")
		}
		count, bytes := s.backups.Summary(sc)
		row.Count, row.Size = count, humanBytes(bytes)
		v.Schedules = append(v.Schedules, row)
		if withFiles {
			snaps, err := s.backups.Snapshots(sc)
			if err != nil {
				slog.Warn("list snapshots", "schedule", sc.ID, "error", err)
				continue
			}
			if v.Snapshots == nil {
				v.Snapshots = map[int64][]adminSnapshot{}
			}
			rows := []adminSnapshot{}
			for _, sn := range snaps {
				rows = append(rows, adminSnapshot{
					Username: sn.Username, App: sn.App, Name: sn.Name,
					Taken: sn.TakenAt.Local().Format("2006-01-02 15:04:05"),
					Size:  humanBytes(sn.Size),
					URL:   fmt.Sprintf("/admin/backups/%d/%s/%s/%s", sc.ID, sn.Username, sn.App, sn.Name),
				})
			}
			v.Snapshots[sc.ID] = rows
		}
	}
	return v, nil
}

// HandleAdminBackups is the listing page: every schedule and every file it has
// kept, with a download link on each.
func (s *Server) HandleAdminBackups(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	v, err := s.backupsView(r.Context(), true)
	if err != nil {
		slog.Error("list backup schedules", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "Could not load the backups.")
		return
	}
	v.Page = s.page(w, r, "Backups")
	s.render(w, r, "backups", http.StatusOK, v)
}

// Limits on what the form accepts. The label is a directory name's worth of
// text; keep is bounded because "keep 10,000" is not a retention policy, it is
// a disk that fills up.
const (
	maxBackupLabel = 60
	maxBackupKeep  = 365
)

// HandleAdminBackupCreate adds a schedule. Validation errors come back as a
// flash on the admin page rather than an error page, since the form is one
// card among several and the person is still looking at it.
func (s *Server) HandleAdminBackupCreate(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	back := func(msg string) {
		s.setFlash(w, msg)
		http.Redirect(w, r, "/admin#backups", http.StatusSeeOther)
	}
	label := strings.TrimSpace(r.PostFormValue("label"))
	switch {
	case label == "":
		back("Give the backup a name — \"Daily\", \"Weekly\", whatever you will recognise in a list.")
		return
	case len(label) > maxBackupLabel:
		back(fmt.Sprintf("That name is too long — %d characters at most.", maxBackupLabel))
		return
	}
	every, err := backup.ParseEvery(r.PostFormValue("every"))
	if err != nil {
		back("Frequency: " + err.Error() + ".")
		return
	}
	keep, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("keep")))
	if err != nil || keep < 1 || keep > maxBackupKeep {
		back(fmt.Sprintf("Keep how many? A whole number from 1 to %d.", maxBackupKeep))
		return
	}
	sc, err := s.store.AddBackupSchedule(r.Context(), label, every, keep)
	if err != nil {
		slog.Error("add backup schedule", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "Could not save that schedule.")
		return
	}
	s.audit(r, admin.Username, "backup.schedule.add", sc.Label,
		fmt.Sprintf("%s, keep %d", backup.FormatEvery(every), keep))
	back(fmt.Sprintf("%s is set up: %s, keeping the last %d. The first run happens within a minute.",
		sc.Label, backup.FormatEvery(every), keep))
}

// backupTarget resolves {id} to a schedule, for the per-schedule actions.
func (s *Server) backupTarget(w http.ResponseWriter, r *http.Request, post bool) (*store.User, *store.BackupSchedule, bool) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return nil, nil, false
	}
	if post && !s.checkCSRF(w, r) {
		return nil, nil, false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "That is not a valid schedule id.")
		return nil, nil, false
	}
	sc, err := s.store.BackupScheduleByID(r.Context(), id)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "No such backup schedule.")
		return nil, nil, false
	}
	return admin, sc, true
}

// HandleAdminBackupRun runs one schedule now. It runs to completion before
// answering — the request is a person pressing a button and waiting to see what
// happened — but on a context of its own, so closing the tab does not abandon a
// half-written set of snapshots. A manual run counts as a run: the next
// scheduled one is one interval later.
func (s *Server) HandleAdminBackupRun(w http.ResponseWriter, r *http.Request) {
	admin, sc, ok := s.backupTarget(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	rep, err := s.backups.Run(ctx, sc)
	if err != nil {
		slog.Error("run backup", "schedule", sc.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "The backup could not run: "+err.Error())
		return
	}
	s.audit(r, admin.Username, "backup.run", sc.Label, rep.String())
	msg := sc.Label + " ran: " + rep.String() + "."
	if len(rep.Errors) > 0 {
		msg += " " + strings.Join(rep.Errors, "; ") + "."
	}
	s.setFlash(w, msg)
	http.Redirect(w, r, "/admin#backups", http.StatusSeeOther)
}

// HandleAdminBackupDelete forgets a schedule and says where its files still are.
func (s *Server) HandleAdminBackupDelete(w http.ResponseWriter, r *http.Request) {
	admin, sc, ok := s.backupTarget(w, r, true)
	if !ok {
		return
	}
	if err := s.store.DeleteBackupSchedule(r.Context(), sc.ID); err != nil {
		slog.Error("delete backup schedule", "schedule", sc.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "Could not remove that schedule.")
		return
	}
	dir := s.backups.Dir(sc)
	s.audit(r, admin.Username, "backup.schedule.delete", sc.Label, "snapshots kept at "+dir)
	s.setFlash(w, sc.Label+" is removed. Its snapshots are still on disk at "+dir+" — delete them by hand if you mean to.")
	http.Redirect(w, r, "/admin#backups", http.StatusSeeOther)
}

// HandleAdminBackupDownload serves one snapshot. It is a file this gateway
// wrote, already a consistent VACUUM INTO copy, so unlike the live exports there
// is nothing to snapshot first — but it is still somebody's data leaving the
// server, so it is audited like an export.
func (s *Server) HandleAdminBackupDownload(w http.ResponseWriter, r *http.Request) {
	admin, sc, ok := s.backupTarget(w, r, false)
	if !ok {
		return
	}
	username, app, name := r.PathValue("user"), r.PathValue("app"), r.PathValue("file")
	path, err := s.backups.SnapshotPath(sc, username, app, name)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "No such snapshot.")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "No such snapshot.")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "Could not read the snapshot.")
		return
	}
	s.audit(r, admin.Username, "backup.download", username+"/"+app, sc.Label+" "+name)
	// The three parts were validated by SnapshotPath to the shape of a
	// username, an app name and a snapshot name, none of which can carry a
	// quote or a path separator.
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", `attachment; filename="`+username+"-"+app+"-"+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}
