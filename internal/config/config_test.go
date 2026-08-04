package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRuntimeConfigMergesSettingsAndEnv(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	clearRuntimeEnv(t)
	t.Setenv("HOME", home)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token")

	mycodeDir := filepath.Join(home, ".mycode")
	if err := os.MkdirAll(mycodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mycodeDir, "settings.json"), []byte(`{
		"model": "claude-test",
		"env": {"ANTHROPIC_BASE_URL": "https://example.test"}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".mcp.json"), []byte(`{
		"mcpServers": {"fs": {"command": "npx", "args": ["server"]}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	runtime, err := LoadRuntime(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Model != "claude-test" || runtime.BaseURL != "https://example.test" {
		t.Fatalf("unexpected runtime: %#v", runtime)
	}
	if runtime.RouterModel != "claude-test" {
		t.Fatalf("router model should default to main model, got %q", runtime.RouterModel)
	}
	if runtime.AuthToken != "env-token" {
		t.Fatalf("expected env auth token, got %q", runtime.AuthToken)
	}
	if runtime.MCPServers["fs"].Command != "npx" {
		t.Fatalf("project MCP config not loaded: %#v", runtime.MCPServers)
	}
}

func TestLoadRuntimeSupportsOpenAIProvider(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	clearRuntimeEnv(t)
	t.Setenv("HOME", home)
	t.Setenv("OPENAI_API_KEY", "openai-key")

	mycodeDir := filepath.Join(home, ".mycode")
	if err := os.MkdirAll(mycodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mycodeDir, "settings.json"), []byte(`{
			"provider": "openai",
			"model": "gpt-test",
			"routerModel": "gpt-router-test",
			"env": {"OPENAI_BASE_URL": "https://openai.example.test"}
		}`), 0o644); err != nil {
		t.Fatal(err)
	}

	runtime, err := LoadRuntime(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Provider != "openai" || runtime.Model != "gpt-test" || runtime.RouterModel != "gpt-router-test" || runtime.BaseURL != "https://openai.example.test" || runtime.APIKey != "openai-key" {
		t.Fatalf("unexpected openai runtime: %#v", runtime)
	}
}

func TestLoadRuntimeSupportsOpenAICompatibleProvider(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	clearRuntimeEnv(t)
	t.Setenv("HOME", home)
	t.Setenv("MYCODE_PROVIDER", " OpenAI-Compatible ")
	t.Setenv("OPENAI_MODEL", "compatible-model")
	t.Setenv("OPENAI_BASE_URL", "https://compatible.example.test")
	t.Setenv("OPENAI_API_KEY", "compatible-key")

	runtime, err := LoadRuntime(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Provider != "openai-compatible" ||
		runtime.Model != "compatible-model" ||
		runtime.BaseURL != "https://compatible.example.test" ||
		runtime.APIKey != "compatible-key" {
		t.Fatalf("unexpected openai-compatible runtime: %#v", runtime)
	}
}

func TestLoadRuntimeInfersOpenAIProviderFromEnvSettings(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	clearRuntimeEnv(t)
	t.Setenv("HOME", home)

	mycodeDir := filepath.Join(home, ".mycode")
	if err := os.MkdirAll(mycodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mycodeDir, "settings.json"), []byte(`{
		"env": {
			"OPENAI_MODEL": "gpt-env",
			"OPENAI_BASE_URL": "https://openai.env.test",
			"OPENAI_API_KEY": "openai-env-key"
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	runtime, err := LoadRuntime(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Provider != "openai" || runtime.Model != "gpt-env" || runtime.BaseURL != "https://openai.env.test" || runtime.APIKey != "openai-env-key" {
		t.Fatalf("unexpected inferred openai runtime: %#v", runtime)
	}
}

func TestLoadRuntimeInfersAnthropicProviderFromClaudeEnvSettings(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	clearRuntimeEnv(t)
	t.Setenv("HOME", home)

	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{
		"env": {
			"ANTHROPIC_MODEL": "claude-env",
			"ANTHROPIC_BASE_URL": "https://anthropic.env.test",
			"ANTHROPIC_AUTH_TOKEN": "anthropic-env-token"
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	runtime, err := LoadRuntime(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Provider != "anthropic" || runtime.Model != "claude-env" || runtime.BaseURL != "https://anthropic.env.test" || runtime.AuthToken != "anthropic-env-token" {
		t.Fatalf("unexpected inferred anthropic runtime: %#v", runtime)
	}
}

func clearRuntimeEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"MYCODE_PROVIDER",
		"MYCODE_MODEL",
		"MYCODE_ROUTER_MODEL",
		"MYCODE_MAX_OUTPUT_TOKENS",
		"OPENAI_AUTH_TOKEN",
		"OPENAI_API_KEY",
		"OPENAI_MODEL",
		"OPENAI_BASE_URL",
		"ANTHROPIC_AUTH_TOKEN",
		"ANTHROPIC_API_KEY",
		"ANTHROPIC_MODEL",
		"ANTHROPIC_BASE_URL",
	} {
		value, existed := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}
