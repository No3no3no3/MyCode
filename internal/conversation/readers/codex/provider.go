package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	conversation "mycode/internal/conversation"
)

const listPageSize = 100

// Client 定义 Provider 读取 Codex 对话时依赖的最小 App Server 能力。
// 正式环境由 AppServerClient 实现，测试时可以传入 fake client，避免启动真实的 Codex App Server。
type Client interface {
	// ListThreads 按请求条件分页获取会话概要。
	ListThreads(context.Context, ListThreadsRequest) (ThreadPage, error)
	// ReadThread 根据会话 ID 读取单个会话；最后一个参数表示是否同时读取 turns。
	ReadThread(context.Context, string, bool) (Thread, error)
	// ListTurns 分页读取单个会话的 turns，不加载完整会话历史。
	ListTurns(context.Context, ListTurnsRequest) (TurnPage, error)
}

// ListThreadsRequest 定义查询一页 Codex 会话时使用的筛选和分页参数。
type ListThreadsRequest struct {
	Archived bool   // 是否查询已经归档的会话。
	Cursor   string // 分页游标；为空表示读取第一页。
	Limit    uint32 // 本页最多返回的会话数量。
}

// ThreadPage 表示 Codex App Server 返回的一页会话以及下一页游标。
type ThreadPage struct {
	Threads    []Thread // 当前页的会话列表。
	NextCursor string   // 下一页游标；为空表示没有下一页。
}

type ListTurnsRequest struct {
	ThreadID string
	Cursor   string
	Limit    uint32
}

type TurnPage struct {
	Turns      []Turn
	NextCursor string
}

// Thread 表示从 Codex App Server 读取并转换后的一个完整会话。
// 除了会话元数据，它还可以包含 ReadThread 返回的所有交互轮次。
type Thread struct {
	ID             string // 会话唯一标识。
	Name           string // 会话名称，可能为空。
	Preview        string // 会话内容预览，名称为空时可用于生成标题。
	CWD            string // 创建会话时的工作目录。
	ParentThreadID string // 父会话 ID；非空表示当前会话是子会话。
	CreatedAt      int64  // 创建时间，Unix 秒级时间戳。
	UpdatedAt      int64  // 最后更新时间，Unix 秒级时间戳。
	Turns          []Turn // 会话中的交互轮次。
}

// Turn 表示会话中的一轮交互，包含执行状态、起止时间和消息条目。
type Turn struct {
	Status      string       // 轮次状态，例如 completed。
	StartedAt   *int64       // 开始时间，Unix 秒级时间戳；nil 表示服务端未提供。
	CompletedAt *int64       // 完成时间，Unix 秒级时间戳；nil 表示服务端未提供。
	Items       []ThreadItem // 本轮产生的用户消息、助手消息等条目。
}

// ThreadItem 表示一个轮次中的单个内容条目。
// userMessage 的内容来自 Content，agentMessage 的内容来自 Text；Phase 用于区分最终回复等阶段。
type ThreadItem struct {
	ID      string      // App Server 提供的条目唯一标识。
	Type    string      // 条目类型，例如 userMessage 或 agentMessage。
	Content []UserInput // 用户消息包含的输入块。
	Text    string      // 助手消息的文本内容。
	Phase   string      // 助手消息阶段，例如 final_answer。
}

// UserInput 表示用户消息中的一个输入块；当前 Provider 只读取 text 类型。
type UserInput struct {
	Type string // 输入类型，例如 text。
	Text string // 文本输入的具体内容。
}

// Provider 将 Codex App Server 的会话数据转换为 conversation 包定义的统一对话格式。
type Provider struct {
	client Client // 用于查询和读取 Codex 会话的客户端。
}

// NewProvider 创建一个 Codex 对话 Provider，并注入访问 App Server 所需的客户端。
func NewProvider(client Client) *Provider {
	return &Provider{client: client}
}

// Source 返回当前 Provider 所处理的对话来源：Codex。
func (p *Provider) Source() conversation.ConversationSource {
	return conversation.SourceCodex
}

// List 查询指定范围内的 Codex 会话列表，并转换为统一的 ConversationRef 列表。
//
// 处理流程：
//  1. 校验查询范围和客户端。
//  2. 分别分页读取未归档与已归档会话。
//  3. 忽略早于窗口开始时间的会话和带父 ID 的子会话，并按 ID 去重。
//  4. 按更新时间从新到旧排序；更新时间相同时按 ID 排序。
func (p *Provider) List(ctx context.Context, scope conversation.ConversationScope) ([]conversation.ConversationRef, error) {
	// 在访问 App Server 前先拒绝无效查询，避免产生无意义的外部调用。
	if err := scope.Validate(); err != nil {
		return nil, fmt.Errorf("codex conversation scope: %w", err)
	}
	if p == nil || p.client == nil {
		return nil, fmt.Errorf("codex client is required")
	}

	// 普通列表与归档列表中可能出现同一个会话，因此使用 ID 去重。
	refsByID := make(map[string]conversation.ConversationRef)
	for _, archived := range []bool{false, true} {
		cursor := ""
		// 记录已经使用过的游标，防止服务端重复返回游标导致死循环。
		seenCursors := make(map[string]struct{})
		for {
			page, err := p.client.ListThreads(ctx, ListThreadsRequest{
				Archived: archived,
				Cursor:   cursor,
				Limit:    listPageSize,
			})
			if err != nil {
				return nil, fmt.Errorf("list Codex threads (archived=%t): %w", archived, err)
			}

			reachedOlderThread := false
			for _, thread := range page.Threads {
				updatedAt := time.Unix(thread.UpdatedAt, 0).UTC()
				// App Server 按更新时间降序返回；遇到更早的会话后无需继续翻页。
				if updatedAt.Before(scope.Window.Start) {
					reachedOlderThread = true
					break
				}
				// 子会话属于父会话的内部执行过程，不作为独立对话提供给后续处理。
				if strings.TrimSpace(thread.ParentThreadID) != "" {
					continue
				}
				ref := conversation.ConversationRef{
					Source:       conversation.SourceCodex,
					ID:           thread.ID,
					Title:        threadTitle(thread),
					CreatedAt:    time.Unix(thread.CreatedAt, 0).UTC(),
					UpdatedAt:    updatedAt,
					WorkspaceDir: thread.CWD,
				}
				if err := ref.Validate(); err != nil {
					return nil, fmt.Errorf("Codex thread metadata: %w", err)
				}
				refsByID[ref.ID] = ref
			}

			if reachedOlderThread || page.NextCursor == "" {
				break
			}
			if _, exists := seenCursors[page.NextCursor]; exists {
				return nil, fmt.Errorf("list Codex threads: repeated pagination cursor %q", page.NextCursor)
			}
			seenCursors[page.NextCursor] = struct{}{}
			cursor = page.NextCursor
		}
	}

	// map 本身没有稳定顺序，这里生成可预测的结果顺序供上层消费。
	refs := make([]conversation.ConversationRef, 0, len(refsByID))
	for _, ref := range refsByID {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].UpdatedAt.Equal(refs[j].UpdatedAt) {
			return refs[i].ID < refs[j].ID
		}
		return refs[i].UpdatedAt.After(refs[j].UpdatedAt)
	})
	return refs, nil
}

// Read 读取一个 Codex 会话，并将时间窗口内可用的消息转换为 UnifiedConversation。
//
// 处理流程：
//  1. 校验查询范围、会话引用、来源和客户端。
//  2. 从 App Server 读取包含 turns 的完整会话。
//  3. 只处理已完成且与时间窗口重叠的轮次。
//  4. 提取用户的非空文本输入，以及助手的最终回复。
//  5. 校验并返回统一对话；没有可用消息时返回 ErrNoMessagesInWindow。
func (p *Provider) Read(ctx context.Context, ref conversation.ConversationRef, scope conversation.ConversationScope) (conversation.UnifiedConversation, error) {
	// 先完成所有本地校验，避免使用错误参数读取 App Server。
	if err := scope.Validate(); err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("codex conversation scope: %w", err)
	}
	if err := ref.Validate(); err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("codex conversation reference: %w", err)
	}
	if ref.Source != conversation.SourceCodex {
		return conversation.UnifiedConversation{}, fmt.Errorf("Codex provider cannot read source %q", ref.Source)
	}
	if p == nil || p.client == nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("codex client is required")
	}

	// includeTurns=true，后续才能从 thread.Turns 中提取具体消息。
	thread, err := p.client.ReadThread(ctx, ref.ID, true)
	if err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("read Codex thread %q: %w", ref.ID, err)
	}

	messages, err := normalizeTurns(ref.ID, thread.Turns, scope.Window)
	if err != nil {
		return conversation.UnifiedConversation{}, err
	}

	if len(messages) == 0 {
		return conversation.UnifiedConversation{}, fmt.Errorf("Codex thread %q: %w", ref.ID, conversation.ErrNoMessagesInWindow)
	}
	normalized := conversation.UnifiedConversation{
		ID:           ref.ID,
		Source:       conversation.SourceCodex,
		Title:        ref.Title,
		WorkspaceDir: thread.CWD,
		Messages:     messages,
	}
	if err := normalized.ValidateMessageIdentity(); err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("normalize Codex thread %q: %w", ref.ID, err)
	}
	return normalized, nil
}

type turnPageToken struct {
	Cursor string `json:"cursor,omitempty"`
	Skip   int    `json:"skip,omitempty"`
}

func (p *Provider) ReadPage(ctx context.Context, ref conversation.ConversationRef, scope conversation.ConversationScope, request conversation.ProviderPageRequest) (conversation.ProviderConversationPage, error) {
	if err := scope.Validate(); err != nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("codex conversation scope: %w", err)
	}
	if err := ref.Validate(); err != nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("codex conversation reference: %w", err)
	}
	if ref.Source != conversation.SourceCodex {
		return conversation.ProviderConversationPage{}, fmt.Errorf("Codex provider cannot read source %q", ref.Source)
	}
	if err := request.Validate(); err != nil {
		return conversation.ProviderConversationPage{}, err
	}
	if p == nil || p.client == nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("codex client is required")
	}

	state, err := decodeTurnPageToken(request.PageToken)
	if err != nil {
		return conversation.ProviderConversationPage{}, err
	}
	result := conversation.ProviderConversationPage{Messages: make([]conversation.ConversationMessage, 0, request.Limit)}
	seenCursors := make(map[string]struct{})
	for len(result.Messages) < request.Limit {
		page, err := p.client.ListTurns(ctx, ListTurnsRequest{
			ThreadID: ref.ID,
			Cursor:   state.Cursor,
			Limit:    uint32(request.Limit),
		})
		if err != nil {
			return conversation.ProviderConversationPage{}, fmt.Errorf("list Codex thread %q turns: %w", ref.ID, err)
		}
		messages, err := normalizeTurns(ref.ID, page.Turns, scope.Window)
		if err != nil {
			return conversation.ProviderConversationPage{}, err
		}
		reachedWindowStart := turnsReachBefore(page.Turns, scope.Window.Start)
		if state.Skip > len(messages) {
			return conversation.ProviderConversationPage{}, fmt.Errorf("invalid Codex page token: skip %d exceeds page message count %d", state.Skip, len(messages))
		}

		remaining := messages[state.Skip:]
		capacity := request.Limit - len(result.Messages)
		if len(remaining) > capacity {
			result.Messages = append(result.Messages, remaining[:capacity]...)
			state.Skip += capacity
			result.NextPageToken, err = encodeTurnPageToken(state)
			if err != nil {
				return conversation.ProviderConversationPage{}, err
			}
			break
		}
		result.Messages = append(result.Messages, remaining...)
		state.Skip = 0
		if page.NextCursor == "" || reachedWindowStart {
			break
		}
		if _, duplicate := seenCursors[page.NextCursor]; duplicate {
			return conversation.ProviderConversationPage{}, fmt.Errorf("list Codex thread %q turns: repeated pagination cursor %q", ref.ID, page.NextCursor)
		}
		seenCursors[page.NextCursor] = struct{}{}
		state.Cursor = page.NextCursor
		if len(result.Messages) == request.Limit {
			result.NextPageToken, err = encodeTurnPageToken(state)
			if err != nil {
				return conversation.ProviderConversationPage{}, err
			}
			break
		}
	}
	return result, nil
}

func turnsReachBefore(turns []Turn, start time.Time) bool {
	for _, turn := range turns {
		last := unixTimestamp(turn.CompletedAt)
		if last.IsZero() {
			last = unixTimestamp(turn.StartedAt)
		}
		if !last.IsZero() && last.Before(start) {
			return true
		}
	}
	return false
}

func normalizeTurns(threadID string, turns []Turn, window conversation.TimeWindow) ([]conversation.ConversationMessage, error) {
	messages := make([]conversation.ConversationMessage, 0)
	for _, turn := range turns {
		// 未完成的轮次可能内容不完整；窗口外的轮次不属于本次处理范围。
		if turn.Status != "completed" || !turnOverlaps(window, turn) {
			continue
		}
		startedAt := unixTimestamp(turn.StartedAt)
		completedAt := unixTimestamp(turn.CompletedAt)
		if completedAt.IsZero() {
			completedAt = startedAt
		}
		for _, item := range turn.Items {
			switch item.Type {
			case "userMessage":
				// 一条用户消息可能包含多个输入块，只保留非空文本并按原顺序合并。
				var parts []string
				for _, input := range item.Content {
					if input.Type == "text" && strings.TrimSpace(input.Text) != "" {
						parts = append(parts, strings.TrimSpace(input.Text))
					}
				}
				if len(parts) > 0 {
					if strings.TrimSpace(item.ID) == "" {
						return nil, fmt.Errorf("Codex thread %q contains a user message without an App Server item id", threadID)
					}
					messages = append(messages, conversation.ConversationMessage{
						MessageID:  canonicalMessageID(threadID, item.ID),
						Role:       conversation.RoleUser,
						Content:    strings.Join(parts, "\n\n"),
						OccurredAt: startedAt,
					})
				}
			case "agentMessage":
				// 忽略中间过程消息，只保留最终回答；旧数据没有 Phase 时也视为可用回复。
				if (item.Phase == "" || item.Phase == "final_answer") && strings.TrimSpace(item.Text) != "" {
					if strings.TrimSpace(item.ID) == "" {
						return nil, fmt.Errorf("Codex thread %q contains an assistant message without an App Server item id", threadID)
					}
					messages = append(messages, conversation.ConversationMessage{
						MessageID:  canonicalMessageID(threadID, item.ID),
						Role:       conversation.RoleAssistant,
						Content:    strings.TrimSpace(item.Text),
						OccurredAt: completedAt,
					})
				}
			}
		}
	}
	return messages, nil
}

func decodeTurnPageToken(token string) (turnPageToken, error) {
	if token == "" {
		return turnPageToken{}, nil
	}
	encoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return turnPageToken{}, fmt.Errorf("invalid Codex page token: %w", err)
	}
	var state turnPageToken
	if err := json.Unmarshal(encoded, &state); err != nil || state.Skip < 0 {
		return turnPageToken{}, fmt.Errorf("invalid Codex page token")
	}
	return state, nil
}

func encodeTurnPageToken(state turnPageToken) (string, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return "", fmt.Errorf("encode Codex page token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(encoded), nil
}

func unixTimestamp(value *int64) time.Time {
	if value == nil {
		return time.Time{}
	}
	return time.Unix(*value, 0).UTC()
}

// canonicalMessageID preserves the App Server item ID while namespacing it by
// thread. App Server currently returns values such as "item-366", which must
// not be assumed unique across all Codex threads.
func canonicalMessageID(threadID, itemID string) string {
	return threadID + "/" + itemID
}

// threadTitle 按“名称、内容预览、会话 ID”的优先级选择第一个非空值作为标题。
func threadTitle(thread Thread) string {
	for _, candidate := range []string{thread.Name, thread.Preview, thread.ID} {
		if title := strings.TrimSpace(candidate); title != "" {
			return title
		}
	}
	return ""
}

// turnOverlaps 判断一个轮次的时间范围是否与目标时间窗口相交。
// 缺少开始时间的轮次无法定位，因此直接返回 false；缺少结束时间时由 TimeWindow.Overlaps 按时间点处理。
func turnOverlaps(window conversation.TimeWindow, turn Turn) bool {
	if turn.StartedAt == nil {
		return false
	}
	start := time.Unix(*turn.StartedAt, 0).UTC()
	var end time.Time
	if turn.CompletedAt != nil {
		end = time.Unix(*turn.CompletedAt, 0).UTC()
	}
	return window.Overlaps(start, end)
}

// 编译期检查：确保 Provider 完整实现 conversation.ConversationProvider 接口。
var _ conversation.ConversationProvider = (*Provider)(nil)
var _ conversation.PaginatedConversationProvider = (*Provider)(nil)
