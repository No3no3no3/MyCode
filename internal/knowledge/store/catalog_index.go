package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	knowledge "mycode/internal/knowledge/markdown"
)

const (
	catalogIndexVersion = 1
	catalogIndexPath    = ".mycode/catalog-v1.json"
)

type catalogFileRecord struct {
	FilePath         string               `json:"file_path"`
	NoteType         knowledge.NoteType   `json:"note_type"`
	Size             int64                `json:"size"`
	ModTimeUnixNano  int64                `json:"mod_time_unix_nano"`
	ContentRevision  string               `json:"content_revision"`
	ResolverRevision string               `json:"resolver_revision"`
	Topic            *TopicCatalogEntry   `json:"topic,omitempty"`
	Project          *ProjectCatalogEntry `json:"project,omitempty"`
	Inbox            *InboxCatalogEntry   `json:"inbox,omitempty"`
}

type persistedCatalogIndex struct {
	Version int                 `json:"version"`
	Files   []catalogFileRecord `json:"files"`
}

// KnowledgeIndex owns the lightweight, derived catalog cache. Markdown remains
// authoritative; records are replaced whenever file metadata or a strong load
// shows that the source bytes changed.
type KnowledgeIndex struct {
	root  string
	files map[string]catalogFileRecord
}

func OpenKnowledgeIndex(root string) (*KnowledgeIndex, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	root = filepath.Clean(root)
	index := &KnowledgeIndex{root: root, files: make(map[string]catalogFileRecord)}
	cached, usable, err := readPersistedCatalogIndex(root)
	if err != nil {
		return nil, err
	}
	if usable {
		for _, record := range cached.Files {
			_, duplicate := index.files[record.FilePath]
			if err := validateCatalogFileRecord(record); err != nil || duplicate {
				usable = false
				index.files = make(map[string]catalogFileRecord)
				break
			}
			index.files[record.FilePath] = record
		}
	}

	current, rootExists, err := collectKnowledgeFileMetadata(root)
	if err != nil {
		return nil, err
	}
	dirty := !usable
	for filePath := range index.files {
		if _, exists := current[filePath]; !exists {
			delete(index.files, filePath)
			dirty = true
		}
	}
	for filePath, info := range current {
		record, exists := index.files[filePath]
		if usable && exists && record.Size == info.Size() && record.ModTimeUnixNano == info.ModTime().UnixNano() {
			continue
		}
		refreshed, err := buildCatalogFileRecord(root, filePath, info)
		if err != nil {
			return nil, err
		}
		index.files[filePath] = refreshed
		dirty = true
	}
	if dirty && rootExists {
		if err := index.save(); err != nil {
			return nil, fmt.Errorf("save knowledge catalog index: %w", err)
		}
	}
	return index, nil
}

func rebuildKnowledgeIndexCache(root string) (*KnowledgeIndex, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	root = filepath.Clean(root)
	index := &KnowledgeIndex{root: root, files: make(map[string]catalogFileRecord)}
	current, rootExists, err := collectKnowledgeFileMetadata(root)
	if err != nil {
		return nil, err
	}
	for filePath, info := range current {
		record, err := buildCatalogFileRecord(root, filePath, info)
		if err != nil {
			return nil, err
		}
		index.files[filePath] = record
	}
	if rootExists {
		if err := index.save(); err != nil {
			return nil, fmt.Errorf("save knowledge catalog index: %w", err)
		}
	}
	return index, nil
}

func (i *KnowledgeIndex) Catalog() KnowledgeCatalog {
	catalog := KnowledgeCatalog{Topics: []TopicCatalogEntry{}, Projects: []ProjectCatalogEntry{}, Inbox: []InboxCatalogEntry{}}
	paths := make([]string, 0, len(i.files))
	for filePath := range i.files {
		paths = append(paths, filePath)
	}
	sort.Strings(paths)
	for _, filePath := range paths {
		record := i.files[filePath]
		switch {
		case record.Topic != nil:
			entry := *record.Topic
			entry.ContentRevision, entry.ResolverRevision = record.ContentRevision, record.ResolverRevision
			catalog.Topics = append(catalog.Topics, entry)
		case record.Project != nil:
			entry := *record.Project
			entry.ContentRevision, entry.ResolverRevision = record.ContentRevision, record.ResolverRevision
			catalog.Projects = append(catalog.Projects, entry)
		case record.Inbox != nil:
			entry := *record.Inbox
			entry.ContentRevision = record.ContentRevision
			catalog.Inbox = append(catalog.Inbox, entry)
		}
	}
	return catalog
}

func (i *KnowledgeIndex) ContentRevision(filePath string) string {
	if i == nil {
		return ""
	}
	return i.files[filePath].ContentRevision
}

// RefreshPaths updates only files committed by the writer. If this save fails,
// the next OpenKnowledgeIndex call repairs the stale cache from file metadata.
func (i *KnowledgeIndex) RefreshPaths(filePaths []string) error {
	if i == nil {
		return fmt.Errorf("knowledge index is required")
	}
	seen := make(map[string]struct{}, len(filePaths))
	for _, filePath := range filePaths {
		if _, duplicate := seen[filePath]; duplicate {
			continue
		}
		seen[filePath] = struct{}{}
		target := filepath.Join(i.root, filepath.FromSlash(filePath))
		info, err := os.Stat(target)
		if errors.Is(err, os.ErrNotExist) {
			delete(i.files, filePath)
			continue
		}
		if err != nil {
			return fmt.Errorf("stat catalog file %q: %w", filePath, err)
		}
		record, err := buildCatalogFileRecord(i.root, filePath, info)
		if err != nil {
			return err
		}
		i.files[filePath] = record
	}
	return i.save()
}

func (i *KnowledgeIndex) replaceRecord(record catalogFileRecord) error {
	if i == nil {
		return fmt.Errorf("knowledge index is required")
	}
	i.files[record.FilePath] = record
	return i.save()
}

func (i *KnowledgeIndex) removeRecord(filePath string) error {
	if i == nil {
		return fmt.Errorf("knowledge index is required")
	}
	delete(i.files, filePath)
	return i.save()
}

func (i *KnowledgeIndex) save() error {
	if err := os.MkdirAll(filepath.Join(i.root, ".mycode"), 0o755); err != nil {
		return err
	}
	paths := make([]string, 0, len(i.files))
	for filePath := range i.files {
		paths = append(paths, filePath)
	}
	sort.Strings(paths)
	persisted := persistedCatalogIndex{Version: catalogIndexVersion, Files: make([]catalogFileRecord, 0, len(paths))}
	for _, filePath := range paths {
		persisted.Files = append(persisted.Files, i.files[filePath])
	}
	payload, err := json.MarshalIndent(persisted, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	directory := filepath.Join(i.root, ".mycode")
	temporary, err := os.CreateTemp(directory, ".catalog-v1-*.json")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.Write(payload); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, filepath.Join(i.root, filepath.FromSlash(catalogIndexPath)))
}

func readPersistedCatalogIndex(root string) (persistedCatalogIndex, bool, error) {
	path := filepath.Join(root, filepath.FromSlash(catalogIndexPath))
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return persistedCatalogIndex{}, false, nil
	}
	if err != nil {
		return persistedCatalogIndex{}, false, fmt.Errorf("read knowledge catalog index: %w", err)
	}
	var persisted persistedCatalogIndex
	decoder := json.NewDecoder(strings.NewReader(string(contents)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&persisted); err != nil {
		return persistedCatalogIndex{}, false, nil
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF || persisted.Version != catalogIndexVersion || persisted.Files == nil {
		return persistedCatalogIndex{}, false, nil
	}
	return persisted, true, nil
}

func collectKnowledgeFileMetadata(root string) (map[string]fs.FileInfo, bool, error) {
	result := make(map[string]fs.FileInfo)
	_, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) {
		return result, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	err = filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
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
		if _, err := knowledge.ParseNoteRelativePath(relativePath); err != nil {
			return fmt.Errorf("catalog file %q: %w", relativePath, err)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		result[relativePath] = info
		return nil
	})
	return result, true, err
}

func buildCatalogFileRecord(root, relativePath string, info fs.FileInfo) (catalogFileRecord, error) {
	contents, stableInfo, err := readCatalogFileSnapshot(filepath.Join(root, filepath.FromSlash(relativePath)), info)
	if err != nil {
		return catalogFileRecord{}, fmt.Errorf("read catalog file %q: %w", relativePath, err)
	}
	return buildCatalogFileRecordFromContents(relativePath, contents, stableInfo)
}

// readCatalogFileSnapshot 无锁实现文件一致性读取
func readCatalogFileSnapshot(target string, initial fs.FileInfo) ([]byte, fs.FileInfo, error) {
	before := initial
	if before == nil {
		var err error
		before, err = os.Stat(target)
		if err != nil {
			return nil, nil, err
		}
	}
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
	return nil, nil, fmt.Errorf("file kept changing while it was indexed")
}

func buildCatalogFileRecordFromContents(relativePath string, contents []byte, info fs.FileInfo) (catalogFileRecord, error) {
	noteType, err := knowledge.ParseNoteRelativePath(relativePath)
	if err != nil {
		return catalogFileRecord{}, err
	}
	parsed, err := parseCatalogMarkdown(relativePath, string(contents))
	if err != nil {
		return catalogFileRecord{}, fmt.Errorf("parse catalog file %q: %w", relativePath, err)
	}
	record := catalogFileRecord{
		FilePath: relativePath, NoteType: noteType, Size: info.Size(), ModTimeUnixNano: info.ModTime().UnixNano(),
		ContentRevision: contentRevision(contents),
	}
	switch noteType {
	case knowledge.NoteTopic:
		entry := TopicCatalogEntry{FilePath: relativePath, TopicTitle: parsed.title, Categories: parsed.categories}
		record.ResolverRevision = topicResolverRevision(entry)
		record.Topic = &entry
	case knowledge.NoteProject:
		entry := ProjectCatalogEntry{ID: stableCatalogProjectID(relativePath, parsed.title), FilePath: relativePath, ProjectTitle: parsed.title, Units: parsed.units}
		record.ResolverRevision = projectResolverRevision(entry)
		record.Project = &entry
	case knowledge.NoteInbox:
		entry := InboxCatalogEntry{FilePath: relativePath, Title: parsed.title}
		record.ResolverRevision = hashRevision("inbox", relativePath, parsed.title)
		record.Inbox = &entry
	}
	return record, nil
}

func validateCatalogFileRecord(record catalogFileRecord) error {
	noteType, err := knowledge.ParseNoteRelativePath(record.FilePath)
	if err != nil || noteType != record.NoteType || record.Size < 0 || record.ContentRevision == "" || record.ResolverRevision == "" {
		return fmt.Errorf("invalid catalog file record %q", record.FilePath)
	}
	owned := 0
	if record.Topic != nil {
		owned++
	}
	if record.Project != nil {
		owned++
	}
	if record.Inbox != nil {
		owned++
	}
	if owned != 1 {
		return fmt.Errorf("catalog file record %q must contain one note entry", record.FilePath)
	}
	switch noteType {
	case knowledge.NoteTopic:
		if record.Topic == nil || record.Topic.FilePath != record.FilePath || topicResolverRevision(*record.Topic) != record.ResolverRevision {
			return fmt.Errorf("invalid topic catalog record %q", record.FilePath)
		}
	case knowledge.NoteProject:
		if record.Project == nil || record.Project.FilePath != record.FilePath || projectResolverRevision(*record.Project) != record.ResolverRevision {
			return fmt.Errorf("invalid project catalog record %q", record.FilePath)
		}
	case knowledge.NoteInbox:
		if record.Inbox == nil || record.Inbox.FilePath != record.FilePath || hashRevision("inbox", record.FilePath, record.Inbox.Title) != record.ResolverRevision {
			return fmt.Errorf("invalid inbox catalog record %q", record.FilePath)
		}
	}
	return nil
}

func contentRevision(contents []byte) string {
	digest := sha256.Sum256(contents)
	return "sha256:" + hex.EncodeToString(digest[:])
}

// ContentRevision returns the revision format shared by readers, writers and
// Pipeline compatibility code.
func ContentRevision(contents []byte) string {
	return contentRevision(contents)
}

func topicResolverRevision(entry TopicCatalogEntry) string {
	parts := []string{"topic", entry.FilePath, entry.TopicTitle}
	for _, category := range entry.Categories {
		parts = append(parts, "h2", category.Title)
		for _, unit := range category.Units {
			parts = append(parts, "h3", unit.ID, unit.Title)
		}
	}
	return hashRevision(parts...)
}

func projectResolverRevision(entry ProjectCatalogEntry) string {
	parts := []string{"project", entry.FilePath, entry.ID, entry.ProjectTitle}
	for _, unit := range entry.Units {
		parts = append(parts, "h3", unit.Title)
	}
	return hashRevision(parts...)
}

func hashRevision(parts ...string) string {
	digest := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return "sha256:" + hex.EncodeToString(digest[:])
}
