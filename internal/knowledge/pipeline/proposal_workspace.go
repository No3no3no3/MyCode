package pipeline

import (
	"errors"
	"sync"
)

var ErrNoPendingProposal = errors.New("no pending knowledge proposal")

// ProposalWorkspace holds one short-lived proposal for the currently running
// MyCode session. It is intentionally not persisted in V1.
type ProposalWorkspace struct {
	mu      sync.RWMutex
	pending *KnowledgeProposal
}

func (w *ProposalWorkspace) Save(proposal KnowledgeProposal) {
	if w == nil {
		return
	}
	copy := cloneKnowledgeProposal(proposal)
	w.mu.Lock()
	w.pending = &copy
	w.mu.Unlock()
}

func (w *ProposalWorkspace) Pending() (KnowledgeProposal, error) {
	if w == nil {
		return KnowledgeProposal{}, ErrNoPendingProposal
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.pending == nil {
		return KnowledgeProposal{}, ErrNoPendingProposal
	}
	return cloneKnowledgeProposal(*w.pending), nil
}

func (w *ProposalWorkspace) Clear() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.pending = nil
	w.mu.Unlock()
}

func cloneKnowledgeProposal(proposal KnowledgeProposal) KnowledgeProposal {
	copy := KnowledgeProposal{ChangeSets: make([]MarkdownChangeSet, len(proposal.ChangeSets))}
	for setIndex, set := range proposal.ChangeSets {
		copy.ChangeSets[setIndex] = set
		copy.ChangeSets[setIndex].Changes = make([]MarkdownChange, len(set.Changes))
		for changeIndex, change := range set.Changes {
			copy.ChangeSets[setIndex].Changes[changeIndex] = change
			if change.ProjectState != nil {
				state := cloneProjectState(*change.ProjectState)
				copy.ChangeSets[setIndex].Changes[changeIndex].ProjectState = &state
			}
		}
	}
	return copy
}
