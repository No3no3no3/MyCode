package processing

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestDirectoryEvidenceNoteStorePersistsMarkdownAndRebuildableIndexData(t *testing.T) {
	store, err := NewDirectoryEvidenceNoteStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	group := singleFragmentGroup(t)
	entry, err := newEvidenceUnitNoteIdentity(group)
	if err != nil {
		t.Fatal(err)
	}
	content := semanticRecordContent{
		Summary: "讨论 MySQL 索引。", Knowledge: []string{"联合索引遵循最左前缀。"},
		Decisions: []Decision{}, Tasks: []Task{}, Progress: []string{}, Questions: []string{},
	}
	markdown, err := renderEvidenceUnitNote(entry, content, []string{group.Fragments[0].FragmentID})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := store.Put(context.Background(), EvidenceUnitNote{
		Entry: entry, Markdown: markdown, FragmentIDs: []string{group.Fragments[0].FragmentID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := persisted.Validate(); err != nil {
		t.Fatal(err)
	}
	found, ok, err := store.Find(context.Background(), group.Destination, group.UnitTitle)
	if err != nil || !ok {
		t.Fatalf("find note: ok=%v err=%v", ok, err)
	}
	if found.Entry.ContentHash != ComputeNoteContentHash([]byte(found.Markdown)) || len(found.FragmentIDs) != 1 {
		t.Fatalf("unexpected persisted note: %#v", found)
	}
	if _, err := os.Stat(filepath.Join(store.root, "index.json")); err != nil {
		t.Fatalf("index was not persisted: %v", err)
	}
}

func TestEvidenceNoteUpdaterUpdatesOncePerNewFragmentAndSkipsProcessedGroup(t *testing.T) {
	store, _ := NewDirectoryEvidenceNoteStore(t.TempDir())
	firstContent := semanticRecordContent{
		Summary: "MySQL 索引。", Knowledge: []string{"联合索引遵循最左前缀。"},
		Decisions: []Decision{}, Tasks: []Task{}, Progress: []string{}, Questions: []string{},
	}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, firstContent)}}
	updater, err := NewEvidenceNoteUpdater(store, generator)
	if err != nil {
		t.Fatal(err)
	}
	group := singleFragmentGroup(t)
	first, err := updater.Update(context.Background(), group)
	if err != nil {
		t.Fatal(err)
	}
	second, err := updater.Update(context.Background(), group)
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 1 {
		t.Fatalf("processed fragment should skip the model, got %d calls", len(generator.requests))
	}
	if first.Entry.ContentHash != second.Entry.ContentHash || !strings.Contains(first.Markdown, "mycode:fragment=fragment-1") {
		t.Fatalf("unexpected idempotent update: first=%#v second=%#v", first, second)
	}
}

func TestRecordSynthesizerProducesPlannerReadyRecord(t *testing.T) {
	group := singleFragmentGroup(t)
	entry, err := newEvidenceUnitNoteIdentity(group)
	if err != nil {
		t.Fatal(err)
	}
	evidenceContent := semanticRecordContent{
		Summary: "MySQL 索引。", Knowledge: []string{"联合索引遵循最左前缀。"},
		Decisions: []Decision{}, Tasks: []Task{}, Progress: []string{}, Questions: []string{},
	}
	markdown, err := renderEvidenceUnitNote(entry, evidenceContent, []string{"fragment-1"})
	if err != nil {
		t.Fatal(err)
	}
	entry.ContentHash = ComputeNoteContentHash([]byte(markdown))
	note := EvidenceUnitNote{Entry: entry, Markdown: markdown, FragmentIDs: []string{"fragment-1"}}
	output := semanticRecordContent{
		Summary: "整理 MySQL 索引的关键规则。", Knowledge: []string{"联合索引遵循最左前缀。"},
		Decisions: []Decision{}, Tasks: []Task{}, Progress: []string{}, Questions: []string{},
	}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	synthesizer, err := NewRecordSynthesizer(generator)
	if err != nil {
		t.Fatal(err)
	}
	record, err := synthesizer.Synthesize(context.Background(), note, []EvidenceUnitNote{note})
	if err != nil {
		t.Fatal(err)
	}
	if record.Destination.Name != "MySQL" || record.UnitTitle != "索引" || len(record.Knowledge) != 1 {
		t.Fatalf("unexpected record: %#v", record)
	}
	if len(generator.requests) != 1 {
		t.Fatalf("duplicate related note should be removed, got %d calls", len(generator.requests))
	}
}

func singleFragmentGroup(t *testing.T) UnitGroup {
	t.Helper()
	groups, err := GroupUnitFragments([]UnitFragment{
		testUnitFragment("fragment-1", "MySQL", "索引", "联合索引遵循最左前缀。", "message-1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return groups[0]
}
