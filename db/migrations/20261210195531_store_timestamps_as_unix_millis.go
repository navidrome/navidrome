package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/pressly/goose/v3"
)

func init() {
	goose.AddMigrationContext(upStoreTimestampsAsUnixMillis, downStoreTimestampsAsUnixMillis)
}

// timestampColumns are the text time columns by table, and those that were NOT NULL, which Down restores.
// scrobble_buffer's are converted by rebuildScrobbleBuffer instead, as a UNIQUE constraint covers its play_time.
var timestampColumns = []struct {
	table   string
	cols    []string
	notNull []string
}{
	{"album", []string{"birth_time", "created_at", "external_info_updated_at", "imported_at", "updated_at"}, []string{"birth_time", "imported_at"}},
	{"annotation", []string{"play_date", "rated_at", "starred_at"}, nil},
	{"api_grant", []string{"created_at", "last_used_at"}, []string{"created_at"}},
	{"artist", []string{"created_at", "external_info_updated_at", "updated_at"}, []string{"created_at", "updated_at"}},
	{"artwork", []string{"created_at"}, []string{"created_at"}},
	{"artwork_queue", []string{"enqueued_at", "retry_at"}, []string{"enqueued_at", "retry_at"}},
	{"bookmark", []string{"created_at", "updated_at"}, nil},
	{"folder", []string{"created_at", "images_updated_at", "updated_at"}, []string{"created_at", "images_updated_at", "updated_at"}},
	{"item_artwork", []string{"attempted_at", "updated_at"}, nil},
	{"library", []string{"created_at", "last_scan_at", "last_scan_started_at", "updated_at"}, []string{"created_at", "last_scan_at", "last_scan_started_at", "updated_at"}},
	{"media_file", []string{"birth_time", "created_at", "updated_at"}, []string{"birth_time"}},
	{"player", []string{"last_seen"}, nil},
	{"playlist", []string{"created_at", "evaluated_at", "updated_at"}, nil},
	{"playqueue", []string{"created_at", "updated_at"}, nil},
	{"plugin", []string{"created_at", "updated_at"}, []string{"created_at", "updated_at"}},
	{"radio", []string{"created_at", "updated_at"}, nil},
	{"share", []string{"created_at", "expires_at", "last_visited_at", "updated_at"}, nil},
	{"user", []string{"created_at", "last_access_at", "last_login_at", "updated_at"}, []string{"created_at", "updated_at"}},
}

// zeroText is the driver's text for the zero time, which Down writes for NULL in a column that was NOT NULL.
const zeroText = "'0001-01-01 00:00:00+00:00'"

// textToMillis is the instant the driver decoded from a text timestamp, in truncated Unix milliseconds: zoneless
// text is UTC, and text it decoded as the zero time (sentinels, unparseable values) is NULL, an empty time.
func textToMillis(col string) string {
	frac := "substr(" + col + ", 21)"
	// The fraction is cut before unixepoch, because older SQLite versions round .9995 up to the next second.
	zone := "CASE WHEN substr(" + col + ", 20, 1) = '.' THEN ltrim(" + frac + ", '0123456789') ELSE substr(" + col + ", 20) END"
	sec := "unixepoch(substr(" + col + ", 1, 19) || " + zone + ")"
	digits := "substr(" + frac + ", 1, length(" + frac + ") - length(ltrim(" + frac + ", '0123456789')))"
	ms := "CASE WHEN substr(" + col + ", 20, 1) = '.' THEN CAST(substr(" + digits + " || '000', 1, 3) AS INTEGER) ELSE 0 END"
	return "CASE WHEN " + col + " GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]*' AND " + sec + " > -62135596800" +
		" THEN " + sec + " * 1000 + " + ms + " END"
}

func millisToText(col string) string {
	return "strftime('%Y-%m-%d %H:%M:%f', " + col + " / 1000.0, 'unixepoch') || '+00:00'"
}

func millisToTextOrZero(col string) string {
	return "coalesce(" + millisToText(col) + ", " + zeroText + ")"
}

func upStoreTimestampsAsUnixMillis(ctx context.Context, tx *sql.Tx) error {
	if err := rebuildScrobbleBuffer(ctx, tx, "INTEGER", "", textToMillis); err != nil {
		return err
	}
	def := func(string) string { return "INTEGER" }
	for _, t := range timestampColumns {
		if err := convertTimestampColumns(ctx, tx, t.table, t.cols, def, textToMillis); err != nil {
			return err
		}
	}
	return nil
}

func downStoreTimestampsAsUnixMillis(ctx context.Context, tx *sql.Tx) error {
	if err := rebuildScrobbleBuffer(ctx, tx, "datetime", " NOT NULL DEFAULT CURRENT_TIMESTAMP", millisToTextOrZero); err != nil {
		return err
	}
	for _, t := range timestampColumns {
		def := func(col string) string {
			if slices.Contains(t.notNull, col) {
				return "datetime NOT NULL DEFAULT " + zeroText
			}
			return "datetime"
		}
		convert := func(col string) string {
			if slices.Contains(t.notNull, col) {
				return millisToTextOrZero(col)
			}
			return millisToText(col)
		}
		if err := convertTimestampColumns(ctx, tx, t.table, t.cols, def, convert); err != nil {
			return err
		}
	}
	return nil
}

// rebuildScrobbleBuffer recreates scrobble_buffer with time columns of colType. Of rows whose play times convert
// to the same instant only one is kept, and rows whose play time converts to NULL are dropped.
func rebuildScrobbleBuffer(ctx context.Context, tx *sql.Tx, colType, enqueueConstraints string, convert func(string) string) error {
	stmts := []string{
		`CREATE TABLE scrobble_buffer_conv
(
    user_id varchar NOT NULL
        CONSTRAINT scrobble_buffer_user_id_fk
            REFERENCES user ON UPDATE CASCADE ON DELETE CASCADE,
    service varchar NOT NULL,
    media_file_id varchar NOT NULL
        CONSTRAINT scrobble_buffer_media_file_id_fk
            REFERENCES media_file ON UPDATE CASCADE ON DELETE CASCADE,
    play_time ` + colType + ` NOT NULL,
    enqueue_time ` + colType + enqueueConstraints + `,
    id varchar NOT NULL DEFAULT '',
    CONSTRAINT scrobble_buffer_pk UNIQUE (user_id, service, media_file_id, play_time)
)`,
		`INSERT OR IGNORE INTO scrobble_buffer_conv (user_id, service, media_file_id, play_time, enqueue_time, id)
SELECT user_id, service, media_file_id, ` + convert("play_time") + `, ` + convert("enqueue_time") + `, id FROM scrobble_buffer`,
		`DROP TABLE scrobble_buffer`,
		`ALTER TABLE scrobble_buffer_conv RENAME TO scrobble_buffer`,
		`CREATE UNIQUE INDEX scrobble_buffer_id_ix ON scrobble_buffer (id)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("rebuilding scrobble_buffer: %w", err)
		}
	}
	return nil
}

// convertTimestampColumns replaces each of cols with a column declared def(col) holding convert(col). Indexes on
// the columns are recreated, as SQLite cannot drop an indexed column.
func convertTimestampColumns(ctx context.Context, tx *sql.Tx, table string, cols []string, def, convert func(string) string) error {
	indexes, err := indexesOn(ctx, tx, table, cols)
	if err != nil {
		return err
	}
	var stmts, sets []string
	for name := range indexes {
		stmts = append(stmts, "DROP INDEX "+name)
	}
	for _, col := range cols {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s_conv %s", table, col, def(col)))
		sets = append(sets, fmt.Sprintf("%s_conv = %s", col, convert(col)))
	}
	stmts = append(stmts, fmt.Sprintf("UPDATE %s SET %s", table, strings.Join(sets, ", ")))
	for _, col := range cols {
		stmts = append(stmts,
			fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, col),
			fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s_conv TO %s", table, col, col))
	}
	for _, create := range indexes {
		stmts = append(stmts, create)
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("converting %s timestamps: %s: %w", table, stmt, err)
		}
	}
	return nil
}

// indexesOn returns the CREATE statement of each index of table that covers any of cols, by name.
func indexesOn(ctx context.Context, tx *sql.Tx, table string, cols []string) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT m.name, m.sql FROM sqlite_master m, pragma_index_info(m.name) i
		WHERE m.type = 'index' AND m.tbl_name = ? AND m.sql IS NOT NULL AND i.name IN (SELECT value FROM json_each(?))`,
		table, `["`+strings.Join(cols, `","`)+`"]`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	indexes := map[string]string{}
	for rows.Next() {
		var name, create string
		if err := rows.Scan(&name, &create); err != nil {
			return nil, err
		}
		indexes[name] = create
	}
	return indexes, rows.Err()
}
