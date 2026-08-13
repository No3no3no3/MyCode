package pipeline

import (
	"fmt"
	"strings"
)

type DestinationType string

const (
	DestinationTopic   DestinationType = "topic"
	DestinationProject DestinationType = "project"
	DestinationInbox   DestinationType = "inbox"
)

// Destination identifies the knowledge container selected for a fragment.
type Destination struct {
	Type DestinationType `json:"type"`
	Name string          `json:"name"`
}

func (d Destination) Validate() error {
	switch d.Type {
	case DestinationTopic, DestinationProject, DestinationInbox:
	default:
		return fmt.Errorf("unsupported destination type %q", d.Type)
	}
	if strings.TrimSpace(d.Name) == "" {
		return fmt.Errorf("destination name is required")
	}
	if strings.TrimSpace(d.Name) != d.Name || strings.ContainsAny(d.Name, "\r\n") {
		return fmt.Errorf("destination name must be a trimmed single line")
	}
	return nil
}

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

func validateItems(name string, items []string) error {
	for index, item := range items {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("%s[%d] must not be empty", name, index)
		}
	}
	return nil
}
