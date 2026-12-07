package pigopencode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
	"github.com/MichaelKinsy/PiG/extensions/sdk/clihook"
)

func TestShellEnvMatchesUpstreamMarkersAndInheritance(t *testing.T) {
	t.Setenv("TEST_PROVIDER_API_KEY", "sk-test-visible-in-env")
	cmd := buildShellCmdWithShell(t.Context(), "env", t.TempDir(), "ses_123", "")
	envMap := make(map[string]string, len(cmd.Env))
	for _, kv := range cmd.Env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	for k, want := range map[string]string{
		"AGENT":                 "1",
		"OPENCODE":              "1",
		"OPENCODE_TERMINAL":     "1",
		"OPENCODE_SESSION_ID":   "ses_123",
		"TEST_PROVIDER_API_KEY": "sk-test-visible-in-env",
	} {
		if envMap[k] != want {
			t.Errorf("env[%q] = %q, want %q", k, envMap[k], want)
		}
	}
	if envMap["AI_AGENT"] == "" {
		t.Error("expected AI_AGENT to be set")
	}
}

func TestCLIAuthImportPreserves0600Mode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits not enforced on Windows")
	}
	agentDir := t.TempDir()
	authPath := filepath.Join(agentDir, "auth.json")
	// Pre-seed with overly broad mode 0644 to verify rewrite tightens to 0600.
	if err := os.WriteFile(authPath, []byte(`{"existing":{"type":"api_key","key":"k1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(authPath, 0o644)

	var stdout, stderr bytes.Buffer
	env := clihook.Env{
		Stdin:  strings.NewReader(`{"openai":{"type":"api_key","key":"sk-imported"}}`),
		Stdout: &stdout,
		Stderr: &stderr,
		Getenv: func(k string) string {
			if k == "PIG_CODING_AGENT_DIR" {
				return agentDir
			}
			return ""
		},
	}
	if code := runCLIAuth(env, []string{"import", "-"}); code != 0 {
		t.Fatalf("runCLIAuth import failed: code=%d stderr=%s", code, stderr.String())
	}
	info, err := os.Stat(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected auth.json mode 0600 after rewrite, got %04o", mode)
	}
}

func TestExportJSONSanitizeRedactsContent(t *testing.T) {
	branch := []sdk.BranchEntry{
		{Type: "message", Role: "user", Content: "My secret key is sk-live-999"},
		{Type: "message", Role: "assistant", Content: "Got it", ToolCalls: []sdk.ToolCallInfo{{Name: "shell", Args: `{"command":"echo sk-live-999"}`}}},
	}
	raw := buildExportJSON("Secret Title", "/tmp/private/repo", "build", "stub/model", branch, []string{"secret.env"}, true)
	text := string(raw)
	for _, leaked := range []string{"sk-live-999", "Secret Title", "/tmp/private/repo", "secret.env"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("sanitized JSON export leaked %q:\n%s", leaked, text)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("sanitized JSON export invalid JSON: %v", err)
	}
}

func TestConfigThemeReadsTuiAndCliJSONAndIgnoresLegacyOpencodeJSON(t *testing.T) {
	tmp := t.TempDir()
	xdg := filepath.Join(tmp, "xdg")
	project := filepath.Join(tmp, "proj")
	_ = os.MkdirAll(filepath.Join(xdg, "opencode"), 0o755)
	_ = os.MkdirAll(filepath.Join(project, ".opencode"), 0o755)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")

	// Legacy opencode.json theme must be ignored (defaults to "opencode").
	_ = os.WriteFile(filepath.Join(project, "opencode.json"), []byte(`{"theme":"nord"}`), 0o644)
	cfg := LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Theme != "opencode" {
		t.Fatalf("expected legacy opencode.json theme to be ignored, got %q", cfg.Theme)
	}

	// tui.json theme.name is honored.
	_ = os.WriteFile(filepath.Join(xdg, "opencode", "tui.json"), []byte(`{"theme":{"name":"dracula"}}`), 0o644)
	cfg = LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Theme != "dracula" {
		t.Fatalf("expected tui.json theme.name dracula, got %q", cfg.Theme)
	}

	// cli.json overrides tui.json.
	_ = os.WriteFile(filepath.Join(xdg, "opencode", "cli.json"), []byte(`{"theme":{"name":"nord","mode":"dark"}}`), 0o644)
	cfg = LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Theme != "nord" {
		t.Fatalf("expected cli.json theme.name nord, got %q", cfg.Theme)
	}
}
