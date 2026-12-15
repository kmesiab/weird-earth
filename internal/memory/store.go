// Package memory is the harness's long-term memory: an SQLite DB with the sqlite-vec
// extension holding every scene (description + context + embedding), the named entities
// seen in it, spatial visits, and anchors (logged oddities). Short-term memory is an
// in-process rolling window, mirrored to the `working` table so a session can reload it.
//
// Schema changes live in package migrations (goose, with a PRAGMA user_version fallback).
// Embed text and the session digest live in text.go. Dashboard history and stats
// live in history.go. Visits, working memory, and thoughts are visit.go and working.go.
package memory

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	_ "github.com/mattn/go-sqlite3" // registers the sqlite3 driver for database/sql

	"github.com/kmesiab/weird-earth/internal/memory/migrations"
)

func init() { sqlite_vec.Auto() } // register sqlite-vec on every new connection

type Store struct {
	DB        *sql.DB
	SessionID int64
	dim       int
	Window    *Window
}

// Open creates/opens the DB, runs versioned migrations, verifies sqlite-vec, and
// pins the embedding model, dimension, and text format (mixing embedding spaces in one index would make
// similarity meaningless).
func Open(path, embedModel string, dim int) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one connection so no-tx goose steps see the version table
	ctx := context.Background()
	var vecVersion string
	if err := db.QueryRowContext(ctx, `SELECT vec_version()`).Scan(&vecVersion); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite-vec not loaded: %w", err)
	}
	if err := migrate(ctx, db, dim); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := pinEmbedModel(ctx, db, path, embedModel, dim, vecVersion); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{DB: db, dim: dim, Window: &Window{Size: 6}}
	if err := s.upgradeEmbedText(ctx, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrations.SetUserVersion(ctx, db, int(migrations.LatestVersion)); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// embedTextVersion identifies the format produced by EmbedText. It is stored
// per scene in scenes.embed_format and once per database in meta.embed_text.
const embedTextVersion = "visual-v1"

// embedFormatReembed marks a scene whose stored vector was not built from
// visual-only text, or whose format is unknown. Its vector is kept in
// scene_vec_retired, not deleted, and the scene returns to similarity search
// when it is re-embedded (take_notes on that scene).
const embedFormatReembed = "reembed"

// upgradeEmbedText makes sure no vector built from the old location-tagged
// text takes part in visual-only similarity search. Which rows are affected is
// decided only by the stored per-row marker scenes.embed_format, never by the
// text itself.
//
//   - embed_format = visual-v1: current. Untouched.
//   - embed_format IS NULL: unknown, including a database stamped visual-v1
//     before the per-row marker existed. That stamp is not proof the indexed
//     vector was built from visual-only text, so the row is treated as legacy.
//   - anything else: already retired.
//
// Legacy and unknown rows keep their scene data and their embed_text. Their
// vectors move from scene_vec to scene_vec_retired and the rows are marked
// reembed. Moving, marking, and stamping meta.embed_text commit in one
// transaction, so a failure leaves the database as it was and the next Open
// retries. A database already stamped visual-v1 with no unmarked rows is not
// written. An unknown database stamp refuses to open.
func (s *Store) upgradeEmbedText(ctx context.Context, path string) error {
	var version string
	switch err := s.DB.QueryRowContext(ctx, `SELECT v FROM meta WHERE k='embed_text'`).Scan(&version); {
	case err == nil:
		if version != embedTextVersion {
			return fmt.Errorf("%s has incompatible embedding text format %q (need %q); keep it as an archive and use a new -db to build a visual-only index", path, version, embedTextVersion)
		}
	case err != sql.ErrNoRows:
		return err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var unmarked int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM scenes WHERE embed_format IS NULL`).Scan(&unmarked); err != nil {
		return err
	}
	if unmarked == 0 && version == embedTextVersion {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO scene_vec_retired(scene_id, embedding, retired_at)
		SELECT scene_id, embedding, ? FROM scene_vec WHERE scene_id IN (SELECT id FROM scenes WHERE embed_format IS NULL)`, now()); err != nil {
		return fmt.Errorf("retire unmarked vectors: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM scene_vec WHERE scene_id IN (SELECT id FROM scenes WHERE embed_format IS NULL)`); err != nil {
		return fmt.Errorf("remove unmarked vectors from index: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE scenes SET embed_format=? WHERE embed_format IS NULL`, embedFormatReembed); err != nil {
		return err
	}
	if version != embedTextVersion {
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta(k,v) VALUES ('embed_text',?)`, embedTextVersion); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// migrate prefers goose. Pre-goose databases have user_version 0 and no
// goose_db_version table; goose's idempotent steps adopt them. If goose
// returns an error, the same steps run from PRAGMA user_version instead.
func migrate(ctx context.Context, db *sql.DB, dim int) error {
	if err := migrations.UpTo(ctx, db, dim, migrations.AnchorColumnsVersion); err != nil {
		if ferr := migrations.ApplyFallback(ctx, db, dim); ferr != nil {
			return fmt.Errorf("goose: %v; user_version fallback: %w", err, ferr)
		}
		return nil
	}
	if err := migrations.Up(ctx, db, dim); err != nil {
		if ferr := migrations.ApplyFallback(ctx, db, dim); ferr != nil {
			return fmt.Errorf("goose: %v; user_version fallback: %w", err, ferr)
		}
	}
	return nil
}

func pinEmbedModel(ctx context.Context, db *sql.DB, path, embedModel string, dim int, vecVersion string) error {
	var model string
	switch err := db.QueryRowContext(ctx, `SELECT v FROM meta WHERE k='embed_model'`).Scan(&model); {
	case err == sql.ErrNoRows:
		if _, err := db.ExecContext(ctx, `INSERT INTO meta(k,v) VALUES ('embed_model',?),('embed_dim',?),('vec_version',?)`, embedModel, fmt.Sprint(dim), vecVersion); err != nil {
			return err
		}
	case err != nil:
		return err
	case model != embedModel:
		return fmt.Errorf("%s was built with embedding model %q, not %q; use a different -db", path, model, embedModel)
	}
	return nil
}

func (s *Store) Close() error { return s.DB.Close() }

func now() string { return time.Now().Format(time.RFC3339) }

func (s *Store) VecVersion() string {
	var v string
	_ = s.DB.QueryRow(`SELECT vec_version()`).Scan(&v)
	return v
}

// Session returns the active session id.
func (s *Store) Session() int64 { return s.SessionID }

func (s *Store) StartSession(seed, mode string) error {
	r, err := s.DB.Exec(`INSERT INTO sessions(started_at,seed,mode) VALUES (?,?,?)`, now(), seed, mode)
	if err != nil {
		return err
	}
	s.SessionID, err = r.LastInsertId()
	return err
}
