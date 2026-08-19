package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	knowledge "mycode/internal/knowledge/markdown"
)

var ErrKnowledgeNotFound = errors.New("knowledge target not found")

var ErrKnowledgeStoreClosed = errors.New("knowledge store is closed")

// ProjectRef locates one Project Markdown document. The path is relative to the
// knowledge root; no derived catalog ID leaks through this public contract.
type ProjectRef struct {
	FilePath string `json:"file_path"`
}

// UnitRef locates one H3 knowledge unit inside a Markdown document.
type UnitRef struct {
	FilePath string `json:"file_path"`
	H2       string `json:"h2"`
	H3       string `json:"h3"`
}

type KnowledgeUnit struct {
	Ref             UnitRef            `json:"ref"`
	Kind            knowledge.NoteType `json:"kind"`
	DocumentTitle   string             `json:"document_title"`
	ContentRevision string             `json:"content_revision"`
	BodyMarkdown    string             `json:"body_markdown"`
}

type KnowledgeStore interface {
	Search(ctx context.Context, request SearchRequest) ([]KnowledgeHit, error)
	ReadProject(ctx context.Context, ref ProjectRef) (ProjectState, error)
	ReadUnit(ctx context.Context, ref UnitRef) (KnowledgeUnit, error)
	Apply(ctx context.Context, changes []MarkdownChangeSet) error
}

// MarkdownKnowledgeStore composes authoritative Markdown reads and writes with
// the derived FTS5 search index.
type MarkdownKnowledgeStore struct {
	root   string
	writer *MarkdownWriter
	search *SearchIndex
	mu     sync.RWMutex
	closed bool
}

var _ KnowledgeStore = (*MarkdownKnowledgeStore)(nil)

func NewMarkdownKnowledgeStore(root string) (*MarkdownKnowledgeStore, error) {
	writer, err := NewMarkdownWriter(root)
	if err != nil {
		return nil, err
	}
	search, err := OpenSearchIndex(root)
	if err != nil {
		return nil, err
	}
	return &MarkdownKnowledgeStore{root: filepath.Clean(root), writer: writer, search: search}, nil
}

func (s *MarkdownKnowledgeStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.search == nil {
		return nil
	}
	return s.search.Close()
}

func (s *MarkdownKnowledgeStore) Search(ctx context.Context, request SearchRequest) ([]KnowledgeHit, error) {
	if s == nil || s.search == nil {
		return nil, fmt.Errorf("knowledge store is required")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrKnowledgeStoreClosed
	}
	return s.search.Search(ctx, request)
}

func (s *MarkdownKnowledgeStore) ReadProject(ctx context.Context, ref ProjectRef) (ProjectState, error) {
	if s == nil {
		return ProjectState{}, fmt.Errorf("knowledge store is required")
	}
	if err := ctx.Err(); err != nil {
		return ProjectState{}, err
	}
	if err := validateProjectRef(ref); err != nil {
		return ProjectState{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ProjectState{}, ErrKnowledgeStoreClosed
	}
	contents, parsed, _, err := s.readNote(ref.FilePath, knowledge.NoteProject)
	if err != nil {
		return ProjectState{}, err
	}
	state, err := parseProjectStateMarkdown(string(contents), parsed)
	if err != nil {
		return ProjectState{}, fmt.Errorf("parse project %q: %w", ref.FilePath, err)
	}
	return state, nil
}

func (s *MarkdownKnowledgeStore) ReadUnit(ctx context.Context, ref UnitRef) (KnowledgeUnit, error) {
	if s == nil {
		return KnowledgeUnit{}, fmt.Errorf("knowledge store is required")
	}
	if err := ctx.Err(); err != nil {
		return KnowledgeUnit{}, err
	}
	if err := validateUnitRef(ref); err != nil {
		return KnowledgeUnit{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return KnowledgeUnit{}, ErrKnowledgeStoreClosed
	}
	contents, parsed, noteType, err := s.readNote(ref.FilePath, "")
	if err != nil {
		return KnowledgeUnit{}, err
	}
	if noteType != knowledge.NoteTopic && noteType != knowledge.NoteProject {
		return KnowledgeUnit{}, fmt.Errorf("unit file %q has unsupported type %q", ref.FilePath, noteType)
	}
	for _, category := range parsed.categories {
		if category.Title != ref.H2 {
			continue
		}
		for _, unit := range category.Units {
			if unit.Title != ref.H3 {
				continue
			}
			return KnowledgeUnit{
				Ref: ref, Kind: noteType, DocumentTitle: parsed.title,
				ContentRevision: contentRevision(contents), BodyMarkdown: parsed.unitBodies[unit.ID],
			}, nil
		}
	}
	return KnowledgeUnit{}, fmt.Errorf("%w: H2=%q H3=%q in %s", ErrKnowledgeNotFound, ref.H2, ref.H3, ref.FilePath)
}

func (s *MarkdownKnowledgeStore) Apply(ctx context.Context, changes []MarkdownChangeSet) error {
	if s == nil || s.writer == nil || s.search == nil {
		return fmt.Errorf("knowledge store is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrKnowledgeStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.writer.Apply(changes); err != nil {
		return err
	}
	index, err := OpenKnowledgeIndex(s.root)
	if err != nil {
		return fmt.Errorf("Markdown committed but catalog index refresh failed: %w", err)
	}
	if err := RebuildKnowledgeIndex(s.root, index.Catalog()); err != nil {
		return fmt.Errorf("Markdown committed but readable index refresh failed: %w", err)
	}
	if err := s.search.Sync(context.Background()); err != nil {
		return fmt.Errorf("Markdown committed but search index refresh failed: %w", err)
	}
	return nil
}

func (s *MarkdownKnowledgeStore) readNote(filePath string, expected knowledge.NoteType) ([]byte, parsedCatalogNote, knowledge.NoteType, error) {
	noteType, err := knowledge.ParseNoteRelativePath(filePath)
	if err != nil {
		return nil, parsedCatalogNote{}, "", err
	}
	if expected != "" && noteType != expected {
		return nil, parsedCatalogNote{}, "", fmt.Errorf("knowledge file %q has type %q, want %q", filePath, noteType, expected)
	}
	target := filepath.Join(s.root, filepath.FromSlash(filePath))
	initial, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, parsedCatalogNote{}, "", fmt.Errorf("%w: %s", ErrKnowledgeNotFound, filePath)
	}
	if err != nil {
		return nil, parsedCatalogNote{}, "", fmt.Errorf("stat knowledge file %q: %w", filePath, err)
	}
	contents, _, err := readCatalogFileSnapshot(target, initial)
	if errors.Is(err, os.ErrNotExist) {
		return nil, parsedCatalogNote{}, "", fmt.Errorf("%w: %s", ErrKnowledgeNotFound, filePath)
	}
	if err != nil {
		return nil, parsedCatalogNote{}, "", fmt.Errorf("read knowledge file %q: %w", filePath, err)
	}
	parsed, err := parseCatalogMarkdown(filePath, string(contents))
	if err != nil {
		return nil, parsedCatalogNote{}, "", fmt.Errorf("parse knowledge file %q: %w", filePath, err)
	}
	return contents, parsed, noteType, nil
}

func validateProjectRef(ref ProjectRef) error {
	if strings.TrimSpace(ref.FilePath) == "" {
		return fmt.Errorf("project ref file_path is required")
	}
	noteType, err := knowledge.ParseNoteRelativePath(ref.FilePath)
	if err != nil {
		return err
	}
	if noteType != knowledge.NoteProject {
		return fmt.Errorf("project ref %q is not a project path", ref.FilePath)
	}
	return nil
}

func validateUnitRef(ref UnitRef) error {
	if strings.TrimSpace(ref.FilePath) == "" {
		return fmt.Errorf("unit ref file_path is required")
	}
	if _, err := knowledge.ParseNoteRelativePath(ref.FilePath); err != nil {
		return err
	}
	for name, value := range map[string]string{"h2": ref.H2, "h3": ref.H3} {
		if strings.TrimSpace(value) == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("unit ref %s must be a non-empty trimmed single line", name)
		}
	}
	return nil
}
