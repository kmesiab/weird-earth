package migrations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
)

func anchorColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(2,
		&goose.GoFunc{RunTx: addAnchorColumns},
		&goose.GoFunc{RunTx: func(context.Context, *sql.Tx) error { return nil }},
	)
}

// addAnchorColumns upgrades anchors tables created before notes, copyright,
// and image existed. New databases already have the columns from 0001, so
// this is a no-op for them.
func addAnchorColumns(ctx context.Context, tx *sql.Tx) error {
	cols, err := anchorColumnSet(ctx, tx)
	if err != nil {
		return err
	}
	for _, col := range []struct{ name, ddl string }{
		{"notes", `ALTER TABLE anchors ADD COLUMN notes TEXT NOT NULL DEFAULT '[]'`},
		{"copyright", `ALTER TABLE anchors ADD COLUMN copyright TEXT NOT NULL DEFAULT ''`},
		{"image", `ALTER TABLE anchors ADD COLUMN image BLOB NOT NULL DEFAULT X''`},
	} {
		if cols[col.name] {
			continue
		}
		if _, err := tx.ExecContext(ctx, col.ddl); err != nil {
			return fmt.Errorf("add anchors.%s: %w", col.name, err)
		}
	}
	return nil
}

func anchorColumnSet(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(anchors)`)
	if err != nil {
		return nil, fmt.Errorf("anchors columns: %w", err)
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}
