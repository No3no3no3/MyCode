package prompt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mycode/internal/tools"
)

func TestBuildIncludesMCPAndClaudeFiles(t *testing.T) {
	cwd := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "CLAUDE.md"), []byte("Project rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "CLAUDE.md"), []byte("Global rule"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := Build(context.Background(), Args{
		CWD:               cwd,
		Home:              home,
		PermissionSummary: []string{"cwd: " + cwd},
		MCPServers:        []tools.MCPServerSummary{{Name: "fs", Status: "connected", ToolCount: 2}},
	})

	for _, want := range []string{"You are mycode", "fs: connected", "Global rule", "Project rule"} {
		if !strings.Contains(got, want) {
			t.Fatalf("prompt missing %q:\n%s", want, got)
		}
	}
}

func TestBuildIncludesCoreAgentBehaviorRules(t *testing.T) {
	now := time.Date(2026, time.August, 16, 9, 30, 0, 0, time.FixedZone("CST", 8*60*60))
	out := Build(context.Background(), Args{CWD: t.TempDir(), Now: now})
	for _, want := range []string{
		"terminal coding and project-knowledge assistant",
		"For explanation, review, diagnosis, or status requests",
		"Session start date and time: 2026-08-16T09:30:00+08:00",
		"Timezone: CST",
		"If a missing preference would materially change the result",
		"When using read_file, pay attention to the header fields",
		"search_knowledge",
		"commit_knowledge_proposal only when the user explicitly asks",
		"Agent turn-control protocol",
		"Do not stop after a <progress> update",
		"Prefer <final> for complete answers",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("prompt missing %q:\n%s", want, out)
		}
	}
}
