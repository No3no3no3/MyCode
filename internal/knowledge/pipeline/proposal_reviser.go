package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mycode/internal/core/message"
	knowledgeStore "mycode/internal/knowledge/store"
)

type ProposalReviser struct {
	generator message.StructuredGenerator
}

type proposalTextReplacement struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

type proposalRevisionOutput struct {
	Replacements []proposalTextReplacement `json:"replacements"`
}

func NewProposalReviser(generator message.StructuredGenerator) (*ProposalReviser, error) {
	if generator == nil {
		return nil, errors.New("proposal reviser generator is required")
	}
	return &ProposalReviser{generator: generator}, nil
}

const proposalReviserPrompt = `你负责根据用户的明确反馈修改一份尚未提交的 Knowledge Proposal。

只返回对现有可编辑文本字段的精确替换：
- find 必须是 Proposal 当前存在的完整文本或能唯一定位的一段文本；
- replace 是用户要求的新文本；
- 不修改 file_path、base_revision、kind、document_title、category 或 unit_title；
- 不补充用户没有要求的内容；
- 每个 find 必须只匹配 Proposal 中一个位置。

只返回符合 Schema 的 JSON。`

func (r *ProposalReviser) Revise(ctx context.Context, proposal KnowledgeProposal, instruction string) (KnowledgeProposal, error) {
	if r == nil || r.generator == nil {
		return KnowledgeProposal{}, fmt.Errorf("proposal reviser is required")
	}
	if len(proposal.ChangeSets) == 0 {
		return KnowledgeProposal{}, fmt.Errorf("knowledge proposal has no changes")
	}
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return KnowledgeProposal{}, fmt.Errorf("revision instruction is required")
	}
	payload, err := json.Marshal(struct {
		Proposal    KnowledgeProposal `json:"proposal"`
		Instruction string            `json:"instruction"`
	}{Proposal: proposal, Instruction: instruction})
	if err != nil {
		return KnowledgeProposal{}, fmt.Errorf("proposal revision input: %w", err)
	}
	response, err := r.generator.GenerateStructured(ctx, message.StructuredRequest{
		Messages: []message.Message{message.SystemMessage(proposalReviserPrompt), message.UserMessage(string(payload))},
		Schema:   proposalRevisionSchema(),
	})
	if err != nil {
		return KnowledgeProposal{}, fmt.Errorf("proposal revision generation: %w", err)
	}
	if response.Status != message.StructuredOutputCompleted {
		return KnowledgeProposal{}, fmt.Errorf("proposal revision returned status %q", response.Status)
	}
	var output proposalRevisionOutput
	if err := decodeStrictJSON(response.JSON, &output); err != nil {
		return KnowledgeProposal{}, fmt.Errorf("decode proposal revision: %w", err)
	}
	if len(output.Replacements) == 0 {
		return KnowledgeProposal{}, fmt.Errorf("proposal revision has no replacements")
	}

	revised := cloneKnowledgeProposal(proposal)
	for index, replacement := range output.Replacements {
		if replacement.Find == "" {
			return KnowledgeProposal{}, fmt.Errorf("replacements[%d].find is required", index)
		}
		if replacement.Find == replacement.Replace {
			return KnowledgeProposal{}, fmt.Errorf("replacements[%d] does not change the proposal", index)
		}
		matches := replaceProposalText(&revised, replacement.Find, replacement.Replace)
		if matches != 1 {
			return KnowledgeProposal{}, fmt.Errorf("replacements[%d].find matched %d locations, want exactly 1", index, matches)
		}
	}
	if err := validateRevisedProposal(revised); err != nil {
		return KnowledgeProposal{}, fmt.Errorf("validate revised proposal: %w", err)
	}
	return revised, nil
}

func proposalRevisionSchema() message.JSONSchema {
	replacement := objectSchema(map[string]any{
		"find": stringSchema(), "replace": stringSchema(),
	}, "find", "replace")
	return message.JSONSchema{
		Name:        "knowledge_proposal_revision_v1",
		Description: "Exact text replacements requested by the user for a pending knowledge proposal.",
		Schema:      objectSchema(map[string]any{"replacements": arraySchema(replacement)}, "replacements"),
	}
}

func replaceProposalText(proposal *KnowledgeProposal, find, replacement string) int {
	matches := 0
	visitProposalText(proposal, func(value *string) {
		count := strings.Count(*value, find)
		matches += count
		if count > 0 {
			*value = strings.ReplaceAll(*value, find, replacement)
		}
	})
	return matches
}

func visitProposalText(proposal *KnowledgeProposal, visit func(*string)) {
	for setIndex := range proposal.ChangeSets {
		for changeIndex := range proposal.ChangeSets[setIndex].Changes {
			change := &proposal.ChangeSets[setIndex].Changes[changeIndex]
			switch change.Kind {
			case ChangeTopicUnit, ChangeInboxUnit:
				visit(&change.BodyMarkdown)
			case ChangeProjectState:
				if change.ProjectState == nil {
					continue
				}
				state := change.ProjectState
				visit(&state.Overview)
				for index := range state.Knowledge {
					visit(&state.Knowledge[index].BodyMarkdown)
				}
				for index := range state.Decisions {
					visit(&state.Decisions[index].Content)
					visit(&state.Decisions[index].Reason)
				}
				for index := range state.Tasks {
					visit(&state.Tasks[index].Content)
				}
				for index := range state.Progress {
					visit(&state.Progress[index].Content)
				}
				for index := range state.Questions {
					visit(&state.Questions[index])
				}
			}
		}
	}
}

func validateRevisedProposal(proposal KnowledgeProposal) error {
	if len(proposal.ChangeSets) == 0 {
		return fmt.Errorf("change_sets are required")
	}
	for setIndex, set := range proposal.ChangeSets {
		if len(set.Changes) == 0 {
			return fmt.Errorf("change_sets[%d].changes are required", setIndex)
		}
		for changeIndex, change := range set.Changes {
			switch change.Kind {
			case ChangeTopicUnit:
				if err := validateTopicDraftForWrite(TopicUnitDraft{BodyMarkdown: change.BodyMarkdown}); err != nil {
					return fmt.Errorf("change_sets[%d].changes[%d]: %w", setIndex, changeIndex, err)
				}
			case ChangeInboxUnit:
				if strings.TrimSpace(change.BodyMarkdown) == "" {
					return fmt.Errorf("change_sets[%d].changes[%d] body is required", setIndex, changeIndex)
				}
			case ChangeProjectState:
				if change.ProjectState == nil {
					return fmt.Errorf("change_sets[%d].changes[%d] project_state is required", setIndex, changeIndex)
				}
				if err := knowledgeStore.ValidateProjectStateForWrite(*change.ProjectState); err != nil {
					return fmt.Errorf("change_sets[%d].changes[%d]: %w", setIndex, changeIndex, err)
				}
			default:
				return fmt.Errorf("change_sets[%d].changes[%d] has unsupported kind %q", setIndex, changeIndex, change.Kind)
			}
		}
	}
	return nil
}
