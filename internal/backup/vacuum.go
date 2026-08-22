// Package backup takes scheduled snapshots of every sync instance's database
// and keeps a bounded number of them per schedule.
//
// The shape of the feature comes from one requirement: schedules must not
// clobber each other. An operator who sets a monthly snapshot (keep 1), a weekly
// one (keep 2) and a daily one (keep 3) expects to find exactly one monthly
// file, two weekly and three daily — the daily run must never be the thing that
// deletes the monthly copy. So every schedule owns a directory of its own, keeps
// its own clock, and prunes only what it wrote:
//
//	data/backups/<id>-<label>/<user>/<app>/<timestamp>.db
//
// The snapshot primitive is the same one the export endpoints use — `VACUUM
// INTO` against the live file, read-only, transactionally consistent, working
// whether or not the instance is running — because that is the correct way to
// copy a SQLite database that something else may be writing to, and there
// should be exactly one way to do that in this repository.
//
// What is deliberately out of scope: mux.db and pepper.key. They are the
// gateway's own state, and operations.md is explicit that they must be kept
// apart from each other — a scheduler that wrote both next to the instance
// databases would quietly undo that.
package backup

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// VacuumInto writes a consistent copy of the SQLite database at src to dst,
// which must not exist. It is the only way this repository copies a database.
//
// The source is opened read-only so a snapshot can never be the thing that
// corrupts the database it is trying to preserve. The instance's own process may
// have it open for writing at the same time; WAL mode makes that fine, and
// busy_timeout covers the moments it is not.
func VacuumInto(ctx context.Context, src, dst string) error {
	db, err := sql.Open("sqlite", "file:"+src+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, dst); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	return nil
}
