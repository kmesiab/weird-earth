package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// UserVersion reads PRAGMA user_version. Pre-goose databases are 0.
func UserVersion(ctx context.Context, db *sql.DB) (int, error) {
	var v int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("read user_version: %w", err)
	}
	return v, nil
}

// SetUserVersion stamps the schema generation. SQLite does not accept a
// bound parameter in PRAGMA user_version, so the value is an integer we own.
func SetUserVersion(ctx context.Context, db *sql.DB, version int) error {
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return fmt.Errorf("set user_version: %w", err)
	}
	return nil
}

// ApplyFallback replays migrations using PRAGMA user_version as the ledger.
// Open uses it when goose returns an error (the sqlite-vec fallback) and to
// finish a database whose goose version table could not be written. Steps at
// or below the stamped version are skipped. Each step is idempotent.
func ApplyFallback(ctx context.Context, db *sql.DB, dim int) error {
	current, err := UserVersion(ctx, db)
	if err != nil {
		return err
	}
	if current >= int(LatestVersion) {
		return nil
	}
	if current < 1 {
		if err := execBaseline(ctx, db); err != nil {
			return err
		}
		if err := SetUserVersion(ctx, db, 1); err != nil {
			return err
		}
	}
	if current < 2 {
		if err := withTx(ctx, db, addAnchorColumns); err != nil {
			return err
		}
		if err := SetUserVersion(ctx, db, 2); err != nil {
			return err
		}
	}
	if current < 3 {
		if err := withTx(ctx, db, backfillLegacyAnchors); err != nil {
			return err
		}
		if err := SetUserVersion(ctx, db, 3); err != nil {
			return err
		}
	}
	if current < 4 {
		if err := withTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
			return createSceneVec(ctx, tx, dim)
		}); err != nil {
			return err
		}
		if err := SetUserVersion(ctx, db, 4); err != nil {
			return err
		}
	}
	if current < 5 {
		if err := withTx(ctx, db, addEmbedFormat); err != nil {
			return err
		}
		if err := SetUserVersion(ctx, db, int(LatestVersion)); err != nil {
			return err
		}
	}
	return nil
}

func withTx(ctx context.Context, db *sql.DB, fn func(context.Context, *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(ctx, tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func execBaseline(ctx context.Context, db *sql.DB) error {
	raw, err := files.ReadFile("0001_create_baseline_tables.sql")
	if err != nil {
		return err
	}
	_, rest, ok := strings.Cut(string(raw), "-- +goose Up")
	if !ok {
		return fmt.Errorf("baseline migration missing +goose Up")
	}
	rest, _, _ = strings.Cut(rest, "-- +goose Down")
	executed := 0
	for _, stmt := range strings.Split(rest, ";") {
		var b strings.Builder
		for _, line := range strings.Split(stmt, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "--") {
				continue
			}
			b.WriteString(line)
			b.WriteByte('\n')
		}
		q := strings.TrimSpace(b.String())
		if q == "" || !strings.HasPrefix(strings.ToUpper(q), "CREATE") {
			continue
		}
		if _, err := db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
		executed++
	}
	if executed == 0 {
		return fmt.Errorf("baseline executed no statements (%d bytes)", len(rest))
	}
	return nil
}
