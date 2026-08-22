package backup

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"muxxerr/internal/config"
	"muxxerr/internal/store"
)

// Service is the scheduler: it knows which schedules exist (the store), which
// databases there are to copy (the config and the store together), and where
// the copies go (the config). One per gateway, started once, shared with the
// admin handlers so "Run now" and the ticker go through the same door.
type Service struct {
	cfg *config.Config
	st  *store.Store
	now func() time.Time

	// mu serialises runs. Two schedules due in the same minute run one after
	// the other, and "Run now" waits for a tick in progress rather than copying
	// the same databases twice at once.
	mu sync.Mutex
}

// New builds the service. It starts nothing; call Start for the ticker.
func New(cfg *config.Config, st *store.Store) *Service {
	return &Service{cfg: cfg, st: st, now: time.Now}
}

// Root is the backups directory.
func (s *Service) Root() string { return s.cfg.BackupsDir() }

// Dir is the directory one schedule owns.
func (s *Service) Dir(sc *store.BackupSchedule) string {
	return ScheduleDir(s.Root(), sc.ID, sc.Label)
}

// Due reports whether a schedule should run now: never run, or an interval has
// passed since the last run.
func Due(sc *store.BackupSchedule, now time.Time) bool {
	return sc.LastRunAt == nil || !now.Before(sc.LastRunAt.Add(sc.Every))
}

// NextRun is when a schedule will next fire: now, if it has never run.
func NextRun(sc *store.BackupSchedule, now time.Time) time.Time {
	if sc.LastRunAt == nil {
		return now
	}
	return sc.LastRunAt.Add(sc.Every)
}

// Targets lists every sync instance whose database exists on disk — which is
// what there is to back up. Instances of a static app have no database; a sync
// instance that was added but never opened has none yet; both are simply absent.
// Disabled accounts are included: their data is still data.
func (s *Service) Targets(ctx context.Context) ([]Target, error) {
	instances, err := s.st.AllInstances(ctx)
	if err != nil {
		return nil, err
	}
	var out []Target
	for _, in := range instances {
		app, ok := s.cfg.App(in.App)
		if !ok || app.Kind != config.KindSync || app.DBFile == "" {
			continue
		}
		p := filepath.Join(s.cfg.InstanceDir(in.Username, app.Name), app.DBFile)
		if fi, err := os.Stat(p); err != nil || fi.IsDir() {
			continue
		}
		out = append(out, Target{Username: in.Username, App: app.Name, Path: p})
	}
	return out, nil
}

// Run executes one schedule now — every target, then retention — and records
// the result on the schedule. The recorded time is aligned to the schedule's
// own rhythm: if a daily rule last ran at 03:00 and the gateway was down until
// 09:15, the run is stamped 03:00 today, so tomorrow's is due at 03:00 again
// rather than drifting to 09:15. A manual run, or the first one, anchors the
// rhythm at the present moment.
func (s *Service) Run(ctx context.Context, sc *store.BackupSchedule) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	targets, err := s.Targets(ctx)
	if err != nil {
		return Report{}, err
	}
	rep := SnapshotAll(ctx, s.Dir(sc), targets, sc.Keep, now)

	at := now
	if sc.LastRunAt != nil && sc.Every > 0 && !now.Before(*sc.LastRunAt) {
		elapsed := now.Sub(*sc.LastRunAt)
		at = sc.LastRunAt.Add(elapsed - elapsed%sc.Every)
	}
	if err := s.st.MarkBackupRun(ctx, sc.ID, at, rep.String()); err != nil {
		return rep, err
	}
	return rep, nil
}

// RunDue runs every schedule that is due at now. It is what the ticker calls,
// and what a test calls with a clock of its choosing.
func (s *Service) RunDue(ctx context.Context, now time.Time) {
	schedules, err := s.st.ListBackupSchedules(ctx)
	if err != nil {
		slog.Warn("backup: list schedules", "error", err)
		return
	}
	for _, sc := range schedules {
		if !Due(sc, now) {
			continue
		}
		rep, err := s.Run(ctx, sc)
		if err != nil {
			slog.Error("backup run", "schedule", sc.Label, "id", sc.ID, "error", err)
			continue
		}
		level := slog.LevelInfo
		if len(rep.Errors) > 0 {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "backup run", "schedule", sc.Label, "id", sc.ID,
			"snapshots", rep.Snapshots, "pruned", rep.Pruned, "errors", rep.Errors)
	}
}

// Start runs the ticker until ctx is done. Once a minute is often enough: the
// shortest frequency is five minutes, and a run that lands a minute late is
// still stamped on time (see Run).
func (s *Service) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		// A first pass straight away, so a schedule created while the gateway
		// was down does not wait a minute for no reason.
		s.RunDue(ctx, s.now())
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.RunDue(ctx, s.now())
			}
		}
	}()
}

// Snapshots lists what a schedule has kept.
func (s *Service) Snapshots(sc *store.BackupSchedule) ([]Snapshot, error) {
	return List(s.Dir(sc))
}

// Summary is the count and size of what a schedule has kept.
func (s *Service) Summary(sc *store.BackupSchedule) (int, int64) {
	return Summary(s.Dir(sc))
}

// SnapshotPath resolves a download to a file, or refuses.
func (s *Service) SnapshotPath(sc *store.BackupSchedule, username, app, name string) (string, error) {
	return SnapshotPath(s.Dir(sc), username, app, name)
}
