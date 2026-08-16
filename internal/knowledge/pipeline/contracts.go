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
