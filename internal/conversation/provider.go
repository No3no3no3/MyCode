package conversation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrNoMessagesInWindow = errors.New("conversation has no supported messages in the requested time window")

// TimeWindow is a half-open interval: [Start, End).
type TimeWindow struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

func (w TimeWindow) Validate() error {
	if w.Start.IsZero() {
		return fmt.Errorf("time window start is required")
	}
	if w.End.IsZero() {
		return fmt.Errorf("time window end is required")
	}
	if !w.Start.Before(w.End) {
		return fmt.Errorf("time window start must be before end")
	}
	return nil
}

func (w TimeWindow) Contains(value time.Time) bool {
	return !value.Before(w.Start) && value.Before(w.End)
}

// Overlaps reports whether [start, end) intersects the window. A zero end is
// treated as a point at start.
func (w TimeWindow) Overlaps(start, end time.Time) bool {
	if start.IsZero() {
		return false
	}
	if end.IsZero() {
		end = start
	}
	if end.Before(start) {
		return false
	}
	if end.Equal(start) {
		return w.Contains(start)
	}
	return start.Before(w.End) && end.After(w.Start)
}

type ConversationScope struct {
	Window TimeWindow `json:"window"`
}

func (s ConversationScope) Validate() error {
	return s.Window.Validate()
}

type ConversationRef struct {
	Source       ConversationSource `json:"source"`
	ID           string             `json:"id"`
	Title        string             `json:"title"`
	CreatedAt    time.Time          `json:"created_at,omitempty"`
	UpdatedAt    time.Time          `json:"updated_at"`
	WorkspaceDir string             `json:"workspace_dir,omitempty"`
}

func (r ConversationRef) Validate() error {
	if err := validateConversationSource(r.Source); err != nil {
		return err
	}
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("conversation reference id is required")
	}
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("conversation reference title is required")
	}
	if r.UpdatedAt.IsZero() {
		return fmt.Errorf("conversation reference updated_at is required")
	}
	return nil
}

func (r ConversationRef) Key() ConversationKey {
	return ConversationKey{Source: r.Source, ID: r.ID}
}

// ConversationKey is the smallest stable reference needed to select one
// conversation across multiple providers.
type ConversationKey struct {
	Source ConversationSource `json:"source"`
	ID     string             `json:"id"`
}

func (k ConversationKey) Validate() error {
	if err := validateConversationSource(k.Source); err != nil {
		return err
	}
	return validateProviderID("conversation id", k.ID)
}

type ConversationQuery struct {
	Sources []ConversationSource `json:"sources"`
	Window  TimeWindow           `json:"window"`
}

func (q ConversationQuery) Validate() error {
	if err := q.Window.Validate(); err != nil {
		return err
	}
	if len(q.Sources) == 0 {
		return fmt.Errorf("conversation sources are required")
	}
	seen := make(map[ConversationSource]struct{}, len(q.Sources))
	for index, source := range q.Sources {
		if err := validateConversationSource(source); err != nil {
			return fmt.Errorf("sources[%d]: %w", index, err)
		}
		if _, duplicate := seen[source]; duplicate {
			return fmt.Errorf("sources[%d] duplicates source %q", index, source)
		}
		seen[source] = struct{}{}
	}
	return nil
}

type ConversationSelection struct {
	Conversations []ConversationKey `json:"conversations"`
	Window        TimeWindow        `json:"window"`
}

func (s ConversationSelection) Validate() error {
	if err := s.Window.Validate(); err != nil {
		return err
	}
	if len(s.Conversations) == 0 {
		return fmt.Errorf("selected conversations are required")
	}
	seen := make(map[string]struct{}, len(s.Conversations))
	for index, key := range s.Conversations {
		if err := key.Validate(); err != nil {
			return fmt.Errorf("conversations[%d]: %w", index, err)
		}
		identity := string(key.Source) + ":" + key.ID
		if _, duplicate := seen[identity]; duplicate {
			return fmt.Errorf("conversations[%d] duplicates %q", index, identity)
		}
		seen[identity] = struct{}{}
	}
	return nil
}

type ConversationProvider interface {
	Source() ConversationSource
	List(context.Context, ConversationScope) ([]ConversationRef, error)
	Read(context.Context, ConversationRef, ConversationScope) (UnifiedConversation, error)
}

// ProviderPageRequest is the source-neutral paging contract. PageToken is
// opaque to callers and is interpreted only by the selected provider.
type ProviderPageRequest struct {
	PageToken string
	Limit     int
}

func (r ProviderPageRequest) Validate() error {
	if r.Limit <= 0 {
		return fmt.Errorf("message page limit must be positive")
	}
	return nil
}

type ProviderConversationPage struct {
	Messages      []ConversationMessage
	NextPageToken string
}

// PaginatedConversationProvider reads a bounded source page without first
// materializing the complete conversation.
type PaginatedConversationProvider interface {
	ReadPage(context.Context, ConversationRef, ConversationScope, ProviderPageRequest) (ProviderConversationPage, error)
}
