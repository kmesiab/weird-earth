package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"

	"github.com/pressly/goose/v3"
)

func legacyBackfillMigration() *goose.Migration {
	return goose.NewGoMigration(3,
		&goose.GoFunc{RunTx: backfillLegacyAnchors},
		&goose.GoFunc{RunTx: func(context.Context, *sql.Tx) error { return nil }},
	)
}

// backfillLegacyAnchors copies legacy frame bytes and markdown field notes
// into anchors. Missing files leave the row in place with an empty image
// (a nil []byte binds as NULL, so COALESCE keeps image NOT NULL). Re-running is safe:
// rows that already have an image and notes are skipped.
func backfillLegacyAnchors(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT a.id,s.image_path,s.note,a.notes,COALESCE(a.log_ref,'') FROM anchors a JOIN scenes s ON s.id=a.scene_id WHERE length(a.image)=0 OR (a.notes='[]' AND s.note<>'')`)
	if err != nil {
		return err
	}
	type legacyImage struct {
		id     int64
		path   string
		note   string
		notes  string
		logRef string
	}
	var pending []legacyImage
	for rows.Next() {
		var item legacyImage
		if err := rows.Scan(&item.id, &item.path, &item.note, &item.notes, &item.logRef); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range pending {
		var img []byte
		if item.path != "" {
			img, _ = os.ReadFile(item.path)
		}
		_, markdownPath, _ := strings.Cut(item.logRef, " ")
		var markdown []byte
		if markdownPath != "" {
			markdown, _ = os.ReadFile(markdownPath)
			if len(img) == 0 {
				img, _ = os.ReadFile(strings.TrimSuffix(markdownPath, ".md") + ".jpg")
			}
		}
		notes := item.notes
		if notes == "[]" {
			legacyNotes := notesFromMarkdown(string(markdown))
			if len(legacyNotes) == 0 && strings.TrimSpace(item.note) != "" {
				legacyNotes = strings.Split(strings.TrimSpace(item.note), "\n")
			}
			if b, err := json.Marshal(legacyNotes); err == nil {
				notes = string(b)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE anchors SET image=CASE WHEN length(image)=0 THEN COALESCE(?, X'') ELSE image END,
			notes=CASE WHEN notes='[]' THEN ? ELSE notes END,
			log_ref=CASE WHEN length(?)>0 THEN NULL ELSE log_ref END WHERE id=?`, img, notes, img, item.id); err != nil {
			return err
		}
	}
	return nil
}

func notesFromMarkdown(markdown string) []string {
	_, section, ok := strings.Cut(markdown, "## Field notes since last entry\n\n")
	if !ok {
		return nil
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var notes []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if line != "" {
			notes = append(notes, line)
		}
	}
	return notes
}
