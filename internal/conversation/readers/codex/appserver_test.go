package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAppServerClientInitializesAndUsesV2ThreadMethods(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAppServerHelperProcess$")
	cmd.Env = append(os.Environ(), "MYCODE_CODEX_HELPER=1")
	client, err := startAppServerClient(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("close app-server client: %v", err)
		}
	}()

	page, err := client.ListThreads(context.Background(), ListThreadsRequest{
		Archived: true,
		Cursor:   "next-page",
		Limit:    25,
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "last-page" || len(page.Threads) != 1 || page.Threads[0].ID != "thread-1" {
		t.Fatalf("unexpected page: %#v", page)
	}

	thread, err := client.ReadThread(context.Background(), "thread-1", true)
	if err != nil {
		t.Fatal(err)
	}
	wantItems := []ThreadItem{
		{ID: "item-user-1", Type: "userMessage", Content: []UserInput{{Type: "text", Text: "question"}}},
		{ID: "item-assistant-1", Type: "agentMessage", Text: "answer", Phase: "final_answer"},
	}
	if len(thread.Turns) != 1 || !reflect.DeepEqual(thread.Turns[0].Items, wantItems) {
		t.Fatalf("unexpected decoded thread: %#v", thread)
	}

	turnPage, err := client.ListTurns(context.Background(), ListTurnsRequest{ThreadID: "thread-1", Cursor: "turn-page", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if turnPage.NextCursor != "older-turns" || len(turnPage.Turns) != 1 || !reflect.DeepEqual(turnPage.Turns[0].Items, wantItems) {
		t.Fatalf("unexpected turn page: %#v", turnPage)
	}
}

func TestAppServerClientReturnsWhenRequestContextIsCanceled(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAppServerHelperProcess$")
	cmd.Env = append(os.Environ(), "MYCODE_CODEX_HELPER=stall")
	client, err := startAppServerClient(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := client.ListThreads(ctx, ListThreadsRequest{Limit: 1})
		result <- err
	}()

	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ListThreads error = %v, want context deadline exceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ListThreads did not return after its context was canceled")
	}
}

func TestAppServerClientIncludesStderrInTransportErrors(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAppServerHelperProcess$")
	cmd.Env = append(os.Environ(), "MYCODE_CODEX_HELPER=stderr")
	client, err := startAppServerClient(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	_, err = client.ListThreads(context.Background(), ListThreadsRequest{Limit: 1})
	if err == nil || !strings.Contains(err.Error(), "simulated app-server failure") {
		t.Fatalf("ListThreads error = %v, want captured stderr", err)
	}
}

func TestAppServerHelperProcess(t *testing.T) {
	mode := os.Getenv("MYCODE_CODEX_HELPER")
	if mode == "" {
		return
	}
	decoder := json.NewDecoder(bufio.NewReader(os.Stdin))
	encoder := json.NewEncoder(os.Stdout)
	initializeHelper(t, decoder, encoder)
	if mode == "stall" {
		request := decodeHelperRequest(t, decoder)
		if request.Method != "thread/list" {
			t.Fatalf("unexpected stalled request: %#v", request)
		}
		for {
			time.Sleep(time.Second)
		}
	}
	if mode == "stderr" {
		request := decodeHelperRequest(t, decoder)
		if request.Method != "thread/list" {
			t.Fatalf("unexpected failing request: %#v", request)
		}
		_, _ = fmt.Fprintln(os.Stderr, "simulated app-server failure")
		time.Sleep(25 * time.Millisecond)
		return
	}

	list := decodeHelperRequest(t, decoder)
	if list.JSONRPC != "" || list.Method != "thread/list" {
		t.Fatalf("unexpected list method: %q", list.Method)
	}
	assertHelperParam(t, list.Params, "archived", true)
	assertHelperParam(t, list.Params, "cursor", "next-page")
	assertHelperParam(t, list.Params, "limit", float64(25))
	if _, exists := list.Params["cwd"]; exists {
		t.Fatalf("thread/list should not be scoped by cwd: %#v", list.Params)
	}
	assertHelperParam(t, list.Params, "sortKey", "updated_at")
	assertHelperParam(t, list.Params, "sortDirection", "desc")
	writeHelperResponse(t, encoder, list.ID, map[string]any{
		"data": []any{map[string]any{
			"id": "thread-1", "name": "Task", "preview": "Preview", "cwd": "/workspace/mycode",
			"createdAt": 100, "updatedAt": 200, "turns": []any{},
		}},
		"nextCursor": "last-page",
	})

	read := decodeHelperRequest(t, decoder)
	if read.JSONRPC != "" || read.Method != "thread/read" {
		t.Fatalf("unexpected read method: %q", read.Method)
	}
	assertHelperParam(t, read.Params, "threadId", "thread-1")
	assertHelperParam(t, read.Params, "includeTurns", true)
	writeHelperResponse(t, encoder, read.ID, map[string]any{
		"thread": map[string]any{
			"id": "thread-1", "name": "Task", "preview": "Preview", "cwd": "/workspace/mycode",
			"createdAt": 100, "updatedAt": 200,
			"turns": []any{map[string]any{
				"status": "completed", "startedAt": 150, "completedAt": 190,
				"items": []any{
					map[string]any{"id": "item-user-1", "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": "question"}}},
					map[string]any{"id": "item-assistant-1", "type": "agentMessage", "text": "answer", "phase": "final_answer"},
				},
			}},
		},
	})

	turns := decodeHelperRequest(t, decoder)
	if turns.JSONRPC != "" || turns.Method != "thread/turns/list" {
		t.Fatalf("unexpected turn list method: %q", turns.Method)
	}
	assertHelperParam(t, turns.Params, "threadId", "thread-1")
	assertHelperParam(t, turns.Params, "cursor", "turn-page")
	assertHelperParam(t, turns.Params, "limit", float64(10))
	assertHelperParam(t, turns.Params, "sortDirection", "desc")
	assertHelperParam(t, turns.Params, "itemsView", "full")
	writeHelperResponse(t, encoder, turns.ID, map[string]any{
		"data": []any{map[string]any{
			"status": "completed", "startedAt": 150, "completedAt": 190,
			"items": []any{
				map[string]any{"id": "item-user-1", "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": "question"}}},
				map[string]any{"id": "item-assistant-1", "type": "agentMessage", "text": "answer", "phase": "final_answer"},
			},
		}},
		"nextCursor": "older-turns",
	})
}

func initializeHelper(t *testing.T, decoder *json.Decoder, encoder *json.Encoder) {
	t.Helper()
	initialize := decodeHelperRequest(t, decoder)
	if initialize.JSONRPC != "" || initialize.Method != "initialize" || initialize.ID == nil {
		t.Fatalf("unexpected initialize request: %#v", initialize)
	}
	writeHelperResponse(t, encoder, initialize.ID, map[string]any{
		"codexHome":      "/tmp/codex",
		"platformFamily": "unix",
		"platformOs":     "linux",
		"userAgent":      "test",
	})

	initialized := decodeHelperRequest(t, decoder)
	if initialized.JSONRPC != "" || initialized.Method != "initialized" || initialized.ID != nil {
		t.Fatalf("unexpected initialized notification: %#v", initialized)
	}
}

type helperRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
}

func decodeHelperRequest(t *testing.T, decoder *json.Decoder) helperRequest {
	t.Helper()
	var request helperRequest
	if err := decoder.Decode(&request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return request
}

func writeHelperResponse(t *testing.T, encoder *json.Encoder, id any, result any) {
	t.Helper()
	if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
		t.Fatalf("write response: %v", err)
	}
}

func assertHelperParam(t *testing.T, params map[string]any, key string, want any) {
	t.Helper()
	if got := params[key]; !reflect.DeepEqual(got, want) {
		t.Fatalf("param %q = %#v, want %#v", key, got, want)
	}
}
