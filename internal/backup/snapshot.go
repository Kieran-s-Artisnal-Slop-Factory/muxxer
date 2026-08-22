package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Target is one database a schedule snapshots: a sync instance that actually
// has a file on disk. An instance that has been added but never opened has no
// database yet and is simply not a target this run.
type Target struct {
	Username string
	App      string
	// Path is the live database file.
	Path string
}

// Snapshot is one file a schedule has kept.
type Snapshot struct {
	Username string
	App      string
	// Name is the file name, which is also the download key: the timestamp,
	// an optional sequence number, and .db.
	Name    string
	Size    int64
	TakenAt time.Time
}

// Report is what one run of one schedule did.
type Report struct {
	// Snapshots is how many databases were copied; Pruned how many older copies
	// the retention rule then removed.
	Snapshots int
	Pruned    int
	// Errors are per-target failures. One database refusing to copy must not
	// stop the others, so they are collected rather than returned early.
	Errors []string
}

// String is the one-line summary stored on the schedule and shown in the admin
// table: "12 snapshots, 4 pruned" or "11 snapshots, 1 error".
func (r Report) String() string {
	s := fmt.Sprintf("%d %s", r.Snapshots, plural(r.Snapshots, "snapshot"))
	if r.Pruned > 0 {
		s += fmt.Sprintf(", %d pruned", r.Pruned)
	}
	if n := len(r.Errors); n > 0 {
		s += fmt.Sprintf(", %d %s", n, plural(n, "error"))
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// Stamp is the layout of a snapshot's file name: UTC, second precision, sortable
// as text. A second copy taken within the same second gets -2, -3, … appended
// before the extension.
const Stamp = "20060102T150405Z"

// snapshotRe recognises a file this package wrote and nothing else, so pruning
// never deletes something a person put in the directory by hand.
var snapshotRe = regexp.MustCompile(`^(\d{8}T\d{6}Z)(?:-(\d+))?\.db$`)

// ParseSnapshotName returns the time and sequence of a snapshot file name, or
// false for anything that is not one.
func ParseSnapshotName(name string) (at time.Time, seq int, ok bool) {
	m := snapshotRe.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, 0, false
	}
	t, err := time.Parse(Stamp, m[1])
	if err != nil {
		return time.Time{}, 0, false
	}
	if m[2] != "" {
		seq, _ = strconv.Atoi(m[2])
	}
	return t, seq, true
}

// Slug reduces a label to something safe in a path: lowercase, letters digits
// and dashes, at most 40 characters. It is only the human-readable half of a
// schedule's directory name — the id in front of it is what makes it unique —
// so two schedules called "daily" are "3-daily" and "7-daily", not a collision.
func Slug(label string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(label) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// ScheduleDir is the directory one schedule owns under the backups root.
func ScheduleDir(root string, id int64, label string) string {
	name := strconv.FormatInt(id, 10)
	if s := Slug(label); s != "" {
		name += "-" + s
	}
	return filepath.Join(root, name)
}

// SnapshotAll copies every target into dir/<user>/<app>/<stamp>.db and then
// prunes each instance directory down to keep files. It is one schedule's whole
// run, without any knowledge of where the schedule came from.
func SnapshotAll(ctx context.Context, dir string, targets []Target, keep int, now time.Time) Report {
	var r Report
	stamp := now.UTC().Format(Stamp)
	for _, t := range targets {
		if ctx.Err() != nil {
			r.Errors = append(r.Errors, "stopped: "+ctx.Err().Error())
			return r
		}
		instDir := filepath.Join(dir, t.Username, t.App)
		if err := os.MkdirAll(instDir, 0o700); err != nil {
			r.Errors = append(r.Errors, fmt.Sprintf("%s/%s: %v", t.Username, t.App, err))
			continue
		}
		dst, err := freeName(instDir, stamp)
		if err != nil {
			r.Errors = append(r.Errors, fmt.Sprintf("%s/%s: %v", t.Username, t.App, err))
			continue
		}
		if err := VacuumInto(ctx, t.Path, dst); err != nil {
			// A partial file must not be left looking like a snapshot.
			_ = os.Remove(dst)
			r.Errors = append(r.Errors, fmt.Sprintf("%s/%s: %v", t.Username, t.App, err))
			continue
		}
		r.Snapshots++
		n, err := Prune(instDir, keep)
		if err != nil {
			r.Errors = append(r.Errors, fmt.Sprintf("%s/%s: prune: %v", t.Username, t.App, err))
		}
		r.Pruned += n
	}
	return r
}

// freeName picks <stamp>.db, or <stamp>-2.db, -3.db … if a copy from the same
// second already exists. VACUUM INTO refuses to overwrite, which is the right
// default; this just keeps a quick second "Run now" from being an error.
func freeName(dir, stamp string) (string, error) {
	for seq := 1; seq < 1000; seq++ {
		name := stamp + ".db"
		if seq > 1 {
			name = fmt.Sprintf("%s-%d.db", stamp, seq)
		}
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
	}
	return "", errors.New("too many snapshots in one second")
}

// Prune keeps the newest keep snapshots in one instance directory and deletes
// the rest. Files that are not snapshots are never touched. keep < 1 keeps one:
// a schedule that keeps nothing is not a schedule, and the form refuses it
// anyway.
func Prune(instDir string, keep int) (int, error) {
	if keep < 1 {
		keep = 1
	}
	snaps, err := listDir(instDir)
	if err != nil {
		return 0, err
	}
	sortNewestFirst(snaps)
	removed := 0
	for _, s := range snaps[min(keep, len(snaps)):] {
		if err := os.Remove(filepath.Join(instDir, s.Name)); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// List returns every snapshot under a schedule directory, newest first within
// each instance and instances in name order. A missing directory is an empty
// list: a schedule that has never run has nothing to show, not an error.
func List(dir string) ([]Snapshot, error) {
	var out []Snapshot
	users, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if !u.IsDir() {
			continue
		}
		apps, err := os.ReadDir(filepath.Join(dir, u.Name()))
		if err != nil {
			return nil, err
		}
		for _, a := range apps {
			if !a.IsDir() {
				continue
			}
			snaps, err := listDir(filepath.Join(dir, u.Name(), a.Name()))
			if err != nil {
				return nil, err
			}
			sortNewestFirst(snaps)
			for _, s := range snaps {
				s.Username, s.App = u.Name(), a.Name()
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// Summary is the count and total size of a schedule's snapshots, for the admin
// table.
func Summary(dir string) (count int, bytes int64) {
	snaps, _ := List(dir)
	for _, s := range snaps {
		count++
		bytes += s.Size
	}
	return count, bytes
}

// listDir reads one instance directory. Only files this package wrote count.
func listDir(instDir string) ([]Snapshot, error) {
	entries, err := os.ReadDir(instDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Snapshot
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		at, _, ok := ParseSnapshotName(e.Name())
		if !ok {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Snapshot{Name: e.Name(), Size: fi.Size(), TakenAt: at})
	}
	return out, nil
}

// sortNewestFirst orders by the time in the name, then by sequence number —
// not by file name, where "…Z-2.db" would sort before "…Z.db" because '-' is
// less than '.'.
func sortNewestFirst(snaps []Snapshot) {
	sort.SliceStable(snaps, func(i, j int) bool {
		ti, si, _ := ParseSnapshotName(snaps[i].Name)
		tj, sj, _ := ParseSnapshotName(snaps[j].Name)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return si > sj
	})
}

// SnapshotPath resolves a download request to a file under a schedule
// directory, refusing anything that is not exactly <user>/<app>/<snapshot>.
// The three parts come from a URL, so each is checked on its own terms rather
// than joined and cleaned: a name that is not a snapshot name is not a file
// this package serves, whatever else it might resolve to.
func SnapshotPath(dir, username, app, name string) (string, error) {
	if !segmentRe.MatchString(username) || !segmentRe.MatchString(app) {
		return "", errors.New("not a snapshot")
	}
	if _, _, ok := ParseSnapshotName(name); !ok {
		return "", errors.New("not a snapshot")
	}
	p := filepath.Join(dir, username, app, name)
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return "", errors.New("no such snapshot")
	}
	return p, nil
}

// segmentRe is the shape of a username or app name: the gateway's own rules
// are stricter, and anything that passes them passes this.
var segmentRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,30}$`)
