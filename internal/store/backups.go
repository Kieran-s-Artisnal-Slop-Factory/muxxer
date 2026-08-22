package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// BackupSchedule is one rule an administrator set up: snapshot every sync
// database this often, keep this many copies. Each schedule keeps its own
// clock (LastRunAt) and, in internal/backup, its own directory, which is what
// stops a daily rule from deleting a monthly copy.
type BackupSchedule struct {
	ID    int64
	Label string
	Every time.Duration
	// Keep is how many snapshots per instance survive a run.
	Keep      int
	CreatedAt time.Time
	// LastRunAt is nil until the first run. LastResult is that run's one-line
	// summary, for the admin table.
	LastRunAt  *time.Time
	LastResult string
}

const scheduleCols = `id, label, every_seconds, keep, created_at, last_run_at, COALESCE(last_result, '')`

func scanSchedule(row interface{ Scan(...any) error }) (*BackupSchedule, error) {
	var s BackupSchedule
	var every int64
	var created string
	var last sql.NullString
	err := row.Scan(&s.ID, &s.Label, &every, &s.Keep, &created, &last, &s.LastResult)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.Every = time.Duration(every) * time.Second
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	if last.Valid {
		if t, err := time.Parse(time.RFC3339Nano, last.String); err == nil {
			s.LastRunAt = &t
		}
	}
	return &s, nil
}

// AddBackupSchedule records a new rule. Validation — of the label, the bounds
// on every and keep — is the caller's, since the error messages belong in the
// form; this stores what it is given.
func (s *Store) AddBackupSchedule(ctx context.Context, label string, every time.Duration, keep int) (*BackupSchedule, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO backup_schedules (label, every_seconds, keep, created_at) VALUES (?, ?, ?, ?)`,
		label, int64(every/time.Second), keep, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.BackupScheduleByID(ctx, id)
}

func (s *Store) BackupScheduleByID(ctx context.Context, id int64) (*BackupSchedule, error) {
	return scanSchedule(s.db.QueryRowContext(ctx,
		`SELECT `+scheduleCols+` FROM backup_schedules WHERE id = ?`, id))
}

// ListBackupSchedules returns every rule, oldest first — the order they were
// set up in is the order an operator thinks of them in.
func (s *Store) ListBackupSchedules(ctx context.Context) ([]*BackupSchedule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scheduleCols+` FROM backup_schedules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*BackupSchedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// DeleteBackupSchedule forgets a rule. Its snapshots on disk are left alone —
// same policy as deleting a user: a mis-click must not be the thing that
// destroys the only copy of something.
func (s *Store) DeleteBackupSchedule(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM backup_schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkBackupRun records when a schedule last ran and how it went.
func (s *Store) MarkBackupRun(ctx context.Context, id int64, at time.Time, result string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE backup_schedules SET last_run_at = ?, last_result = ? WHERE id = ?`,
		at.UTC().Format(time.RFC3339Nano), result, id)
	return err
}
