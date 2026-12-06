package pigopencode

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

// fakePiGHost speaks the PiG extension wire protocol over net.Pipe() so
// dropin_bridge_test.go exercises the real Extension() lifecycle end-to-end
// (OnSessionStart -> RegisterMcpServer, ModelRegistry().RegisterProvider, etc.).
type fakePiGHost struct {
	t      *testing.T
	conn   net.Conn
	done   chan error
	mu     sync.Mutex
	mcps   map[string]map[string]any
	provs  map[string]map[string]any
	calls  []string
	notes  []string
	regEvt map[string]int // event name -> handler_id
}

func startFakePiGHost(t *testing.T, ext *sdk.Extension, cwd string) *fakePiGHost {
	t.Helper()
	hostConn, extConn := net.Pipe()
	h := &fakePiGHost{
		t:      t,
		conn:   hostConn,
		done:   make(chan error, 1),
		mcps:   make(map[string]map[string]any),
		provs:  make(map[string]map[string]any),
		regEvt: make(map[string]int),
	}
	go func() {
		h.done <- ext.RunWithConn(extConn)
	}()

	// 1. Read initial "register" frame from extension.
	regEnv := h.readFrame()
	if regEnv["type"] != "register" {
		t.Fatalf("expected register frame, got %v", regEnv["type"])
	}
	if reg, ok := regEnv["register"].(map[string]any); ok {
		if handlers, ok := reg["handlers"].([]any); ok {
			for _, raw := range handlers {
				if hm, ok := raw.(map[string]any); ok {
					evt, _ := hm["event"].(string)
					idFloat, _ := hm["handler_id"].(float64)
					if evt != "" {
						h.regEvt[evt] = int(idFloat)
					}
				}
			}
		}
	}

	// 2. Send "ready" frame with cwd.
	h.writeFrame(map[string]any{
		"type": "ready",
		"ready": map[string]any{
			"cwd":    cwd,
			"mode":   "print",
			"width":  120,
			"height": 40,
		},
	})
	return h
}

func (h *fakePiGHost) writeFrame(v any) {
	h.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		h.t.Fatalf("marshal frame: %v", err)
	}
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, uint32(len(data)))
	_ = h.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := h.conn.Write(append(hdr, data...)); err != nil {
		h.t.Fatalf("write frame: %v", err)
	}
}

func (h *fakePiGHost) readFrame() map[string]any {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hdr [4]byte
	if _, err := io.ReadFull(h.conn, hdr[:]); err != nil {
		h.t.Fatalf("read frame header: %v", err)
	}
	size := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, size)
	if _, err := io.ReadFull(h.conn, buf); err != nil {
		h.t.Fatalf("read frame body: %v", err)
	}
	var env map[string]any
	if err := json.Unmarshal(buf, &env); err != nil {
		h.t.Fatalf("unmarshal frame: %v", err)
	}
	return env
}

// dispatchEvent sends an event request and handles all synchronous extension->host
// calls (registerMcpServer, registerProvider, setActiveTools, etc.) until the
// extension responds.
func (h *fakePiGHost) dispatchEvent(eventName string, args map[string]any) map[string]any {
	h.t.Helper()
	handlerID, ok := h.regEvt[eventName]
	if !ok {
		h.t.Fatalf("extension did not register handler for event %q", eventName)
	}
	reqID := "req-" + eventName
	h.writeFrame(map[string]any{
		"type": "request",
		"id":   reqID,
		"request": map[string]any{
			"method":     "event",
			"event":      eventName,
			"handler_id": handlerID,
			"args":       args,
		},
	})
	return h.pumpUntilResponse(reqID)
}

func (h *fakePiGHost) dispatchCommand(name, argStr string) map[string]any {
	h.t.Helper()
	reqID := "cmd-" + name
	h.writeFrame(map[string]any{
		"type": "request",
		"id":   reqID,
		"request": map[string]any{
			"method": "command",
			"tool":   name,
			"args":   argStr,
		},
	})
	return h.pumpUntilResponse(reqID)
}

func (h *fakePiGHost) pumpUntilResponse(reqID string) map[string]any {
	h.t.Helper()
	for {
		env := h.readFrame()
		typ, _ := env["type"].(string)
		switch typ {
		case "request_state", "widget_push":
			continue
		case "notify":
			if n, ok := env["notify"].(map[string]any); ok {
				method, _ := n["method"].(string)
				if method == "notify" {
					if a, ok := n["args"].(map[string]any); ok {
						if msg, _ := a["message"].(string); msg != "" {
							h.mu.Lock()
							h.notes = append(h.notes, msg)
							h.mu.Unlock()
						}
					}
				}
			}
		case "call":
			callID, _ := env["id"].(string)
			call, _ := env["call"].(map[string]any)
			method, _ := call["method"].(string)
			callArgs, _ := call["args"].(map[string]any)

			h.mu.Lock()
			h.calls = append(h.calls, method)
			var result any = map[string]any{}
			switch method {
			case "registerMcpServer":
				name, _ := callArgs["name"].(string)
				cfg, _ := callArgs["config"].(map[string]any)
				if name != "" {
					h.mcps[name] = cfg
				}
				servers := make([]map[string]any, 0, len(h.mcps))
				for k, v := range h.mcps {
					servers = append(servers, map[string]any{"name": k, "config": v})
				}
				result = map[string]any{"servers": servers}
			case "registerProvider":
				name, _ := callArgs["name"].(string)
				cfg, _ := callArgs["config"].(map[string]any)
				if name != "" {
					h.provs[name] = cfg
				}
				result = map[string]any{"ok": true}
			case "getRegisteredProviderIDs", "listProviders":
				result = []string{}
			case "notify", "ui.notify":
				if msg, _ := callArgs["message"].(string); msg != "" {
					h.notes = append(h.notes, msg)
				}
				result = map[string]any{"ok": true}
			default:
				result = map[string]any{"ok": true}
			}
			h.mu.Unlock()

			h.writeFrame(map[string]any{
				"type": "call_result",
				"id":   callID,
				"call_result": map[string]any{
					"result": result,
				},
			})
		case "response":
			if env["id"] == reqID {
				return env
			}
		}
	}
}

func (h *fakePiGHost) close() {
	h.writeFrame(map[string]any{
		"type":     "shutdown",
		"shutdown": map[string]any{"reason": "test_done"},
	})
	_ = h.conn.Close()
	select {
	case <-h.done:
	case <-time.After(3 * time.Second):
	}
}

// setupOpenCodeDropInFixture creates a realistic native OpenCode + Claude + Agents
// fixture layout in a temp directory and returns (homeDir, xdgConfigDir, xdgDataDir, projectDir).
func setupOpenCodeDropInFixture(t *testing.T) (string, string, string, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	xdgConfig := filepath.Join(home, ".config")
	xdgData := filepath.Join(home, ".local", "share")
	globalDir := filepath.Join(xdgConfig, "opencode")
	project := filepath.Join(root, "project")

	dirs := []string{
		globalDir,
		filepath.Join(home, ".claude", "skills", "claude-helper"),
		filepath.Join(home, ".agents", "skills", "agents-helper"),
		filepath.Join(xdgData, "opencode", "sessions"),
		filepath.Join(project, ".git"),
		filepath.Join(project, ".opencode", "agents"),
		filepath.Join(project, ".opencode", "commands"),
		filepath.Join(project, ".opencode", "skills", "my-skill"),
		filepath.Join(project, ".opencode", "plugins", "my-bridge-plugin", "skills", "plugin-skill"),
		filepath.Join(project, ".pig"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Global ~/.config/opencode/opencode.json
	globalJSON := `{
		"model": "anthropic/claude-sonnet-4-5",
		"theme": "dracula",
		"mcp": {
			"global-docs": {
				"type": "remote",
				"url": "https://docs.example.test/mcp"
			}
		},
		"provider": {
			"custom-llm": {
				"api": "openai-completions",
				"options": {
					"baseURL": "https://llm.example.test/v1",
					"apiKey": "sk-test-token"
				},
				"models": {
					"my-coder": {
						"id": "my-coder",
						"name": "My Coder",
						"limit": { "context": 128000, "output": 8192 }
					}
				}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(globalDir, "opencode.json"), []byte(globalJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "AGENTS.md"), []byte("Global OpenCode rules."), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project .opencode/opencode.json
	projectJSON := `{
		"theme": "tokyonight",
		"mcp": {
			"project-fs": {
				"type": "local",
				"command": ["npx", "-y", "@modelcontextprotocol/server-filesystem", "."]
			}
		},
		"plugins": ["@acme/opencode-notify"]
	}`
	if err := os.WriteFile(filepath.Join(project, ".opencode", "opencode.json"), []byte(projectJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project .opencode/agents/reviewer.md
	reviewerMD := "---\ndescription: Code review specialist\nmode: primary\n---\nReview diffs carefully for bugs.\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "agents", "reviewer.md"), []byte(reviewerMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project .opencode/commands/review.md
	reviewCmdMD := "---\ndescription: Run reviewer checklist\nagent: reviewer\n---\nReview $ARGUMENTS thoroughly.\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "commands", "review.md"), []byte(reviewCmdMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project .opencode/skills/my-skill/SKILL.md
	mySkillMD := "---\nname: my-skill\ndescription: Project skill from .opencode/skills\n---\nFollow project conventions.\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "skills", "my-skill", "SKILL.md"), []byte(mySkillMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Native plugin with manifest + skill in .opencode/plugins/my-bridge-plugin/
	pluginManifestJSON := `{
		"name": "my-bridge-plugin",
		"description": "Manifest-bridged OpenCode plugin",
		"mcp": {
			"plugin-mcp": {
				"type": "remote",
				"url": "https://plugin.example.test/mcp"
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(project, ".opencode", "plugins", "my-bridge-plugin", "plugin.json"), []byte(pluginManifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginSkillMD := "---\nname: plugin-skill\ndescription: Skill provided by native plugin\n---\nUse plugin workflow.\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "plugins", "my-bridge-plugin", "skills", "plugin-skill", "SKILL.md"), []byte(pluginSkillMD), 0o644); err != nil {
		t.Fatal(err)
	}
	// Standalone JS/TS plugin script in .opencode/plugins/
	if err := os.WriteFile(filepath.Join(project, ".opencode", "plugins", "custom-hook.ts"), []byte("export default () => {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// ~/.claude/skills & ~/.agents/skills
	claudeSkillMD := "---\nname: claude-helper\ndescription: Skill from ~/.claude/skills\n---\nClaude skill body.\n"
	if err := os.WriteFile(filepath.Join(home, ".claude", "skills", "claude-helper", "SKILL.md"), []byte(claudeSkillMD), 0o644); err != nil {
		t.Fatal(err)
	}
	agentsSkillMD := "---\nname: agents-helper\ndescription: Skill from ~/.agents/skills\n---\nAgents skill body.\n"
	if err := os.WriteFile(filepath.Join(home, ".agents", "skills", "agents-helper", "SKILL.md"), []byte(agentsSkillMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Upstream OpenCode session in ~/.local/share/opencode/sessions/
	sessionLine := `{"role":"user","content":"hello from upstream opencode","created":"2026-01-02T03:04:05Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(xdgData, "opencode", "sessions", "ses-upstream-1.jsonl"), []byte(sessionLine), 0o644); err != nil {
		t.Fatal(err)
	}

	// PiG-native sentinel file under project/.pig to ensure drop-in opt-out leaves PiG untouched.
	if err := os.WriteFile(filepath.Join(project, ".pig", "settings.json"), []byte(`{"purePig":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	return home, xdgConfig, xdgData, project
}

func setDropInTestEnv(t *testing.T, home, xdgConfig, xdgData string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("XDG_DATA_HOME", xdgData)
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_PERMISSION", "")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")
	t.Setenv("PIG_DISABLE_HARNESS_DISCOVERY", "")
	t.Setenv("OPENCODE_DISABLE_DROPIN", "")
}

func TestDropInDefaultOnBridgesToPiG(t *testing.T) {
	home, xdgConfig, xdgData, project := setupOpenCodeDropInFixture(t)
	setDropInTestEnv(t, home, xdgConfig, xdgData)

	// 1. Verify config discovery directly.
	cfg := LoadOpenCodeConfig(project)
	if cfg.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("expected global model, got %q", cfg.Model)
	}
	if cfg.Theme != "tokyonight" {
		t.Fatalf("expected project theme override tokyonight, got %q", cfg.Theme)
	}
	if _, ok := cfg.CustomAgents["reviewer"]; !ok {
		t.Fatalf("expected .opencode/agents/reviewer.md to be discovered")
	}
	if _, ok := cfg.CustomCommands["review"]; !ok {
		t.Fatalf("expected .opencode/commands/review.md to be discovered")
	}
	for _, wantSkill := range []string{"my-skill", "plugin-skill", "claude-helper", "agents-helper"} {
		if _, ok := cfg.DiscoveredSkills[wantSkill]; !ok {
			t.Fatalf("expected skill %q to be discovered; got %v", wantSkill, cfg.DiscoveredSkills)
		}
	}
	for _, wantMCP := range []string{"global-docs", "project-fs", "plugin-mcp"} {
		if _, ok := cfg.MCP[wantMCP]; !ok {
			t.Fatalf("expected MCP server %q to be discovered", wantMCP)
		}
	}
	if _, ok := cfg.Provider["custom-llm"]; !ok {
		t.Fatalf("expected custom provider custom-llm to be discovered")
	}
	if len(cfg.DiscoveredPlugins) < 3 {
		t.Fatalf("expected >=3 discovered plugins (manifest dir, script, configured), got %+v", cfg.DiscoveredPlugins)
	}
	if sessions := discoverUpstreamOpenCodeSessions(); len(sessions) == 0 {
		t.Fatalf("expected upstream OpenCode session to be discovered by default")
	}

	// 2. Verify end-to-end PiG SDK bridging over the wire via Extension() + OnSessionStart.
	ext := Extension()
	host := startFakePiGHost(t, ext, project)
	defer host.close()

	host.dispatchEvent(sdk.EventSessionStart, map[string]any{})

	host.mu.Lock()
	defer host.mu.Unlock()

	for _, wantMCP := range []string{"global-docs", "project-fs", "plugin-mcp"} {
		if _, ok := host.mcps[wantMCP]; !ok {
			t.Fatalf("expected RegisterMcpServer call for %q; got %v", wantMCP, host.mcps)
		}
	}
	if gotURL := host.mcps["global-docs"]["url"]; gotURL != "https://docs.example.test/mcp" {
		t.Fatalf("unexpected global-docs MCP url: %v", gotURL)
	}
	if gotCmd := host.mcps["project-fs"]["command"]; gotCmd != "npx" {
		t.Fatalf("unexpected project-fs MCP command: %v", gotCmd)
	}

	provCfg, ok := host.provs["custom-llm"]
	if !ok {
		t.Fatalf("expected RegisterProvider call for custom-llm; got %v", host.provs)
	}
	if provCfg["baseUrl"] != "https://llm.example.test/v1" {
		t.Fatalf("unexpected provider baseUrl: %v", provCfg["baseUrl"])
	}

	// 3. Verify /plugins surfaces bridged manifest plugins and script/npm plugins clearly.
	host.mu.Unlock()
	host.dispatchCommand("plugins", "")
	host.mu.Lock()

	joinedNotes := strings.Join(host.notes, "\n")
	for _, wantSubstr := range []string{"my-bridge-plugin", "mcp(+1)", "custom-hook", "@acme/opencode-notify"} {
		if !strings.Contains(joinedNotes, wantSubstr) {
			t.Fatalf("expected /plugins output to mention %q; got:\n%s", wantSubstr, joinedNotes)
		}
	}
}

func TestDisableProjectConfigKeepsGlobal(t *testing.T) {
	home, xdgConfig, xdgData, project := setupOpenCodeDropInFixture(t)
	setDropInTestEnv(t, home, xdgConfig, xdgData)
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "1")

	cfg := LoadOpenCodeConfig(project)
	// Global config stays active.
	if cfg.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("expected global model to remain loaded, got %q", cfg.Model)
	}
	if cfg.Theme != "dracula" {
		t.Fatalf("expected global theme dracula (project override suppressed), got %q", cfg.Theme)
	}
	if _, ok := cfg.MCP["global-docs"]; !ok {
		t.Fatalf("expected global MCP server global-docs to remain loaded")
	}
	if _, ok := cfg.Provider["custom-llm"]; !ok {
		t.Fatalf("expected global custom provider to remain loaded")
	}
	if _, ok := cfg.DiscoveredSkills["claude-helper"]; !ok {
		t.Fatalf("expected global ~/.claude/skills to remain loaded")
	}

	// Project .opencode/ resources are suppressed.
	if _, ok := cfg.MCP["project-fs"]; ok {
		t.Fatalf("expected project MCP server project-fs to be suppressed")
	}
	if _, ok := cfg.MCP["plugin-mcp"]; ok {
		t.Fatalf("expected project plugin MCP server plugin-mcp to be suppressed")
	}
	if _, ok := cfg.CustomAgents["reviewer"]; ok {
		t.Fatalf("expected project agent reviewer to be suppressed")
	}
	if _, ok := cfg.CustomCommands["review"]; ok {
		t.Fatalf("expected project command review to be suppressed")
	}
	if _, ok := cfg.DiscoveredSkills["my-skill"]; ok {
		t.Fatalf("expected project skill my-skill to be suppressed")
	}
}

func TestPurePiGOptOutSuppressesAllNativeDropInDiscovery(t *testing.T) {
	cases := []struct {
		name   string
		envKey string
		envVal string
	}{
		{name: "PIG_DISABLE_HARNESS_DISCOVERY=1", envKey: "PIG_DISABLE_HARNESS_DISCOVERY", envVal: "1"},
		{name: "PIG_DISABLE_HARNESS_DISCOVERY=true", envKey: "PIG_DISABLE_HARNESS_DISCOVERY", envVal: "true"},
		{name: "OPENCODE_DISABLE_DROPIN=1", envKey: "OPENCODE_DISABLE_DROPIN", envVal: "1"},
		{name: "OPENCODE_DISABLE_DROPIN=yes", envKey: "OPENCODE_DISABLE_DROPIN", envVal: "yes"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, xdgConfig, xdgData, project := setupOpenCodeDropInFixture(t)
			setDropInTestEnv(t, home, xdgConfig, xdgData)
			t.Setenv(tc.envKey, tc.envVal)

			cfg := LoadOpenCodeConfig(project)
			if len(cfg.LoadedFiles) != 0 {
				t.Fatalf("expected no native config files loaded, got %v", cfg.LoadedFiles)
			}
			if cfg.Model != "" {
				t.Fatalf("expected empty model, got %q", cfg.Model)
			}
			if cfg.Theme != "opencode" {
				t.Fatalf("expected default theme opencode, got %q", cfg.Theme)
			}
			if len(cfg.MCP) != 0 {
				t.Fatalf("expected no native MCP servers discovered, got %v", cfg.MCP)
			}
			if len(cfg.Provider) != 0 || len(cfg.Providers) != 0 {
				t.Fatalf("expected no native providers discovered, got %v / %v", cfg.Provider, cfg.Providers)
			}
			if len(cfg.CustomAgents) != 0 {
				t.Fatalf("expected no native agents discovered, got %v", cfg.CustomAgents)
			}
			if len(cfg.CustomCommands) != 0 {
				t.Fatalf("expected no native commands discovered, got %v", cfg.CustomCommands)
			}
			if len(cfg.DiscoveredSkills) != 0 {
				t.Fatalf("expected no native skills (~/.config/opencode, .opencode, ~/.claude, ~/.agents), got %v", cfg.DiscoveredSkills)
			}
			if len(cfg.DiscoveredPlugins) != 0 {
				t.Fatalf("expected no native plugins discovered, got %v", cfg.DiscoveredPlugins)
			}
			if len(cfg.InstructionFiles) != 0 {
				t.Fatalf("expected no native instruction files discovered, got %v", cfg.InstructionFiles)
			}
			if sessions := discoverUpstreamOpenCodeSessions(); len(sessions) != 0 {
				t.Fatalf("expected no upstream OpenCode sessions discovered, got %d", len(sessions))
			}

			// Upward AGENTS.md / CLAUDE.md discovery is also suppressed.
			st := newRuntimeState(project)
			if reminder := st.discoverUpwardAgentsMD(filepath.Join(project, "sub", "file.go"), project); reminder != "" {
				t.Fatalf("expected upward instruction discovery to be suppressed, got %q", reminder)
			}

			// Verify end-to-end PiG SDK lifecycle registers ZERO native MCP servers or providers.
			ext := Extension()
			host := startFakePiGHost(t, ext, project)
			defer host.close()

			host.dispatchEvent(sdk.EventSessionStart, map[string]any{})
			host.dispatchCommand("plugins", "")

			host.mu.Lock()
			defer host.mu.Unlock()

			if len(host.mcps) != 0 {
				t.Fatalf("expected zero RegisterMcpServer calls under opt-out, got %v", host.mcps)
			}
			if len(host.provs) != 0 {
				t.Fatalf("expected zero RegisterProvider calls under opt-out, got %v", host.provs)
			}
			if !strings.Contains(strings.Join(host.notes, "\n"), "disabled") {
				t.Fatalf("expected /plugins to report native drop-in discovery disabled; got %v", host.notes)
			}

			// Verify PiG-native .pig directory remains completely intact.
			if _, err := os.Stat(filepath.Join(project, ".pig", "settings.json")); err != nil {
				t.Fatalf("expected PiG-native .pig/settings.json to remain intact: %v", err)
			}
		})
	}
}
