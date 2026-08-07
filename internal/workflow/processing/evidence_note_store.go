package processing

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	knowledge "mycode/internal/knowledge/markdown"
)

const evidenceNoteIndexSchemaVersion = 1

// EvidenceUnitNote is an internal, concise Markdown integration of one Unit.
// It is not a final user note and does not copy complete conversations.
type EvidenceUnitNote struct {
	Entry       EvidenceNoteIndexEntry `json:"entry"`
	Markdown    string                 `json:"markdown"`
	FragmentIDs []string               `json:"fragment_ids"`
}

func (n EvidenceUnitNote) Validate() error {
	if err := n.Entry.Validate(); err != nil {
		return fmt.Errorf("entry: %w", err)
	}
	if strings.TrimSpace(n.Markdown) == "" {
		return fmt.Errorf("evidence note markdown is required")
	}
	if ComputeNoteContentHash([]byte(n.Markdown)) != n.Entry.ContentHash {
		return fmt.Errorf("evidence note content hash does not match markdown")
	}
	seen := make(map[string]struct{}, len(n.FragmentIDs))
	for index, fragmentID := range n.FragmentIDs {
		if strings.TrimSpace(fragmentID) == "" {
			return fmt.Errorf("fragment_ids[%d] is required", index)
		}
		if _, exists := seen[fragmentID]; exists {
			return fmt.Errorf("fragment_ids[%d] duplicates %q", index, fragmentID)
		}
		seen[fragmentID] = struct{}{}
	}
	return nil
}

type EvidenceNoteStore interface {
	Find(context.Context, Destination, string) (EvidenceUnitNote, bool, error)
	Put(context.Context, EvidenceUnitNote) (EvidenceUnitNote, error)
	Related(context.Context, Destination, string) ([]EvidenceUnitNote, error)
}

type DirectoryEvidenceNoteStore struct {
	root string
	mu   sync.Mutex
}

func NewDirectoryEvidenceNoteStore(root string) (*DirectoryEvidenceNoteStore, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, fmt.Errorf("evidence note root is required")
	}
	return &DirectoryEvidenceNoteStore{root: filepath.Clean(root)}, nil
}

type evidenceNoteIndexFile struct {
	SchemaVersion int                      `json:"schema_version"`
	Notes         []EvidenceNoteIndexEntry `json:"notes"`
}

func (s *DirectoryEvidenceNoteStore) Find(ctx context.Context, destination Destination, unitTitle string) (EvidenceUnitNote, bool, error) {
	if err := ctx.Err(); err != nil {
		return EvidenceUnitNote{}, false, err
	}
	if err := destination.Validate(); err != nil {
		return EvidenceUnitNote{}, false, err
	}
	if err := validateUnitTitle(unitTitle); err != nil {
		return EvidenceUnitNote{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index, err := s.loadIndex()
	if err != nil {
		return EvidenceUnitNote{}, false, err
	}
	want := unitGroupKey(destination, unitTitle)
	for _, entry := range index.Notes {
		if unitGroupKey(entry.Destination, entry.UnitTitle) != want {
			continue
		}
		note, err := s.readNote(entry)
		if err != nil {
			return EvidenceUnitNote{}, false, err
		}
		return note, true, nil
	}
	return EvidenceUnitNote{}, false, nil
}

func (s *DirectoryEvidenceNoteStore) Related(ctx context.Context, destination Destination, unitTitle string) ([]EvidenceUnitNote, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := destination.Validate(); err != nil {
		return nil, err
	}
	if err := validateUnitTitle(unitTitle); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index, err := s.loadIndex()
	if err != nil {
		return nil, err
	}
	want := unitGroupKey(destination, unitTitle)
	notes := make([]EvidenceUnitNote, 0, 1)
	for _, entry := range index.Notes {
		if unitGroupKey(entry.Destination, entry.UnitTitle) != want {
			continue
		}
		note, err := s.readNote(entry)
		if err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, nil
}

func (s *DirectoryEvidenceNoteStore) Put(ctx context.Context, note EvidenceUnitNote) (EvidenceUnitNote, error) {
	if err := ctx.Err(); err != nil {
		return EvidenceUnitNote{}, err
	}
	if strings.TrimSpace(note.Markdown) == "" {
		return EvidenceUnitNote{}, fmt.Errorf("evidence note markdown is required")
	}
	note.Entry.ContentHash = ComputeNoteContentHash([]byte(note.Markdown))
	if err := note.Validate(); err != nil {
		return EvidenceUnitNote{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	index, err := s.loadIndex()
	if err != nil {
		return EvidenceUnitNote{}, err
	}
	target := filepath.Join(s.root, filepath.FromSlash(note.Entry.FilePath))
	if err := ensurePathWithinRoot(s.root, target); err != nil {
		return EvidenceUnitNote{}, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return EvidenceUnitNote{}, fmt.Errorf("create evidence note directory: %w", err)
	}
	if err := writeAtomicFile(target, []byte(note.Markdown), 0o644); err != nil {
		return EvidenceUnitNote{}, fmt.Errorf("write evidence note: %w", err)
	}

	replaced := false
	for noteIndex := range index.Notes {
		if index.Notes[noteIndex].NoteID == note.Entry.NoteID {
			index.Notes[noteIndex] = note.Entry
			replaced = true
			break
		}
	}
	if !replaced {
		index.Notes = append(index.Notes, note.Entry)
	}
	sort.Slice(index.Notes, func(i, j int) bool { return index.Notes[i].FilePath < index.Notes[j].FilePath })
	if err := s.writeIndex(index); err != nil {
		return EvidenceUnitNote{}, err
	}
	return note, nil
}

func newEvidenceUnitNoteIdentity(group UnitGroup) (EvidenceNoteIndexEntry, error) {
	if err := group.Validate(); err != nil {
		return EvidenceNoteIndexEntry{}, err
	}
	destinationName, err := knowledge.NormalizeNoteName(group.Destination.Name)
	if err != nil {
		return EvidenceNoteIndexEntry{}, fmt.Errorf("destination name: %w", err)
	}
	unitName, err := knowledge.NormalizeNoteName(group.UnitTitle)
	if err != nil {
		return EvidenceNoteIndexEntry{}, fmt.Errorf("unit title: %w", err)
	}
	stableID := stableUnitGroupID(unitGroupKey(group.Destination, group.UnitTitle))
	digest := strings.TrimPrefix(stableID, "unit-")
	noteID := "evidence-" + digest
	fileName := destinationName + "--" + unitName + "--" + digest[:8] + ".md"
	entry := EvidenceNoteIndexEntry{
		NoteID:      noteID,
		FilePath:    path.Join("notes", string(group.Destination.Type), fileName),
		Destination: group.Destination,
		UnitTitle:   group.UnitTitle,
		ContentHash: ComputeNoteContentHash(nil),
	}
	if err := entry.Validate(); err != nil {
		return EvidenceNoteIndexEntry{}, err
	}
	return entry, nil
}

func (s *DirectoryEvidenceNoteStore) loadIndex() (evidenceNoteIndexFile, error) {
	contents, err := os.ReadFile(filepath.Join(s.root, "index.json"))
	if os.IsNotExist(err) {
		return evidenceNoteIndexFile{SchemaVersion: evidenceNoteIndexSchemaVersion, Notes: []EvidenceNoteIndexEntry{}}, nil
	}
	if err != nil {
		return evidenceNoteIndexFile{}, fmt.Errorf("read evidence note index: %w", err)
	}
	var index evidenceNoteIndexFile
	if err := json.Unmarshal(contents, &index); err != nil {
		return evidenceNoteIndexFile{}, fmt.Errorf("decode evidence note index: %w", err)
	}
	if index.SchemaVersion != evidenceNoteIndexSchemaVersion {
		return evidenceNoteIndexFile{}, fmt.Errorf("unsupported evidence note index schema version %d", index.SchemaVersion)
	}
	seenIDs := make(map[string]struct{}, len(index.Notes))
	seenPaths := make(map[string]struct{}, len(index.Notes))
	for noteIndex, entry := range index.Notes {
		if err := entry.Validate(); err != nil {
			return evidenceNoteIndexFile{}, fmt.Errorf("index notes[%d]: %w", noteIndex, err)
		}
		if _, exists := seenIDs[entry.NoteID]; exists {
			return evidenceNoteIndexFile{}, fmt.Errorf("index notes[%d] duplicates note id %q", noteIndex, entry.NoteID)
		}
		if _, exists := seenPaths[entry.FilePath]; exists {
			return evidenceNoteIndexFile{}, fmt.Errorf("index notes[%d] duplicates file path %q", noteIndex, entry.FilePath)
		}
		seenIDs[entry.NoteID] = struct{}{}
		seenPaths[entry.FilePath] = struct{}{}
	}
	return index, nil
}

func (s *DirectoryEvidenceNoteStore) readNote(entry EvidenceNoteIndexEntry) (EvidenceUnitNote, error) {
	target := filepath.Join(s.root, filepath.FromSlash(entry.FilePath))
	if err := ensurePathWithinRoot(s.root, target); err != nil {
		return EvidenceUnitNote{}, err
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		return EvidenceUnitNote{}, fmt.Errorf("read evidence note %q: %w", entry.FilePath, err)
	}
	note := EvidenceUnitNote{
		Entry:       entry,
		Markdown:    string(contents),
		FragmentIDs: parseEvidenceFragmentIDs(string(contents)),
	}
	if err := note.Validate(); err != nil {
		return EvidenceUnitNote{}, fmt.Errorf("evidence note %q: %w", entry.FilePath, err)
	}
	return note, nil
}

func (s *DirectoryEvidenceNoteStore) writeIndex(index evidenceNoteIndexFile) error {
	if err := os.MkdirAll(s.root, 0o755); err != nil {
		return fmt.Errorf("create evidence root: %w", err)
	}
	contents, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return fmt.Errorf("encode evidence note index: %w", err)
	}
	contents = append(contents, '\n')
	if err := writeAtomicFile(filepath.Join(s.root, "index.json"), contents, 0o644); err != nil {
		return fmt.Errorf("write evidence note index: %w", err)
	}
	return nil
}

func ensurePathWithinRoot(root, target string) error {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return fmt.Errorf("resolve evidence note path: %w", err)
	}
	if !filepath.IsLocal(relative) {
		return fmt.Errorf("evidence note path escapes its root")
	}
	return nil
}

func writeAtomicFile(target string, content []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(target), ".mycode-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, target)
}

func parseEvidenceFragmentIDs(markdown string) []string {
	const prefix = "<!-- mycode:fragment="
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, line := range strings.Split(markdown, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, " -->") {
			continue
		}
		fragmentID := strings.TrimSuffix(strings.TrimPrefix(line, prefix), " -->")
		if fragmentID == "" {
			continue
		}
		if _, exists := seen[fragmentID]; exists {
			continue
		}
		seen[fragmentID] = struct{}{}
		result = append(result, fragmentID)
	}
	return result
}
