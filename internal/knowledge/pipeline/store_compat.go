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

type MarkdownChangeKind = knowledgeStore.MarkdownChangeKind

const (
	ChangeTopicUnit    = knowledgeStore.ChangeTopicUnit
	ChangeInboxUnit    = knowledgeStore.ChangeInboxUnit
	ChangeProjectState = knowledgeStore.ChangeProjectState
)

var ErrMarkdownRevisionConflict = knowledgeStore.ErrMarkdownRevisionConflict

type MarkdownChangeSet = knowledgeStore.MarkdownChangeSet
type MarkdownChange = knowledgeStore.MarkdownChange
