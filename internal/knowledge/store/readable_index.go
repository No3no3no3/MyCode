package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RebuildKnowledgeIndex writes the human-readable index.md derived from the
// current catalog.
func RebuildKnowledgeIndex(root string, catalog KnowledgeCatalog) error {
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("knowledge root is required")
	}
	var output strings.Builder
	output.WriteString("# 知识库索引\n\n## Topics\n")
	topics := append([]TopicCatalogEntry(nil), catalog.Topics...)
	sort.Slice(topics, func(i, j int) bool { return topics[i].TopicTitle < topics[j].TopicTitle })
	for _, topic := range topics {
		output.WriteString("\n- [" + topic.TopicTitle + "](" + topic.FilePath + ")\n")
	}
	output.WriteString("\n## Projects\n")
	projects := append([]ProjectCatalogEntry(nil), catalog.Projects...)
	sort.Slice(projects, func(i, j int) bool { return projects[i].ProjectTitle < projects[j].ProjectTitle })
	for _, project := range projects {
		output.WriteString("\n- [" + project.ProjectTitle + "](" + project.FilePath + ")\n")
	}
	output.WriteString("\n## Inbox\n")
	inbox := append([]InboxCatalogEntry(nil), catalog.Inbox...)
	sort.Slice(inbox, func(i, j int) bool { return inbox[i].Title < inbox[j].Title })
	for _, item := range inbox {
		output.WriteString("\n- [" + item.Title + "](" + item.FilePath + ")\n")
	}

	if err := os.MkdirAll(filepath.Clean(root), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Clean(root), ".mycode-index-*.md")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.WriteString(strings.TrimRight(output.String(), "\n") + "\n"); err != nil {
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
	return os.Rename(temporaryPath, filepath.Join(filepath.Clean(root), "index.md"))
}
