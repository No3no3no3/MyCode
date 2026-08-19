package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	knowledge "mycode/internal/knowledge/markdown"
)

type indexedFile struct {
	path            string
	size            int64
	modTimeUnixNano int64
	revision        string
}

func (i *SearchIndex) initialize(ctx context.Context) error {
	statements := []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE IF NOT EXISTS knowledge_search_file (
			file_path TEXT PRIMARY KEY,
			size INTEGER NOT NULL,
			mod_time_unix_nano INTEGER NOT NULL,
			content_revision TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS knowledge_search_ref (
			rowid INTEGER PRIMARY KEY,
			kind TEXT NOT NULL CHECK (kind IN ('project', 'topic')),
			file_path TEXT NOT NULL,
			document_title TEXT NOT NULL,
			h2 TEXT NOT NULL,
			h3 TEXT NOT NULL DEFAULT '',
			content_revision TEXT NOT NULL,
			UNIQUE (file_path, h2, h3),
			FOREIGN KEY (file_path) REFERENCES knowledge_search_file(file_path) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS knowledge_search_ref_file ON knowledge_search_ref(file_path)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_fts USING fts5(
			title,
			heading,
			content,
			content='',
			contentless_delete=1,
			tokenize='unicode61 remove_diacritics 2'
		)`,
	}
	for _, statement := range statements {
		if _, err := i.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize knowledge search index: %w", err)
		}
	}
	return nil
}

// Sync replaces the index for each changed Markdown file. It never writes to
// Markdown; the derived rows can always be rebuilt from the source files.
func (i *SearchIndex) Sync(ctx context.Context) error {
	if i == nil || i.db == nil {
		return fmt.Errorf("knowledge search index is required")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.syncLocked(ctx)
}

func (i *SearchIndex) syncLocked(ctx context.Context) error {
	current, err := collectSearchFiles(i.root)
	if err != nil {
		return fmt.Errorf("scan knowledge search files: %w", err)
	}
	indexed, err := i.loadIndexedFiles(ctx)
	if err != nil {
		return err
	}

	for filePath := range indexed {
		if _, exists := current[filePath]; exists {
			continue
		}
		if err := i.removeFile(ctx, filePath); err != nil {
			return err
		}
	}
	for filePath, info := range current {
		cached, exists := indexed[filePath]
		if exists && cached.size == info.Size() && cached.modTimeUnixNano == info.ModTime().UnixNano() {
			continue
		}
		contents, stableInfo, err := readSearchFileSnapshot(filepath.Join(i.root, filepath.FromSlash(filePath)), info)
		if err != nil {
			return fmt.Errorf("read knowledge search file %q: %w", filePath, err)
		}
		revision := searchContentRevision(contents)
		if exists && revision == cached.revision {
			if _, err := i.db.ExecContext(ctx, `UPDATE knowledge_search_file SET size = ?, mod_time_unix_nano = ? WHERE file_path = ?`, stableInfo.Size(), stableInfo.ModTime().UnixNano(), filePath); err != nil {
				return fmt.Errorf("refresh search metadata for %q: %w", filePath, err)
			}
			continue
		}
		if err := i.replaceFile(ctx, filePath, contents, stableInfo, revision); err != nil {
			return err
		}
	}
	return nil
}

func (i *SearchIndex) loadIndexedFiles(ctx context.Context) (map[string]indexedFile, error) {
	rows, err := i.db.QueryContext(ctx, `SELECT file_path, size, mod_time_unix_nano, content_revision FROM knowledge_search_file`)
	if err != nil {
		return nil, fmt.Errorf("read indexed knowledge files: %w", err)
	}
	defer rows.Close()
	result := make(map[string]indexedFile)
	for rows.Next() {
		var file indexedFile
		if err := rows.Scan(&file.path, &file.size, &file.modTimeUnixNano, &file.revision); err != nil {
			return nil, fmt.Errorf("scan indexed knowledge file: %w", err)
		}
		result[file.path] = file
	}
	return result, rows.Err()
}

func (i *SearchIndex) replaceFile(ctx context.Context, filePath string, contents []byte, info fs.FileInfo, revision string) error {
	noteType, err := knowledge.ParseNoteRelativePath(filePath)
	if err != nil {
		return err
	}
	records, err := parseSearchRecords(noteType, string(contents))
	if err != nil {
		return fmt.Errorf("parse knowledge search file %q: %w", filePath, err)
	}
	tx, err := i.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin search index update for %q: %w", filePath, err)
	}
	defer tx.Rollback()
	if err := deleteFileRows(ctx, tx, filePath); err != nil {
		return fmt.Errorf("delete old search index for %q: %w", filePath, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_search_file(file_path, size, mod_time_unix_nano, content_revision) VALUES (?, ?, ?, ?)`, filePath, info.Size(), info.ModTime().UnixNano(), revision); err != nil {
		return fmt.Errorf("insert search file %q: %w", filePath, err)
	}
	for _, record := range records {
		result, err := tx.ExecContext(ctx, `INSERT INTO knowledge_search_ref(kind, file_path, document_title, h2, h3, content_revision) VALUES (?, ?, ?, ?, ?, ?)`, record.kind, filePath, record.documentTitle, record.h2, record.h3, revision)
		if err != nil {
			return fmt.Errorf("insert search reference for %q: %w", filePath, err)
		}
		rowID, err := result.LastInsertId()
		if err != nil {
			return fmt.Errorf("read search reference id for %q: %w", filePath, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_fts(rowid, title, heading, content) VALUES (?, ?, ?, ?)`, rowID, tokenizeForIndex(i.tokenizer, record.documentTitle), tokenizeForIndex(i.tokenizer, record.heading()), tokenizeForIndex(i.tokenizer, record.body)); err != nil {
			return fmt.Errorf("insert full-text index for %q: %w", filePath, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit search index update for %q: %w", filePath, err)
	}
	return nil
}

func (i *SearchIndex) removeFile(ctx context.Context, filePath string) error {
	tx, err := i.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin search index removal for %q: %w", filePath, err)
	}
	defer tx.Rollback()
	if err := deleteFileRows(ctx, tx, filePath); err != nil {
		return fmt.Errorf("remove search index for %q: %w", filePath, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit search index removal for %q: %w", filePath, err)
	}
	return nil
}

func deleteFileRows(ctx context.Context, tx *sql.Tx, filePath string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE rowid IN (SELECT rowid FROM knowledge_search_ref WHERE file_path = ?)`, filePath); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM knowledge_search_file WHERE file_path = ?`, filePath)
	return err
}

func collectSearchFiles(root string) (map[string]fs.FileInfo, error) {
	result := make(map[string]fs.FileInfo)
	err := filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if filePath != root && entry.Name() == ".mycode" {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || filepath.Ext(entry.Name()) != ".md" || entry.Name() == "index.md" {
			return nil
		}
		relativePath, err := filepath.Rel(root, filePath)
		if err != nil {
			return err
		}
		relativePath = filepath.ToSlash(relativePath)
		noteType, err := knowledge.ParseNoteRelativePath(relativePath)
		if err != nil {
			return fmt.Errorf("search file %q: %w", relativePath, err)
		}
		if noteType != knowledge.NoteProject && noteType != knowledge.NoteTopic {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		result[relativePath] = info
		return nil
	})
	return result, err
}

func readSearchFileSnapshot(target string, initial fs.FileInfo) ([]byte, fs.FileInfo, error) {
	before := initial
	for attempt := 0; attempt < 2; attempt++ {
		contents, err := os.ReadFile(target)
		if err != nil {
			return nil, nil, err
		}
		after, err := os.Stat(target)
		if err != nil {
			return nil, nil, err
		}
		if before.Size() == after.Size() && before.ModTime().UnixNano() == after.ModTime().UnixNano() {
			return contents, after, nil
		}
		before = after
	}
	return nil, nil, errors.New("file kept changing while it was indexed")
}

func searchContentRevision(contents []byte) string {
	digest := sha256.Sum256(contents)
	return "sha256:" + hex.EncodeToString(digest[:])
}
