package plugins

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/navidrome/navidrome/db/sqlb"
)

// migrateDB applies schema migrations to a SQLite database.
//
// Each entry in migrations may hold several SQL statements. The current schema version
// is tracked using SQLite's built-in PRAGMA user_version. Only entries after the
// current version are executed, within a single transaction. When set, running is called with true
// before the entries run and with false after them.
func migrateDB(ctx context.Context, db *sql.DB, migrations []sqlb.SQL, running func(bool)) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("getting a connection: %w", err)
	}
	defer conn.Close()

	var version int
	if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("reading schema version: %w", err)
	}

	if version < 0 {
		return fmt.Errorf("invalid schema version %d", version)
	}
	if version >= len(migrations) {
		return nil
	}

	// Rebuilding a table means dropping it, which with foreign keys on deletes or cascades to its child rows
	var foreignKeys bool
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		return fmt.Errorf("reading foreign_keys: %w", err)
	}
	if foreignKeys {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("turning foreign keys off: %w", err)
		}
		defer func() {
			if _, onErr := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`); onErr != nil {
				err = errors.Join(err, fmt.Errorf("turning foreign keys back on: %w", onErr))
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting migration transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := runMigrations(ctx, tx, migrations[version:], version, running); err != nil {
		return err
	}

	if foreignKeys {
		if err := checkForeignKeys(ctx, tx); err != nil {
			return err
		}
	}

	// PRAGMA statements cannot be executed inside a transaction in some SQLite
	// drivers, but with mattn/go-sqlite3 this works. We set it inside the tx
	// so that a failed commit leaves the version unchanged.
	if _, err := tx.ExecContext(ctx, string("PRAGMA user_version = "+sqlb.Int(len(migrations)))); err != nil {
		return fmt.Errorf("updating schema version: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing migrations: %w", err)
	}

	return nil
}

func checkForeignKeys(ctx context.Context, tx *sql.Tx) error {
	var table string
	err := tx.QueryRowContext(ctx, `SELECT "table" FROM pragma_foreign_key_check LIMIT 1`).Scan(&table)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("checking foreign keys: %w", err)
	}
	return fmt.Errorf("migrations leave foreign key violations in table %q", table)
}

func runMigrations(ctx context.Context, tx *sql.Tx, migrations []sqlb.SQL, version int, running func(bool)) error {
	if running != nil {
		running(true)
		defer running(false)
	}
	for i, m := range migrations {
		if _, err := tx.ExecContext(ctx, string(m)); err != nil {
			return fmt.Errorf("migration %d failed: %w", version+i+1, err)
		}
	}
	return nil
}
