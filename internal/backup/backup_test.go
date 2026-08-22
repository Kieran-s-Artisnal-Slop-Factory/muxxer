package backup

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muxxerr/internal/config"
	"muxxerr/internal/store"
)

// ------------------------------------------------------------------ every

func TestParseEvery(t *testing.T) {
	good := map[string]time.Duration{
		"5m": 5 * time.Minute, "30 min": 30 * time.Minute, "12h": 12 * time.Hour,
		"1d": 24 * time.Hour, "1 day": 24 * time.Hour, "7d": 7 * 24 * time.Hour,
		"1w": 7 * 24 * time.Hour, "2 weeks": 14 * 24 * time.Hour, " 36h ": 36 * time.Hour,
		"90m": 90 * time.Minute, "1h30m": 90 * time.Minute, "365d": 365 * 24 * time.Hour,
	}
	for in, want := range good {
		got, err := ParseEvery(in)
		if err != nil || got != want {
			t.Errorf("ParseEvery(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	bad := []string{"", "daily", "1", "1x", "0d", "4m", "366d", "-1d", "1.5d", "1d1h"}
	for _, in := range bad {
		if got, err := ParseEvery(in); err == nil {
			t.Errorf("ParseEvery(%q) = %v, want an error", in, got)
		}
	}
	// The bound errors say what the bound is, in words.
	if _, err := ParseEvery("1m"); err == nil || !strings.Contains(err.Error(), "every 5 minutes") {
		t.Errorf("lower bound error = %v", err)
	}
}

func TestFormatEvery(t *testing.T) {
	cases := map[time.Duration]string{
		5 * time.Minute:      "every 5 minutes",
		time.Hour:            "every hour",
		6 * time.Hour:        "every 6 hours",
		24 * time.Hour:       "every day",
		3 * 24 * time.Hour:   "every 3 days",
		7 * 24 * time.Hour:   "every week",
		14 * 24 * time.Hour:  "every 2 weeks",
		30 * 24 * time.Hour:  "every 30 days",
		90 * time.Minute:     "every 90 minutes",
		365 * 24 * time.Hour: "every 365 days",
		36 * time.Hour:       "every 36 hours",
	}
	for d, want := range cases {
		if got := FormatEvery(d); got != want {
			t.Errorf("FormatEvery(%v) = %q, want %q", d, got, want)
		}
	}
	short := map[time.Duration]string{24 * time.Hour: "1d", 14 * 24 * time.Hour: "2w", 6 * time.Hour: "6h", 30 * time.Minute: "30m"}
	for d, want := range short {
		if got := ShortEvery(d); got != want {
			t.Errorf("ShortEvery(%v) = %q, want %q", d, got, want)
		}
	}
}

// ------------------------------------------------------------------ names

func TestSnapshotNames(t *testing.T) {
	at, seq, ok := ParseSnapshotName("20260821T150405Z.db")
	if !ok || seq != 0 || !at.Equal(time.Date(2026, 8, 21, 15, 4, 5, 0, time.UTC)) {
		t.Errorf("plain name: %v %d %v", at, seq, ok)
	}
	if _, seq, ok := ParseSnapshotName("20260821T150405Z-3.db"); !ok || seq != 3 {
		t.Errorf("sequenced name: %d %v", seq, ok)
	}
	for _, bad := range []string{"readerr.db", "20260821T150405Z.db-wal", "../20260821T150405Z.db", "20260821T150405Z.DB", "20260899T150405Z.db", ""} {
		if _, _, ok := ParseSnapshotName(bad); ok {
			t.Errorf("%q accepted as a snapshot name", bad)
		}
	}
	if got := Slug("Nightly  (keep 3) / Ünïcode!"); got != "nightly-keep-3-n-code" {
		t.Errorf("Slug = %q", got)
	}
	if got := Slug("---"); got != "" {
		t.Errorf("Slug of nothing = %q", got)
	}
	if got := filepath.Base(ScheduleDir("/r", 7, "Daily")); got != "7-daily" {
		t.Errorf("ScheduleDir = %q", got)
	}
	if got := filepath.Base(ScheduleDir("/r", 7, "!!!")); got != "7" {
		t.Errorf("ScheduleDir with an empty slug = %q", got)
	}
}

// ------------------------------------------------------------- snapshots

// makeDB creates a small SQLite database and returns its path.
func makeDB(t *testing.T, dir, name string, rows int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	db, err := sql.Open("sqlite", "file:"+p+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < rows; i++ {
		if _, err := db.Exec(`INSERT INTO t (v) VALUES (?)`, strings.Repeat("x", 100)); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func countRows(t *testing.T, p string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+p+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	var ic string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
		t.Fatalf("%s: integrity_check = %q, %v", p, ic, err)
	}
	return n
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	snaps, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(snaps))
	for _, s := range snaps {
		out = append(out, s.Username+"/"+s.App+"/"+s.Name)
	}
	return out
}

func TestSnapshotAllCopiesAndPrunes(t *testing.T) {
	src := t.TempDir()
	a := makeDB(t, src, "a.db", 10)
	b := makeDB(t, src, "b.db", 3)
	targets := []Target{{"alex", "readerr", a}, {"kieran", "readerr", b}}
	dir := filepath.Join(t.TempDir(), "1-daily")

	base := time.Date(2026, 8, 21, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		rep := SnapshotAll(context.Background(), dir, targets, 3, base.Add(time.Duration(i)*24*time.Hour))
		if len(rep.Errors) != 0 || rep.Snapshots != 2 {
			t.Fatalf("run %d: %+v", i, rep)
		}
		if i >= 3 && rep.Pruned != 2 {
			t.Errorf("run %d pruned %d, want 2 (one per instance)", i, rep.Pruned)
		}
	}
	got := names(t, dir)
	want := []string{
		"alex/readerr/20260825T030000Z.db", "alex/readerr/20260824T030000Z.db", "alex/readerr/20260823T030000Z.db",
		"kieran/readerr/20260825T030000Z.db", "kieran/readerr/20260824T030000Z.db", "kieran/readerr/20260823T030000Z.db",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("kept:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	// The copies are real, consistent databases with the right contents.
	if n := countRows(t, filepath.Join(dir, "alex", "readerr", "20260825T030000Z.db")); n != 10 {
		t.Errorf("alex snapshot has %d rows, want 10", n)
	}
	if n := countRows(t, filepath.Join(dir, "kieran", "readerr", "20260825T030000Z.db")); n != 3 {
		t.Errorf("kieran snapshot has %d rows, want 3", n)
	}
	count, bytes := Summary(dir)
	if count != 6 || bytes == 0 {
		t.Errorf("Summary = %d, %d", count, bytes)
	}
}

// The requirement the feature exists for, stated as a test: a monthly (keep 1),
// a weekly (keep 2) and a daily (keep 3) schedule, run over six weeks, leave
// exactly 1 + 2 + 3 files — and the monthly file is the one the monthly rule
// wrote, untouched by forty-odd daily runs.
func TestSchedulesDoNotClobberEachOther(t *testing.T) {
	src := t.TempDir()
	db := makeDB(t, src, "x.db", 1)
	targets := []Target{{"alex", "readerr", db}}
	root := t.TempDir()
	day := 24 * time.Hour
	monthly := ScheduleDir(root, 1, "monthly")
	weekly := ScheduleDir(root, 2, "weekly")
	daily := ScheduleDir(root, 3, "daily")

	start := time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)
	for d := 0; d < 42; d++ {
		now := start.Add(time.Duration(d) * day)
		if d%30 == 0 {
			SnapshotAll(context.Background(), monthly, targets, 1, now)
		}
		if d%7 == 0 {
			SnapshotAll(context.Background(), weekly, targets, 2, now)
		}
		SnapshotAll(context.Background(), daily, targets, 3, now)
	}
	check := func(dir string, want ...string) {
		t.Helper()
		got := names(t, dir)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s kept:\n  %s\nwant:\n  %s", filepath.Base(dir), strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
	check(monthly, "alex/readerr/20260131T020000Z.db")
	check(weekly, "alex/readerr/20260205T020000Z.db", "alex/readerr/20260129T020000Z.db")
	check(daily, "alex/readerr/20260211T020000Z.db", "alex/readerr/20260210T020000Z.db", "alex/readerr/20260209T020000Z.db")
}

// Two runs inside one second must both be kept (the second gets a sequence
// number), and pruning must order them correctly — by time then sequence, not
// by file name, where "-2.db" sorts before ".db".
func TestSameSecondSnapshotsAndOrdering(t *testing.T) {
	src := t.TempDir()
	db := makeDB(t, src, "x.db", 1)
	targets := []Target{{"alex", "readerr", db}}
	dir := t.TempDir()
	now := time.Date(2026, 8, 21, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if rep := SnapshotAll(context.Background(), dir, targets, 2, now); len(rep.Errors) != 0 {
			t.Fatalf("run %d: %v", i, rep.Errors)
		}
	}
	got := names(t, dir)
	want := []string{"alex/readerr/20260821T030000Z-3.db", "alex/readerr/20260821T030000Z-2.db"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("kept %v, want %v", got, want)
	}
}

// Files a person leaves in a snapshot directory are not the scheduler's to
// delete, however many there are.
func TestPruneLeavesForeignFilesAlone(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"20260821T030000Z.db", "20260822T030000Z.db", "20260823T030000Z.db", "notes.txt", "readerr.db", "20260820T030000Z.db-wal"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	n, err := Prune(dir, 1)
	if err != nil || n != 2 {
		t.Fatalf("Prune = %d, %v", n, err)
	}
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, ",") != "20260820T030000Z.db-wal,20260823T030000Z.db,notes.txt,readerr.db" {
		t.Errorf("left: %v", left)
	}
	// keep < 1 is treated as 1, never as "delete everything".
	if n, _ := Prune(dir, 0); n != 0 {
		t.Errorf("Prune(0) removed %d", n)
	}
}

// A snapshot taken while the source is being written is still a consistent
// database. This is the property VACUUM INTO gives and file copying does not,
// and it is the reason the backups do not copy files.
func TestSnapshotWhileWriting(t *testing.T) {
	src := t.TempDir()
	p := makeDB(t, src, "busy.db", 50)
	writer, err := sql.Open("sqlite", "file:"+p+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := writer.Exec(`INSERT INTO t (v) VALUES (?)`, strings.Repeat("y", 200)); err != nil {
				t.Errorf("writer: %v", err)
				return
			}
		}
	}()

	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		rep := SnapshotAll(context.Background(), dir, []Target{{"alex", "readerr", p}}, 10, time.Now().Add(time.Duration(i)*time.Second))
		if len(rep.Errors) != 0 {
			t.Fatalf("run %d: %v", i, rep.Errors)
		}
	}
	close(stop)
	wg.Wait()

	snaps, _ := List(dir)
	if len(snaps) != 5 {
		t.Fatalf("kept %d snapshots, want 5", len(snaps))
	}
	for _, s := range snaps {
		if n := countRows(t, filepath.Join(dir, s.Username, s.App, s.Name)); n < 50 {
			t.Errorf("%s has %d rows; the snapshot lost data", s.Name, n)
		}
	}
}

func TestSnapshotPathRefusesAnythingButASnapshot(t *testing.T) {
	dir := t.TempDir()
	inst := filepath.Join(dir, "alex", "readerr")
	os.MkdirAll(inst, 0o700)
	os.WriteFile(filepath.Join(inst, "20260821T030000Z.db"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(inst, "secret.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "20260821T030000Z.db"), []byte("x"), 0o644)

	if p, err := SnapshotPath(dir, "alex", "readerr", "20260821T030000Z.db"); err != nil || p != filepath.Join(inst, "20260821T030000Z.db") {
		t.Errorf("good path: %q, %v", p, err)
	}
	bad := [][3]string{
		{"alex", "readerr", "secret.txt"},
		{"alex", "readerr", "../20260821T030000Z.db"},
		{"..", "readerr", "20260821T030000Z.db"},
		{"alex", "..", "20260821T030000Z.db"},
		{"", "", "20260821T030000Z.db"},
		{"Alex", "readerr", "20260821T030000Z.db"},
		{"alex", "readerr", "20260821T030001Z.db"}, // no such file
	}
	for _, b := range bad {
		if p, err := SnapshotPath(dir, b[0], b[1], b[2]); err == nil {
			t.Errorf("SnapshotPath(%q,%q,%q) = %q, want a refusal", b[0], b[1], b[2], p)
		}
	}
}

// ------------------------------------------------------------------ service

func newService(t *testing.T) (*Service, *store.Store, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Dir:  dir,
		Site: config.Site{DataDir: filepath.Join(dir, "data")},
		Apps: []config.App{
			{Name: "readerr", Kind: config.KindSync, DBFile: "readerr.db"},
			{Name: "notes", Kind: config.KindStatic},
		},
	}
	os.MkdirAll(cfg.Site.DataDir, 0o700)
	st, err := store.Open(cfg.AuthDBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(cfg, st), st, cfg
}

func TestDueAndNextRun(t *testing.T) {
	now := time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC)
	sc := &store.BackupSchedule{Every: 24 * time.Hour}
	if !Due(sc, now) || !NextRun(sc, now).Equal(now) {
		t.Error("a schedule that never ran is due now")
	}
	last := now.Add(-23 * time.Hour)
	sc.LastRunAt = &last
	if Due(sc, now) {
		t.Error("due an hour early")
	}
	if !Due(sc, now.Add(time.Hour)) || !Due(sc, now.Add(48*time.Hour)) {
		t.Error("not due on or after the interval")
	}
	if !NextRun(sc, now).Equal(last.Add(24 * time.Hour)) {
		t.Errorf("NextRun = %v", NextRun(sc, now))
	}
}

// Targets is the join of "instances in the store" and "databases on disk", for
// sync apps only.
func TestServiceTargets(t *testing.T) {
	svc, st, cfg := newService(t)
	ctx := context.Background()
	mk := func(name string) *store.User {
		u, err := st.CreateUser(ctx, name, "h", "h", false)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	alex, kieran := mk("alex"), mk("kieran")
	st.AddInstance(ctx, alex.ID, "readerr")
	st.AddInstance(ctx, alex.ID, "notes") // static: no database ever
	st.AddInstance(ctx, kieran.ID, "readerr")
	// alex has opened readerr; kieran has not.
	instDir := cfg.InstanceDir("alex", "readerr")
	os.MkdirAll(instDir, 0o700)
	makeDB(t, instDir, "readerr.db", 2)
	st.SetDisabled(ctx, alex.ID, true) // disabled accounts are still backed up

	got, err := svc.Targets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Username != "alex" || got[0].App != "readerr" || got[0].Path != filepath.Join(instDir, "readerr.db") {
		t.Errorf("Targets = %+v", got)
	}
}

// A full run through the service: the files land under the schedule's own
// directory, the schedule records the run, and a second run before the
// interval has passed is not due.
func TestServiceRunAndRunDue(t *testing.T) {
	svc, st, cfg := newService(t)
	ctx := context.Background()
	u, _ := st.CreateUser(ctx, "alex", "h", "h", false)
	st.AddInstance(ctx, u.ID, "readerr")
	instDir := cfg.InstanceDir("alex", "readerr")
	os.MkdirAll(instDir, 0o700)
	makeDB(t, instDir, "readerr.db", 4)

	clock := time.Date(2026, 8, 21, 3, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return clock }

	daily, _ := st.AddBackupSchedule(ctx, "Daily", 24*time.Hour, 2)
	weekly, _ := st.AddBackupSchedule(ctx, "Weekly", 7*24*time.Hour, 1)

	svc.RunDue(ctx, clock) // both never ran → both run
	for _, sc := range []*store.BackupSchedule{daily, weekly} {
		got := names(t, svc.Dir(sc))
		if len(got) != 1 || got[0] != "alex/readerr/20260821T030000Z.db" {
			t.Errorf("%s after first run: %v", sc.Label, got)
		}
		fresh, _ := st.BackupScheduleByID(ctx, sc.ID)
		if fresh.LastRunAt == nil || !fresh.LastRunAt.Equal(clock) || fresh.LastResult != "1 snapshot" {
			t.Errorf("%s not recorded: %+v", sc.Label, fresh)
		}
	}
	if filepath.Base(svc.Dir(daily)) != "1-daily" || filepath.Base(svc.Dir(weekly)) != "2-weekly" {
		t.Errorf("dirs: %s %s", svc.Dir(daily), svc.Dir(weekly))
	}

	// Twelve hours later nothing is due; a day later only the daily one is,
	// and the weekly directory is untouched.
	clock = clock.Add(12 * time.Hour)
	svc.RunDue(ctx, clock)
	if n, _ := Summary(svc.Dir(daily)); n != 1 {
		t.Errorf("daily ran early: %d files", n)
	}
	clock = clock.Add(12*time.Hour + 7*time.Minute) // the ticker was 7 minutes late
	svc.RunDue(ctx, clock)
	if got := names(t, svc.Dir(daily)); len(got) != 2 {
		t.Errorf("daily after a day: %v", got)
	}
	if got := names(t, svc.Dir(weekly)); len(got) != 1 {
		t.Errorf("weekly ran on the daily's clock: %v", got)
	}
	// The late run is stamped on the rhythm, not at 03:07, so the next one is
	// due at 03:00 again rather than drifting later every day.
	fresh, _ := st.BackupScheduleByID(ctx, daily.ID)
	if want := time.Date(2026, 8, 22, 3, 0, 0, 0, time.UTC); !fresh.LastRunAt.Equal(want) {
		t.Errorf("late run stamped %v, want %v", fresh.LastRunAt, want)
	}

	// Keep is honoured per schedule: a third daily run prunes to two.
	clock = clock.Add(24 * time.Hour)
	svc.RunDue(ctx, clock)
	if got := names(t, svc.Dir(daily)); len(got) != 2 || got[0] != "alex/readerr/20260823T030700Z.db" {
		t.Errorf("daily after three runs: %v", got)
	}
	// Deleting the schedule keeps the files.
	if err := st.DeleteBackupSchedule(ctx, daily.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := Summary(svc.Dir(daily)); n != 2 {
		t.Errorf("deleting the schedule removed its files")
	}
}
