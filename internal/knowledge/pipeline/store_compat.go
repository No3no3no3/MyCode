package pipeline

import knowledgeStore "mycode/internal/knowledge/store"

type DecisionStatus = knowledgeStore.DecisionStatus

const (
	DecisionActive     = knowledgeStore.DecisionActive
	DecisionSuperseded = knowledgeStore.DecisionSuperseded
	DecisionRejected   = knowledgeStore.DecisionRejected
	DecisionRevoked    = knowledgeStore.DecisionRevoked
)

type Decision = knowledgeStore.Decision
type TaskStatus = knowledgeStore.TaskStatus

const (
	TaskTodo       = knowledgeStore.TaskTodo
	TaskInProgress = knowledgeStore.TaskInProgress
	TaskCompleted  = knowledgeStore.TaskCompleted
	TaskCancelled  = knowledgeStore.TaskCancelled
)

type Task = knowledgeStore.Task
type ProjectKnowledge = knowledgeStore.ProjectKnowledge
type ProjectProgress = knowledgeStore.ProjectProgress
type ProjectState = knowledgeStore.ProjectState

type KnowledgeCatalog = knowledgeStore.KnowledgeCatalog
type TopicCatalogEntry = knowledgeStore.TopicCatalogEntry
type CategoryEntry = knowledgeStore.CategoryEntry
type UnitEntry = knowledgeStore.UnitEntry
type ProjectCatalogEntry = knowledgeStore.ProjectCatalogEntry
type InboxCatalogEntry = knowledgeStore.InboxCatalogEntry
type ExistingUnitRef = knowledgeStore.ExistingUnitRef
type ExistingProjectRef = knowledgeStore.ExistingProjectRef

type KnowledgeIndex = knowledgeStore.KnowledgeIndex
type KnowledgeLoader = knowledgeStore.KnowledgeLoader
type LoadedUnit = knowledgeStore.LoadedUnit
type LoadedProject = knowledgeStore.LoadedProject

func ScanKnowledgeCatalog(root string) (KnowledgeCatalog, error) {
	return knowledgeStore.ScanKnowledgeCatalog(root)
}

func OpenKnowledgeIndex(root string) (*KnowledgeIndex, error) {
	return knowledgeStore.OpenKnowledgeIndex(root)
}

func NewKnowledgeLoader(index *KnowledgeIndex) (*KnowledgeLoader, error) {
	return knowledgeStore.NewKnowledgeLoader(index)
}

func RebuildKnowledgeIndex(root string, catalog KnowledgeCatalog) error {
	return knowledgeStore.RebuildKnowledgeIndex(root, catalog)
}

type MarkdownChangeKind = knowledgeStore.MarkdownChangeKind

const (
	ChangeTopicUnit       = knowledgeStore.ChangeTopicUnit
	ChangeInboxUnit       = knowledgeStore.ChangeInboxUnit
	ChangeProjectState    = knowledgeStore.ChangeProjectState
	MarkdownWriterVersion = knowledgeStore.MarkdownWriterVersion
)

var ErrMarkdownRevisionConflict = knowledgeStore.ErrMarkdownRevisionConflict

type MarkdownChangeSet = knowledgeStore.MarkdownChangeSet
type MarkdownChange = knowledgeStore.MarkdownChange
type MarkdownWriter = knowledgeStore.MarkdownWriter

func NewMarkdownWriter(root string) (*MarkdownWriter, error) {
	return knowledgeStore.NewMarkdownWriter(root)
}

func contentRevision(contents []byte) string {
	return knowledgeStore.ContentRevision(contents)
}
