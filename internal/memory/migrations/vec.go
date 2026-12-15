package migrations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
)

func sceneVecMigration(dim int) *goose.Migration {
	// vec0 width is the runtime embedding dimension, so this is a Go migration.
	// It runs inside the goose transaction: this sqlite-vec build accepts
	// CREATE VIRTUAL TABLE there. A no-transaction step deadlocks when the
	// pool has one connection, which is how the store opens SQLite.
	up := func(ctx context.Context, tx *sql.Tx) error {
		return createSceneVec(ctx, tx, dim)
	}
	down := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS scene_vec`)
		return err
	}
	return goose.NewGoMigration(4, &goose.GoFunc{RunTx: up}, &goose.GoFunc{RunTx: down})
}

func createSceneVec(ctx context.Context, tx *sql.Tx, dim int) error {
	_, err := tx.ExecContext(ctx, fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS scene_vec USING vec0(
		scene_id INTEGER PRIMARY KEY, embedding float[%d] distance_metric=cosine)`, dim))
	if err != nil {
		return fmt.Errorf("create scene_vec: %w", err)
	}
	return nil
}
