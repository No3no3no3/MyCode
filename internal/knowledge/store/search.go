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
	searchDatabasePath = ".mycode/search-v2.db"
	defaultSearchLimit = 10
)

var ErrEmptySearchQuery = errors.New("knowledge search query is empty")

// SearchRequest keeps the original query available for deterministic fallback
// while allowing an application layer to provide intent-aware keywords.
type SearchRequest struct {
	Query    string   `json:"query"`
	Keywords []string `json:"keywords,omitempty"`
}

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
	root      string
	db        *sql.DB
	tokenizer SearchTokenizer
	mu        sync.Mutex
}

type searchMatch struct {
	hit      KnowledgeHit
	filePath string
	h2       string
	h3       string
}

// OpenSearchIndex opens the derived index and reconciles it with Markdown.
func OpenSearchIndex(root string) (*SearchIndex, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	root = filepath.Clean(root)
	tokenizer, err := NewGSESearchTokenizer()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, ".mycode"), 0o755); err != nil {
		return nil, fmt.Errorf("create knowledge search directory: %w", err)
	}

	db, err := sql.Open("sqlite", filepath.Join(root, filepath.FromSlash(searchDatabasePath)))
	if err != nil {
		return nil, fmt.Errorf("open knowledge search index: %w", err)
	}
	db.SetMaxOpenConns(1)
	index := &SearchIndex{root: root, db: db, tokenizer: tokenizer}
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
func (i *SearchIndex) Search(ctx context.Context, request SearchRequest) ([]KnowledgeHit, error) {
	if i == nil || i.db == nil || i.tokenizer == nil {
		return nil, fmt.Errorf("knowledge search index is required")
	}
	if strings.TrimSpace(request.Query) == "" {
		return nil, ErrEmptySearchQuery
	}
	terms, hasKeywords := requestSearchTerms(i.tokenizer, request)
	if len(terms) == 0 {
		return nil, ErrEmptySearchQuery
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.syncLocked(ctx); err != nil {
		return nil, err
	}

	matches := make([]searchMatch, 0, defaultSearchLimit)
	seen := make(map[string]struct{})
	appendUnique := func(items []searchMatch) {
		for _, item := range items {
			identity := item.filePath + "\x00" + item.h2 + "\x00" + item.h3
			if _, exists := seen[identity]; exists {
				continue
			}
			seen[identity] = struct{}{}
			matches = append(matches, item)
			if len(matches) == defaultSearchLimit {
				return
			}
		}
	}
	if hasKeywords {
		strict, err := i.queryMatches(ctx, buildMatchQuery(terms, true), defaultSearchLimit)
		if err != nil {
			return nil, err
		}
		appendUnique(strict)
	}
	if len(matches) < defaultSearchLimit {
		limit := defaultSearchLimit
		if hasKeywords {
			limit += len(matches)
		}
		relaxed, err := i.queryMatches(ctx, buildMatchQuery(terms, false), limit)
		if err != nil {
			return nil, err
		}
		appendUnique(relaxed)
	}

	hits := make([]KnowledgeHit, 0, len(matches))
	for _, match := range matches {
		body, err := readMarkdownSection(i.root, match.filePath, match.h2, match.h3)
		if err != nil {
			return nil, fmt.Errorf("read search result %q: %w", match.filePath, err)
		}
		match.hit.Snippet = makeSnippet(body)
		hits = append(hits, match.hit)
	}
	return hits, nil
}

func (i *SearchIndex) queryMatches(ctx context.Context, matchQuery string, limit int) ([]searchMatch, error) {
	rows, err := i.db.QueryContext(ctx, `
		SELECT ref.kind, ref.file_path, ref.document_title, ref.h2, ref.h3,
		       ref.content_revision, bm25(knowledge_fts, 5.0, 3.0, 1.0)
		FROM knowledge_fts
		JOIN knowledge_search_ref AS ref ON ref.rowid = knowledge_fts.rowid
		WHERE knowledge_fts MATCH ?
		ORDER BY bm25(knowledge_fts, 5.0, 3.0, 1.0), ref.file_path, ref.h2, ref.h3
		LIMIT ?`, matchQuery, limit)
	if err != nil {
		return nil, fmt.Errorf("search knowledge index: %w", err)
	}
	defer rows.Close()

	matches := make([]searchMatch, 0)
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
		matches = append(matches, searchMatch{hit: hit, filePath: filePath, h2: h2, h3: h3})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate knowledge search results: %w", err)
	}
	return matches, nil
}

// requestSearchTerms 将查询的keyword进行分词
func requestSearchTerms(tokenizer SearchTokenizer, request SearchRequest) ([]string, bool) {
	terms := make([]string, 0)
	seen := make(map[string]struct{})
	for _, keyword := range request.Keywords {
		for _, term := range tokenizer.Tokenize(keyword) {
			if _, exists := seen[term]; exists {
				continue
			}
			seen[term] = struct{}{}
			terms = append(terms, term)
		}
	}
	if len(terms) > 0 {
		return terms, true
	}
	for _, term := range tokenizer.Tokenize(request.Query) {
		if _, exists := seen[term]; exists {
			continue
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	return terms, false
}
