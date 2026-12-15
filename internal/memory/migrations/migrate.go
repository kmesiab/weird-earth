// Package migrations applies the SQLite schema on startup.
//
// Primary path: pressly/goose v3. SQL files are embedded with embed.FS, one
// file per logical change. The vec0 table is a Go migration because its width
// is the runtime embedding dimension. This sqlite-vec build accepts CREATE
// VIRTUAL TABLE inside goose's transaction, so goose runs that step directly.
//
// PRAGMA user_version is the adoption stamp and the fallback ledger. Databases
// built before goose have user_version 0 and no goose_db_version table. Goose's
// idempotent steps adopt them without dropping rows, then Open sets
// user_version to LatestVersion. If goose returns an error, ApplyFallback
// replays any step above the stamped user_version using the same SQL and Go
// functions. Model and dimension pinning stays in memory.Open, after the
// tables exist and before the store is returned.
package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"

	"github.com/pressly/goose/v3"
)

//go:embed 0001_create_baseline_tables.sql
var files embed.FS

const (
	// AnchorColumnsVersion is the last migration that only repairs tables.
	// Embedding-model pinning runs after it and before the data backfill.
	AnchorColumnsVersion int64 = 2
	// LatestVersion is the newest migration. scenes.embed_format is version 5.
	LatestVersion int64 = 5
)

// UpTo applies pending migrations through version, inclusive.
func UpTo(ctx context.Context, db *sql.DB, dim int, version int64) error {
	p, err := provider(db, dim)
	if err != nil {
		return err
	}
	if _, err := p.UpTo(ctx, version); err != nil {
		return fmt.Errorf("migrate to %d: %w", version, err)
	}
	return nil
}

// Up applies every pending migration.
func Up(ctx context.Context, db *sql.DB, dim int) error {
	p, err := provider(db, dim)
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func provider(db *sql.DB, dim int) (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectSQLite3, db, files,
		goose.WithDisableGlobalRegistry(true),
		goose.WithLogger(goose.NopLogger()),
		goose.WithGoMigrations(
			anchorColumnsMigration(),
			legacyBackfillMigration(),
			sceneVecMigration(dim),
			embedFormatMigration(),
		),
	)
}
