package store

import (
	"fmt"
	"strings"
)

type DecisionStatus string

const (
	DecisionActive     DecisionStatus = "active"
	DecisionSuperseded DecisionStatus = "superseded"
	DecisionRejected   DecisionStatus = "rejected"
	DecisionRevoked    DecisionStatus = "revoked"
)

type Decision struct {
	Content string         `json:"content"`
	Reason  string         `json:"reason,omitempty"`
	Status  DecisionStatus `json:"status"`
}

func (d Decision) Validate() error {
	if strings.TrimSpace(d.Content) == "" {
		return fmt.Errorf("decision content is required")
	}
	if d.Reason != "" && strings.TrimSpace(d.Reason) == "" {
		return fmt.Errorf("decision reason must not be blank")
	}
	switch d.Status {
	case DecisionActive, DecisionSuperseded, DecisionRejected, DecisionRevoked:
	default:
		return fmt.Errorf("unsupported decision status %q", d.Status)
	}
	return nil
}

type TaskStatus string

const (
	TaskTodo       TaskStatus = "todo"
	TaskInProgress TaskStatus = "in_progress"
	TaskCompleted  TaskStatus = "completed"
	TaskCancelled  TaskStatus = "cancelled"
)

type Task struct {
	Content string     `json:"content"`
	Status  TaskStatus `json:"status"`
}

func (t Task) Validate() error {
	if strings.TrimSpace(t.Content) == "" {
		return fmt.Errorf("task content is required")
	}
	switch t.Status {
	case TaskTodo, TaskInProgress, TaskCompleted, TaskCancelled:
	default:
		return fmt.Errorf("unsupported task status %q", t.Status)
	}
	return nil
}

type ProjectKnowledge struct {
	UnitTitle    string `json:"unit_title"`
	BodyMarkdown string `json:"body_markdown"`
}

type ProjectProgress struct {
	Content string `json:"content"`
}

type ProjectState struct {
	Overview    string             `json:"overview"`  //项目概述
	Knowledge   []ProjectKnowledge `json:"knowledge"` //核心知识
	Decisions   []Decision         `json:"decisions"` // 已决定方案
	Tasks       []Task             `json:"tasks"`     // 下一步
	Progress    []ProjectProgress  `json:"progress"`  //当前进度
	Questions   []string           `json:"questions"` //待解决问题
	UsedItemIDs []string           `json:"used_item_ids"`
}

func emptyProjectState() ProjectState {
	return ProjectState{
		Knowledge:   []ProjectKnowledge{},
		Decisions:   []Decision{},
		Tasks:       []Task{},
		Progress:    []ProjectProgress{},
		Questions:   []string{},
		UsedItemIDs: []string{},
	}
}

func validateUnitTitle(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("unit title is required")
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("unit title must not contain surrounding whitespace")
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("unit title must be a single line")
	}
	return nil
}

type KnowledgeCatalog struct {
	Topics   []TopicCatalogEntry   `json:"topics"`
	Projects []ProjectCatalogEntry `json:"projects"`
	Inbox    []InboxCatalogEntry   `json:"inbox"`
}

type TopicCatalogEntry struct {
	FilePath         string          `json:"file_path"`
	TopicTitle       string          `json:"topic_title"`
	Categories       []CategoryEntry `json:"categories"`
	ContentRevision  string          `json:"-"`
	ResolverRevision string          `json:"-"`
}

type CategoryEntry struct {
	Title string      `json:"title"`
	Units []UnitEntry `json:"units"`
}

type UnitEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type ProjectCatalogEntry struct {
	ID               string      `json:"id"`
	FilePath         string      `json:"file_path"`
	ProjectTitle     string      `json:"project_title"`
	Units            []UnitEntry `json:"units"`
	ContentRevision  string      `json:"-"`
	ResolverRevision string      `json:"-"`
}

type InboxCatalogEntry struct {
	FilePath        string `json:"file_path"`
	Title           string `json:"title"`
	ContentRevision string `json:"-"`
}

type ExistingUnitRef struct {
	ID               string `json:"id"`
	FilePath         string `json:"file_path"`
	TopicTitle       string `json:"topic_title"`
	Category         string `json:"category"`
	UnitTitle        string `json:"unit_title"`
	ContentRevision  string `json:"content_revision"`
	ResolverRevision string `json:"resolver_revision"`
}

type ExistingProjectRef struct {
	ID               string `json:"id"`
	FilePath         string `json:"file_path"`
	ProjectTitle     string `json:"project_title"`
	ContentRevision  string `json:"content_revision"`
	ResolverRevision string `json:"resolver_revision"`
}
