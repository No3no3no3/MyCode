package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	knowledge "mycode/internal/knowledge/markdown"

	_ "modernc.org/sqlite"
)

const (
	searchDatabasePath = ".mycode/search-v1.db"
	defaultSearchLimit = 10
)

var ErrEmptySearchQuery = errors.New("knowledge search query is empty")

// KnowledgeHit identifies a relevant Markdown section. Snippet is read from
// Markdown after FTS5 has selected the candidates; SQLite is not a body store.
type KnowledgeHit struct {
	Kind            knowledge.NoteType `json:"kind"`
	Title           string             `json:"title"`
	DocumentTitle   string             `json:"document_title"`
	Project         *ProjectRef        `json:"project,omitempty"`
	Unit            *UnitRef           `json:"unit,omitempty"`
	ContentRevision string             `json:"content_revision"`
	Snippet         string             `json:"snippet"`
	Score           float64            `json:"score"`
}

// SearchIndex owns the derived SQLite FTS5 index for one knowledge root.
// Markdown under root remains the only authoritative knowledge content.
type SearchIndex struct {
	root string
	db   *sql.DB
	mu   sync.Mutex
}

// OpenSearchIndex opens the derived index and reconciles it with Markdown.
func OpenSearchIndex(root string) (*SearchIndex, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(filepath.Join(root, ".mycode"), 0o755); err != nil {
		return nil, fmt.Errorf("create knowledge search directory: %w", err)
	}

	db, err := sql.Open("sqlite", filepath.Join(root, filepath.FromSlash(searchDatabasePath)))
	if err != nil {
		return nil, fmt.Errorf("open knowledge search index: %w", err)
	}
	db.SetMaxOpenConns(1)
	index := &SearchIndex{root: root, db: db}
	if err := index.initialize(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := index.Sync(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return index, nil
}

func (i *SearchIndex) Close() error {
	if i == nil || i.db == nil {
		return nil
	}
	return i.db.Close()
}

// Search reconciles changed Markdown files, queries title + heading + content,
// then reads only the selected sections from Markdown to build snippets.
func (i *SearchIndex) Search(ctx context.Context, query string) ([]KnowledgeHit, error) {
	if i == nil || i.db == nil {
		return nil, fmt.Errorf("knowledge search index is required")
	}
	matchQuery := buildMatchQuery(query)
	if matchQuery == "" {
		return nil, ErrEmptySearchQuery
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.syncLocked(ctx); err != nil {
		return nil, err
	}

	rows, err := i.db.QueryContext(ctx, `
		SELECT ref.kind, ref.file_path, ref.document_title, ref.h2, ref.h3,
		       ref.content_revision, bm25(knowledge_fts, 5.0, 3.0, 1.0)
		FROM knowledge_fts
		JOIN knowledge_search_ref AS ref ON ref.rowid = knowledge_fts.rowid
		WHERE knowledge_fts MATCH ?
		ORDER BY bm25(knowledge_fts, 5.0, 3.0, 1.0), ref.file_path, ref.h2, ref.h3
		LIMIT ?`, matchQuery, defaultSearchLimit)
	if err != nil {
		return nil, fmt.Errorf("search knowledge index: %w", err)
	}
	defer rows.Close()

	hits := make([]KnowledgeHit, 0)
	for rows.Next() {
		var hit KnowledgeHit
		var filePath, h2, h3 string
		var rank float64
		if err := rows.Scan(&hit.Kind, &filePath, &hit.DocumentTitle, &h2, &h3, &hit.ContentRevision, &rank); err != nil {
			return nil, fmt.Errorf("scan knowledge search result: %w", err)
		}
		if h3 != "" {
			hit.Title = h3
			hit.Unit = &UnitRef{FilePath: filePath, H2: h2, H3: h3}
		} else {
			hit.Title = h2
			hit.Project = &ProjectRef{FilePath: filePath}
		}
		hit.Score = -rank
		body, err := readMarkdownSection(i.root, filePath, h2, h3)
		if err != nil {
			return nil, fmt.Errorf("read search result %q: %w", filePath, err)
		}
		hit.Snippet = makeSnippet(body)
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate knowledge search results: %w", err)
	}
	return hits, nil
}
