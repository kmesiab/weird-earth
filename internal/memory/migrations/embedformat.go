package migrations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
)

func embedFormatMigration() *goose.Migration {
	return goose.NewGoMigration(5,
		&goose.GoFunc{RunTx: addEmbedFormat},
		&goose.GoFunc{RunTx: func(context.Context, *sql.Tx) error { return nil }},
	)
}

// addEmbedFormat records, per scene, which text format its vector was built
// from. NULL means unknown: the row predates the marker. Nothing is deleted
// or rewritten here.
//
// A database stamp of embed_text=visual-v1 is not enough to trust the rows.
// One earlier open rewrote embed text and then stamped the database even when
// a vector from the old text was still indexed. Rows with no per-scene marker
// stay NULL, and memory.Open retires those vectors.
//
// The column is added once. A later run of this step does not mark rows that
// were left unknown.
func addEmbedFormat(ctx context.Context, tx *sql.Tx) error {
	var has bool
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) > 0 FROM pragma_table_info('scenes') WHERE name='embed_format'`).Scan(&has); err != nil {
		return fmt.Errorf("scenes columns: %w", err)
	}
	if !has {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE scenes ADD COLUMN embed_format TEXT`); err != nil {
			return fmt.Errorf("add scenes.embed_format: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS scene_vec_retired (
		scene_id INTEGER PRIMARY KEY, embedding BLOB NOT NULL, retired_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("create scene_vec_retired: %w", err)
	}
	return nil
}
