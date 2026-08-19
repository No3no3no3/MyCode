package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

const maxCapturedStderrBytes = 16 * 1024

// AppServerClient 管理 Codex App Server 子进程，并通过标准输入输出发送 JSON-RPC 消息。
type AppServerClient struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	encoder *json.Encoder
	decoder *json.Decoder
	stderr  *cappedBuffer

	// rpcMu 串行化请求 ID 分配和 stdin 写入；stdout 只由 readResponses 读取。
	rpcMu     sync.Mutex
	nextID    int64
	stateMu   sync.Mutex
	pending   map[int64]chan rpcEnvelope
	terminal  error
	done      chan struct{}
	closeOnce sync.Once
}

// NewAppServerClient 启动 codex app-server --stdio，并返回已经初始化的客户端。
func NewAppServerClient(ctx context.Context) (*AppServerClient, error) {
	return startAppServerClient(ctx, exec.Command("codex", "app-server", "--stdio"))
}

// startAppServerClient 启动指定命令、建立标准输入输出管道，并完成 App Server 初始化握手。
// 接收 cmd 参数是为了让测试可以注入假的 App Server 进程。
func startAppServerClient(ctx context.Context, cmd *exec.Cmd) (*AppServerClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open Codex app-server stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("open Codex app-server stdout: %w", err)
	}
	stderr := &cappedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start Codex app-server: %w", err)
	}

	client := &AppServerClient{
		cmd:     cmd,
		stdin:   stdin,
		encoder: json.NewEncoder(stdin),
		decoder: json.NewDecoder(bufio.NewReader(stdout)),
		stderr:  stderr,
		pending: make(map[int64]chan rpcEnvelope),
		done:    make(chan struct{}),
	}
	go client.readResponses()
	// 先发送 initialize 请求，再发送 initialized 通知，完成协议初始化。
	var initialized json.RawMessage
	if err := client.call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]string{
			"name":    "mycode",
			"title":   "MyCode",
			"version": "1",
		},
	}, &initialized); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("initialize Codex app-server: %w", err)
	}
	if err := client.notify("initialized", map[string]any{}); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("notify Codex app-server initialized: %w", err)
	}
	return client, nil
}

// ListThreads 调用 thread/list，按请求条件读取一页会话，并转换为 Provider 使用的 ThreadPage。
func (c *AppServerClient) ListThreads(ctx context.Context, request ListThreadsRequest) (ThreadPage, error) {
	params := map[string]any{
		"archived":      request.Archived,
		"limit":         request.Limit,
		"sortKey":       "updated_at",
		"sortDirection": "desc",
	}
	if request.Cursor != "" {
		params["cursor"] = request.Cursor
	}
	var response struct {
		Data       []appServerThread `json:"data"`
		NextCursor string            `json:"nextCursor"`
	}
	if err := c.call(ctx, "thread/list", params, &response); err != nil {
		return ThreadPage{}, err
	}
	page := ThreadPage{NextCursor: response.NextCursor, Threads: make([]Thread, 0, len(response.Data))}
	for _, thread := range response.Data {
		page.Threads = append(page.Threads, thread.toThread())
	}
	return page, nil
}

// ReadThread 调用 thread/read，根据 ID 读取一个会话；includeTurns 控制是否返回完整轮次。
func (c *AppServerClient) ReadThread(ctx context.Context, id string, includeTurns bool) (Thread, error) {
	var response struct {
		Thread appServerThread `json:"thread"`
	}
	if err := c.call(ctx, "thread/read", map[string]any{
		"threadId":     id,
		"includeTurns": includeTurns,
	}, &response); err != nil {
		return Thread{}, err
	}
	return response.Thread.toThread(), nil
}

// ListTurns calls the App Server's bounded turn-history endpoint. Newest-first
// order lets a bounded read reach a recent time window without scanning an
// old thread from its beginning.
func (c *AppServerClient) ListTurns(ctx context.Context, request ListTurnsRequest) (TurnPage, error) {
	params := map[string]any{
		"threadId":      request.ThreadID,
		"limit":         request.Limit,
		"sortDirection": "desc",
		"itemsView":     "full",
	}
	if request.Cursor != "" {
		params["cursor"] = request.Cursor
	}
	var response struct {
		Data       []appServerTurn `json:"data"`
		NextCursor string          `json:"nextCursor"`
	}
	if err := c.call(ctx, "thread/turns/list", params, &response); err != nil {
		return TurnPage{}, err
	}
	page := TurnPage{NextCursor: response.NextCursor, Turns: make([]Turn, 0, len(response.Data))}
	for _, turn := range response.Data {
		page.Turns = append(page.Turns, turn.toTurn())
	}
	return page, nil
}

// Close 关闭输入管道并终止 App Server 子进程；重复调用不会重复清理资源。
func (c *AppServerClient) Close() error {
	if c == nil {
		return nil
	}
	var closeErr error
	c.closeOnce.Do(func() {
		c.finish(errors.New("Codex app-server client is closed"))
		if c.stdin != nil {
			closeErr = c.stdin.Close()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			if err := c.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				closeErr = errors.Join(closeErr, err)
			}
			if err := c.cmd.Wait(); err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					closeErr = errors.Join(closeErr, err)
				}
			}
		}
	})
	return closeErr
}

// readResponses 是 stdout 的唯一读取者。它将响应按请求 ID 分发，使 call 可以在等待响应时响应 context 取消。
func (c *AppServerClient) readResponses() {
	for {
		var envelope rpcEnvelope
		if err := c.decoder.Decode(&envelope); err != nil {
			c.finish(fmt.Errorf("read Codex app-server response: %w", err))
			return
		}
		var requestID int64
		if len(envelope.ID) == 0 || json.Unmarshal(envelope.ID, &requestID) != nil {
			continue
		}
		c.stateMu.Lock()
		response, exists := c.pending[requestID]
		if exists {
			delete(c.pending, requestID)
		}
		c.stateMu.Unlock()
		if exists {
			response <- envelope
		}
	}
}

func (c *AppServerClient) finish(err error) {
	if err == nil {
		return
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.terminal != nil {
		return
	}
	c.terminal = err
	c.pending = make(map[int64]chan rpcEnvelope)
	close(c.done)
}

func (c *AppServerClient) withStderr(err error) error {
	if err == nil {
		return nil
	}
	if c == nil || c.stderr == nil {
		return err
	}
	if text := c.stderr.String(); text != "" {
		return fmt.Errorf("%w; Codex app-server stderr: %s", err, text)
	}
	return err
}

func (c *AppServerClient) registerPending(requestID int64, response chan rpcEnvelope) error {
	c.stateMu.Lock()
	if c.terminal != nil {
		err := c.terminal
		c.stateMu.Unlock()
		return c.withStderr(err)
	}
	c.pending[requestID] = response
	c.stateMu.Unlock()
	return nil
}

func (c *AppServerClient) unregisterPending(requestID int64, response chan rpcEnvelope) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.pending[requestID] == response {
		delete(c.pending, requestID)
	}
}

func (c *AppServerClient) terminalError() error {
	c.stateMu.Lock()
	err := c.terminal
	c.stateMu.Unlock()
	return c.withStderr(err)
}

// rpcEnvelope 表示 App Server 返回的 JSON-RPC 响应外层结构。
type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError 表示 JSON-RPC 返回的错误信息。
type rpcError struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error 将 JSON-RPC 错误转换为 Go error 文本。
func (e *rpcError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}

// call 发送一个带请求 ID 的 JSON-RPC 请求，等待匹配的响应并解析结果。
func (c *AppServerClient) call(ctx context.Context, method string, params any, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.rpcMu.Lock()
	if err := ctx.Err(); err != nil {
		c.rpcMu.Unlock()
		return err
	}
	c.nextID++
	requestID := c.nextID
	response := make(chan rpcEnvelope, 1)
	if err := c.registerPending(requestID, response); err != nil {
		c.rpcMu.Unlock()
		return fmt.Errorf("send %s request: %w", method, err)
	}
	if err := c.encoder.Encode(map[string]any{
		"id":     requestID,
		"method": method,
		"params": params,
	}); err != nil {
		c.unregisterPending(requestID, response)
		c.rpcMu.Unlock()
		return fmt.Errorf("send %s request: %w", method, err)
	}
	c.rpcMu.Unlock()
	defer c.unregisterPending(requestID, response)

	select {
	case <-ctx.Done():
		return ctx.Err()
	case envelope := <-response:
		return decodeResponse(method, envelope, result)
	case <-c.done:
		select {
		case envelope := <-response:
			return decodeResponse(method, envelope, result)
		default:
			return fmt.Errorf("read %s response: %w", method, c.terminalError())
		}
	}
}

func decodeResponse(method string, envelope rpcEnvelope, result any) error {
	if envelope.Error != nil {
		return envelope.Error
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return fmt.Errorf("decode %s response: %w", method, err)
	}
	return nil
}

// notify 发送不需要响应的 JSON-RPC 通知。
func (c *AppServerClient) notify(method string, params any) error {
	c.rpcMu.Lock()
	defer c.rpcMu.Unlock()
	if err := c.terminalError(); err != nil {
		return fmt.Errorf("send %s notification: %w", method, err)
	}
	return c.encoder.Encode(map[string]any{
		"method": method,
		"params": params,
	})
}

// cappedBuffer 保存有限大小的 stderr，避免异常子进程无限占用内存。
type cappedBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := maxCapturedStderrBytes - len(b.data)
	if remaining > 0 {
		if remaining > len(p) {
			remaining = len(p)
		}
		b.data = append(b.data, p[:remaining]...)
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}

// appServerThread 是 thread/list 和 thread/read 返回的原始 JSON 会话结构。
type appServerThread struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Preview        string          `json:"preview"`
	CWD            string          `json:"cwd"`
	ParentThreadID string          `json:"parentThreadId"`
	CreatedAt      int64           `json:"createdAt"`
	UpdatedAt      int64           `json:"updatedAt"`
	Turns          []appServerTurn `json:"turns"`
}

// appServerTurn 是 App Server 返回的原始轮次结构。
type appServerTurn struct {
	Status      string                `json:"status"`
	StartedAt   *int64                `json:"startedAt"`
	CompletedAt *int64                `json:"completedAt"`
	Items       []appServerThreadItem `json:"items"`
}

// appServerThreadItem 是一个轮次中的原始消息条目。
type appServerThreadItem struct {
	ID      string               `json:"id"`
	Type    string               `json:"type"`
	Content []appServerUserInput `json:"content"`
	Text    string               `json:"text"`
	Phase   string               `json:"phase"`
}

// appServerUserInput 是用户消息中的原始输入块。
type appServerUserInput struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// toThread 将 App Server 的原始 JSON 结构转换为 Provider 使用的内部结构。
func (thread appServerThread) toThread() Thread {
	result := Thread{
		ID:             thread.ID,
		Name:           thread.Name,
		Preview:        thread.Preview,
		CWD:            thread.CWD,
		ParentThreadID: thread.ParentThreadID,
		CreatedAt:      thread.CreatedAt,
		UpdatedAt:      thread.UpdatedAt,
		Turns:          make([]Turn, 0, len(thread.Turns)),
	}
	for _, turn := range thread.Turns {
		result.Turns = append(result.Turns, turn.toTurn())
	}
	return result
}

func (turn appServerTurn) toTurn() Turn {
	converted := Turn{
		Status:      turn.Status,
		StartedAt:   turn.StartedAt,
		CompletedAt: turn.CompletedAt,
		Items:       make([]ThreadItem, 0, len(turn.Items)),
	}
	for _, item := range turn.Items {
		convertedItem := ThreadItem{ID: item.ID, Type: item.Type, Text: item.Text, Phase: item.Phase}
		for _, input := range item.Content {
			convertedItem.Content = append(convertedItem.Content, UserInput{Type: input.Type, Text: input.Text})
		}
		converted.Items = append(converted.Items, convertedItem)
	}
	return converted
}

// 编译期检查：确保 AppServerClient 实现了 Client 接口。
var _ Client = (*AppServerClient)(nil)
