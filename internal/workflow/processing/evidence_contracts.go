package processing

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
)

const noteContentHashPrefix = "sha256:"

// EvidenceRef points to provider-owned source evidence. Quote is concise
// grounding text, not a copy of the complete user-assistant exchange.
type EvidenceRef struct {
	Message SourceMessageRef `json:"message"`
	Quote   string           `json:"quote"`
}

func (r EvidenceRef) Validate() error {
	if err := r.Message.Validate(); err != nil {
		return fmt.Errorf("message: %w", err)
	}
	if strings.TrimSpace(r.Quote) == "" {
		return fmt.Errorf("evidence quote is required")
	}
	return nil
}

// UnitFragment is the concise result extracted from one conversation window
// for one semantic Unit. FragmentID is assigned by processing code after model
// output validation; it is never trusted as a model-generated identity.
type UnitFragment struct {
	FragmentID  string      `json:"fragment_id"`
	Destination Destination `json:"destination"`
	UnitTitle   string      `json:"unit_title"`
	Summary     string      `json:"summary"`

	Knowledge []string      `json:"knowledge"`
	Decisions []Decision    `json:"decisions"`
	Tasks     []Task        `json:"tasks"`
	Progress  []string      `json:"progress"`
	Questions []string      `json:"questions"`
	Evidence  []EvidenceRef `json:"evidence"`
}

func (f UnitFragment) Validate() error {
	if strings.TrimSpace(f.FragmentID) == "" {
		return fmt.Errorf("fragment id is required")
	}
	if err := f.Destination.Validate(); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	if strings.TrimSpace(f.UnitTitle) == "" {
		return fmt.Errorf("unit title is required")
	}
	if strings.TrimSpace(f.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	groups := []struct {
		name  string
		items []string
	}{
		{"knowledge", f.Knowledge},
		{"progress", f.Progress},
		{"questions", f.Questions},
	}
	total := len(f.Decisions) + len(f.Tasks)
	for _, group := range groups {
		if err := validateItems(group.name, group.items); err != nil {
			return err
		}
		total += len(group.items)
	}
	for index, decision := range f.Decisions {
		if err := decision.Validate(); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, task := range f.Tasks {
		if err := task.Validate(); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	if total == 0 {
		return fmt.Errorf("fragment must contain at least one extracted item")
	}
	if len(f.Evidence) == 0 {
		return fmt.Errorf("fragment evidence is required")
	}
	seen := make(map[string]struct{}, len(f.Evidence))
	var source ConversationSource
	var conversationID string
	for index, evidence := range f.Evidence {
		if err := evidence.Validate(); err != nil {
			return fmt.Errorf("evidence[%d]: %w", index, err)
		}
		if index == 0 {
			source = evidence.Message.Source
			conversationID = evidence.Message.ConversationID
		} else if evidence.Message.Source != source || evidence.Message.ConversationID != conversationID {
			return fmt.Errorf("evidence[%d] belongs to a different source conversation", index)
		}
		key := evidence.Message.Key() + "\x00" + evidence.Quote
		if _, exists := seen[key]; exists {
			return fmt.Errorf("evidence[%d] is duplicated", index)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// FragmentStoreRecord links a persisted fragment to the receipt containing
// its stage versions. Versions are intentionally not duplicated on each
// fragment.
type FragmentStoreRecord struct {
	ProcessingKey string       `json:"processing_key"`
	Fragment      UnitFragment `json:"fragment"`
}

func (r FragmentStoreRecord) Validate() error {
	if strings.TrimSpace(r.ProcessingKey) == "" {
		return fmt.Errorf("processing key is required")
	}
	return r.Fragment.Validate()
}

// EvidenceNoteIndexEntry is the rebuildable index metadata for one Evidence
// Unit Note. Fragment count and timestamps are derived and are not persisted
// in this contract.
type EvidenceNoteIndexEntry struct {
	NoteID      string      `json:"note_id"`
	FilePath    string      `json:"file_path"`
	Destination Destination `json:"destination"`
	UnitTitle   string      `json:"unit_title"`
	ContentHash string      `json:"content_hash"`
}

func (e EvidenceNoteIndexEntry) Validate() error {
	if strings.TrimSpace(e.NoteID) == "" {
		return fmt.Errorf("note id is required")
	}
	if err := validateEvidenceNotePath(e.FilePath); err != nil {
		return err
	}
	if err := e.Destination.Validate(); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	if strings.TrimSpace(e.UnitTitle) == "" {
		return fmt.Errorf("unit title is required")
	}
	if !validNoteContentHash(e.ContentHash) {
		return fmt.Errorf("content hash must use sha256:<64 lowercase hex characters>")
	}
	return nil
}

func ComputeNoteContentHash(content []byte) string {
	sum := sha256.Sum256(content)
	return noteContentHashPrefix + hex.EncodeToString(sum[:])
}

func validNoteContentHash(value string) bool {
	if !strings.HasPrefix(value, noteContentHashPrefix) {
		return false
	}
	digest := strings.TrimPrefix(value, noteContentHashPrefix)
	if len(digest) != sha256.Size*2 || strings.ToLower(digest) != digest {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func validateEvidenceNotePath(value string) error {
	if value == "" || strings.TrimSpace(value) != value {
		return fmt.Errorf("evidence note file path is required and must not contain surrounding whitespace")
	}
	if strings.Contains(value, "\\") || strings.HasPrefix(value, "/") {
		return fmt.Errorf("evidence note file path must be a slash-separated relative path")
	}
	cleaned := path.Clean(value)
	if cleaned != value || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("evidence note file path is not clean or escapes its root")
	}
	if path.Ext(cleaned) != ".md" {
		return fmt.Errorf("evidence note file path must end in .md")
	}
	return nil
}
