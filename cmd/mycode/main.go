package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mycode/internal/cli/manage"
	"mycode/internal/config"
	"mycode/internal/conversation"
	conversationAgentTools "mycode/internal/conversation/agenttools"
	"mycode/internal/conversation/readers/claudecode"
	"mycode/internal/conversation/readers/codex"
	"mycode/internal/core/message"
	"mycode/internal/core/permissions"
	knowledgeAgentTools "mycode/internal/knowledge/agenttools"
	knowledgeMarkdown "mycode/internal/knowledge/markdown"
	knowledgePipeline "mycode/internal/knowledge/pipeline"
	knowledgeStore "mycode/internal/knowledge/store"
	"mycode/internal/mcp"
	"mycode/internal/model"
	"mycode/internal/prompt"
	"mycode/internal/tools"
	"mycode/internal/ui/session"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, argv []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	startup, err := parseStartupArgs(argv)
	if err != nil {
		return err
	}
	if out, handled, err := manage.Handle(ctx, cwd, startup.ManagementArgs); handled || err != nil {
		if out != "" {
			fmt.Println(out)
		}
		return err
	}

	runtime, runtimeErr := config.LoadRuntime(cwd)
	toolRegistry := tools.Builtins(cwd, nil)
	// 知识库根目录  项目启动目录 / knowledge
	knowledgeRoot := filepath.Join(cwd, knowledgeMarkdown.KnowledgeDirectory)
	knowledgeBackend, err := knowledgeStore.NewMarkdownKnowledgeStore(knowledgeRoot)
	if err != nil {
		return fmt.Errorf("open knowledge store: %w", err)
	}
	conversationService, err := newConversationService()
	if err != nil {
		_ = knowledgeBackend.Close()
		return fmt.Errorf("construct conversation service: %w", err)
	}
	mcpResult := mcp.CreateBackedTools(ctx, cwd, runtime.MCPServers)
	// 添加知识库搜索 ， 读取 工具
	definitions := append(toolRegistry.List(), tools.KnowledgeReadTools(knowledgeBackend)...)
	// 添加AI对话阅读工具
	definitions = append(definitions, conversationAgentTools.ConversationReadTools(conversationService)...)
	if runtimeErr == nil {
		semanticModel, err := model.NewFromRuntime(runtime, tools.NewRegistry(nil, tools.Metadata{}))
		if err != nil {
			_ = mcpResult.Dispose(ctx)
			_ = conversationService.Close()
			_ = knowledgeBackend.Close()
			return err
		}
		assimilation, err := knowledgePipeline.NewKnowledgeAssimilation(knowledgeRoot, semanticModel, knowledgeBackend)
		if err != nil {
			_ = mcpResult.Dispose(ctx)
			_ = conversationService.Close()
			_ = knowledgeBackend.Close()
			return fmt.Errorf("construct knowledge assimilation: %w", err)
		}
		summarizer, err := conversation.NewConversationSummarizer(semanticModel)
		if err != nil {
			_ = mcpResult.Dispose(ctx)
			_ = conversationService.Close()
			_ = knowledgeBackend.Close()
			return fmt.Errorf("construct conversation summarizer: %w", err)
		}
		workspace := &knowledgePipeline.ProposalWorkspace{}
		// 添加简单的会话总结工具
		definitions = append(definitions, conversationAgentTools.ConversationSummaryTool(conversationService, summarizer))
		// 添加会话沉淀为知识库工具， 提案 修改 提交
		definitions = append(definitions, knowledgeAgentTools.KnowledgeAssimilationTools(conversationService, assimilation, workspace)...)
	}
	definitions = append(definitions, mcpResult.Tools...)
	toolRegistry = tools.NewRegistry(definitions, tools.Metadata{MCPServers: mcpResult.Servers}).WithDisposer(func(disposeCtx context.Context) error {
		return errors.Join(mcpResult.Dispose(disposeCtx), conversationService.Close(), knowledgeBackend.Close())
	})
	defer func() {
		_ = toolRegistry.Dispose(ctx)
	}()

	pm, _ := permissions.New(cwd, config.PermissionsPath(), nil)
	// 告诉模型“行为规则”和“环境背景”
	systemPrompt := prompt.Build(ctx, prompt.Args{
		CWD:               cwd,
		Now:               time.Now(),
		PermissionSummary: pm.Summary(),
		MCPServers:        toolRegistry.MCPServers(),
	})

	var adapter message.Model
	if runtimeErr != nil {
		adapter = model.ErrorModel{Err: runtimeErr}
	} else {
		adapter, err = model.NewFromRuntime(runtime, toolRegistry)
		if err != nil {
			return err
		}
	}

	store := session.Store{Dir: config.SessionsDir()}
	sessionID := startup.ResumeID
	messages := []message.Message{message.SystemMessage(systemPrompt)}
	if sessionID != "" {
		record, err := loadSessionRecord(store, sessionID)
		if err != nil {
			return err
		}
		sessionID = record.ID
		messages = record.Messages
	} else {
		record := session.NewRecord(cwd, messages)
		sessionID = record.ID
	}

	app := session.New(session.Args{
		CWD:        cwd,
		Tools:      toolRegistry,
		Model:      adapter,
		Runtime:    runtimePtr(runtime, runtimeErr),
		Messages:   messages,
		Permission: pm,
		History:    session.History{Path: config.HistoryPath()},
		Store:      store,
		SessionID:  sessionID,
	})
	if isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		return app.RunTUI(ctx)
	}
	fmt.Println("MyCode Go")
	if runtimeErr != nil {
		fmt.Println("model: not-configured")
	} else {
		fmt.Println("provider:", runtime.Provider)
		fmt.Println("model:", runtime.Model)
	}
	return app.Run(ctx)
}

func newConversationService() (*conversation.ConversationService, error) {
	return conversation.NewConversationService(map[conversation.ConversationSource]conversation.ProviderLoader{
		conversation.SourceCodex: func(ctx context.Context) (conversation.ConversationProvider, io.Closer, error) {
			client, err := codex.NewAppServerClient(ctx)
			if err != nil {
				return nil, nil, err
			}
			return codex.NewProvider(client), client, nil
		},
		conversation.SourceClaudeCode: func(context.Context) (conversation.ConversationProvider, io.Closer, error) {
			nodeBinary, err := exec.LookPath("node")
			if err != nil {
				return nil, nil, fmt.Errorf("locate Node.js for Claude Reader: %w", err)
			}
			sidecarPath, err := claudecode.DefaultSidecarPath()
			if err != nil {
				return nil, nil, err
			}
			transcripts, err := claudecode.NewFileTranscriptIndex("")
			if err != nil {
				return nil, nil, err
			}
			client := claudecode.NewAgentSDKClient(nodeBinary, sidecarPath)
			return claudecode.NewProvider(client, transcripts), nil, nil
		},
	})
}

type startupArgs struct {
	ResumeID       string
	ManagementArgs []string
}

func parseStartupArgs(argv []string) (startupArgs, error) {
	out := startupArgs{ManagementArgs: []string{}}
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "--resume":
			if i+1 >= len(argv) || strings.TrimSpace(argv[i+1]) == "" {
				return startupArgs{}, fmt.Errorf("missing value for --resume")
			}
			out.ResumeID = argv[i+1]
			i++
		default:
			out.ManagementArgs = append(out.ManagementArgs, argv[i])
		}
	}
	return out, nil
}

func loadSessionRecord(store session.Store, id string) (session.Record, error) {
	if id == "latest" {
		return store.Latest()
	}
	return store.Load(id)
}

func usage() string {
	return "mycode"
}

func runtimePtr(runtime config.Runtime, err error) *config.Runtime {
	if err != nil {
		return nil
	}
	return &runtime
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && (info.Mode()&os.ModeCharDevice) != 0
}
