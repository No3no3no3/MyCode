package conversation

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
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
	Window     TimeWindow `json:"window"`
	ProjectDir string     `json:"project_dir,omitempty"` // 预留 ： 读取指定项目下的能力
}

func (s ConversationScope) Validate() error {
	if err := s.Window.Validate(); err != nil {
		return err
	}
	if s.ProjectDir == "" {
		return nil
	}
	if strings.TrimSpace(s.ProjectDir) == "" {
		return fmt.Errorf("project directory must not be blank")
	}
	if !filepath.IsAbs(s.ProjectDir) {
		return fmt.Errorf("project directory must be absolute")
	}
	return nil
}

type ConversationRef struct {
	Source    ConversationSource `json:"source"`
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	CreatedAt time.Time          `json:"created_at,omitempty"`
	UpdatedAt time.Time          `json:"updated_at"`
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

type ConversationProvider interface {
	Source() ConversationSource
	List(context.Context, ConversationScope) ([]ConversationRef, error)
	Read(context.Context, ConversationRef, ConversationScope) (UnifiedConversation, error)
}
