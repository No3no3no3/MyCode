package pipeline

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type LoadedUnit struct {
	Ref          ExistingUnitRef
	BodyMarkdown string
}

type LoadedProject struct {
	Ref   ExistingProjectRef
	State ProjectState
}

type loadedCatalogFile struct {
	record  catalogFileRecord
	parsed  parsedCatalogNote
	content []byte
}

// KnowledgeLoader strongly validates only notes selected by a Resolver. A
// content-only change supplies fresh prose without invalidating the binding;
// a resolver-projection change asks the pipeline to resolve affected fragments
// again against the refreshed lightweight catalog.
type KnowledgeLoader struct {
	index *KnowledgeIndex
	files map[string]loadedCatalogFile
}

func NewKnowledgeLoader(index *KnowledgeIndex) (*KnowledgeLoader, error) {
	if index == nil {
		return nil, fmt.Errorf("knowledge index is required")
	}
	return &KnowledgeLoader{index: index, files: make(map[string]loadedCatalogFile)}, nil
}

func (l *KnowledgeLoader) LoadUnit(ref ExistingUnitRef) (LoadedUnit, bool, error) {
	loaded, missing, resolverChanged, err := l.loadFile(ref.FilePath)
	if err != nil || missing || resolverChanged {
		return LoadedUnit{}, resolverChanged || missing, err
	}
	if loaded.record.Topic == nil {
		return LoadedUnit{}, false, fmt.Errorf("catalog file %q is not a topic", ref.FilePath)
	}
	for _, category := range loaded.record.Topic.Categories {
		for _, unit := range category.Units {
			if unit.ID != ref.ID {
				continue
			}
			latest := ExistingUnitRef{
				ID: unit.ID, FilePath: ref.FilePath, TopicTitle: loaded.record.Topic.TopicTitle, Category: category.Title, UnitTitle: unit.Title,
				ContentRevision: loaded.record.ContentRevision, ResolverRevision: loaded.record.ResolverRevision,
			}
			return LoadedUnit{Ref: latest, BodyMarkdown: loaded.parsed.unitBodies[unit.ID]}, false, nil
		}
	}
	return LoadedUnit{}, true, nil
}

func (l *KnowledgeLoader) LoadProject(ref ExistingProjectRef) (LoadedProject, bool, error) {
	loaded, missing, resolverChanged, err := l.loadFile(ref.FilePath)
	if err != nil || missing || resolverChanged {
		return LoadedProject{}, resolverChanged || missing, err
	}
	if loaded.record.Project == nil {
		return LoadedProject{}, false, fmt.Errorf("catalog file %q is not a project", ref.FilePath)
	}
	state, err := parseProjectStateMarkdown(string(loaded.content), loaded.parsed)
	if err != nil {
		return LoadedProject{}, false, fmt.Errorf("parse project state %q: %w", ref.FilePath, err)
	}
	latest := ExistingProjectRef{
		ID: loaded.record.Project.ID, FilePath: ref.FilePath, ProjectTitle: loaded.record.Project.ProjectTitle,
		ContentRevision: loaded.record.ContentRevision, ResolverRevision: loaded.record.ResolverRevision,
	}
	return LoadedProject{Ref: latest, State: state}, false, nil
}

func (l *KnowledgeLoader) loadFile(filePath string) (loadedCatalogFile, bool, bool, error) {
	if loaded, exists := l.files[filePath]; exists {
		return loaded, false, false, nil
	}
	target := filepath.Join(l.index.root, filepath.FromSlash(filePath))
	initial, statErr := os.Stat(target)
	if errors.Is(statErr, os.ErrNotExist) {
		if err := l.index.removeRecord(filePath); err != nil {
			return loadedCatalogFile{}, true, true, fmt.Errorf("remove stale catalog entry %q: %w", filePath, err)
		}
		return loadedCatalogFile{}, true, true, nil
	}
	if statErr != nil {
		return loadedCatalogFile{}, false, false, fmt.Errorf("stat selected knowledge file %q: %w", filePath, statErr)
	}
	contents, info, err := readCatalogFileSnapshot(target, initial)
	if errors.Is(err, os.ErrNotExist) {
		if err := l.index.removeRecord(filePath); err != nil {
			return loadedCatalogFile{}, true, true, fmt.Errorf("remove stale catalog entry %q: %w", filePath, err)
		}
		return loadedCatalogFile{}, true, true, nil
	}
	if err != nil {
		return loadedCatalogFile{}, false, false, fmt.Errorf("read selected knowledge file %q: %w", filePath, err)
	}
	record, err := buildCatalogFileRecordFromContents(filePath, contents, info)
	if err != nil {
		return loadedCatalogFile{}, false, false, err
	}
	parsed, err := parseCatalogMarkdown(filePath, string(contents))
	if err != nil {
		return loadedCatalogFile{}, false, false, fmt.Errorf("parse selected knowledge file %q: %w", filePath, err)
	}
	previous, existed := l.index.files[filePath]
	resolverChanged := !existed || previous.ResolverRevision != record.ResolverRevision
	if !existed || previous.ContentRevision != record.ContentRevision || previous.Size != record.Size || previous.ModTimeUnixNano != record.ModTimeUnixNano {
		if err := l.index.replaceRecord(record); err != nil {
			return loadedCatalogFile{}, false, resolverChanged, fmt.Errorf("refresh selected catalog entry %q: %w", filePath, err)
		}
	}
	loaded := loadedCatalogFile{record: record, parsed: parsed, content: contents}
	l.files[filePath] = loaded
	return loaded, false, resolverChanged, nil
}
