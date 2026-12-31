package pigopencode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ToolOutputConfig holds output truncation limits for tool responses.
type ToolOutputConfig struct {
	MaxBytes int `json:"max_bytes,omitempty"`
	MaxLines int `json:"max_lines,omitempty"`
}

// SkillsConfig holds extra skill discovery paths.
type SkillsConfig struct {
	Paths []string `json:"paths,omitempty"`
}

// AgentConfig holds per-agent configuration overrides from opencode.json or markdown frontmatter.
type AgentConfig struct {
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Mode        string          `json:"mode,omitempty"` // "primary", "subagent", "all"
	Model       string          `json:"-"`
	ModelSel    ModelSelection  `json:"-"`
	Request     *RequestOverlay `json:"request,omitempty"`
	Prompt      string          `json:"prompt,omitempty"`
	System      string          `json:"system,omitempty"`
	Permission  any             `json:"permission,omitempty"`
	Permissions any             `json:"permissions,omitempty"`
	Color       string          `json:"color,omitempty"`
	Hidden      bool            `json:"hidden,omitempty"`
	Disabled    bool            `json:"disabled,omitempty"`
	Steps       int             `json:"steps,omitempty"`
	Temperature *float64        `json:"temperature,omitempty"`
	TopP        *float64        `json:"top_p,omitempty"`
	SourcePath  string          `json:"-"`
}

// UnmarshalJSON decodes AgentConfig supporting ConfigModel.Selection for `model` and
// silently dropping invalid non-#RRGGBB `color` values.
func (a *AgentConfig) UnmarshalJSON(data []byte) error {
	type alias AgentConfig
	var aux struct {
		*alias
		RawModel json.RawMessage `json:"model,omitempty"`
		Disable  bool            `json:"disable,omitempty"`
	}
	aux.alias = (*alias)(a)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.Disable {
		a.Disabled = true
	}
	if len(aux.RawModel) > 0 {
		if ms, err := ParseModelSelection(aux.RawModel); err == nil {
			a.ModelSel = ms
			a.Model = ms.String()
		}
	}
	a.Color = SanitizeHexColor(a.Color)
	if a.Steps < 0 {
		a.Steps = 0
	}
	return nil
}

// CommandConfig holds an inline custom command declared in opencode.json (`command` / `commands`).
type CommandConfig struct {
	Template    string         `json:"template,omitempty"`
	Description string         `json:"description,omitempty"`
	Agent       string         `json:"agent,omitempty"`
	Model       string         `json:"-"`
	ModelSel    ModelSelection `json:"-"`
	Subtask     bool           `json:"subtask,omitempty"`
	Subagent    bool           `json:"subagent,omitempty"`
}

func (c *CommandConfig) UnmarshalJSON(data []byte) error {
	type alias CommandConfig
	var aux struct {
		*alias
		RawModel json.RawMessage `json:"model,omitempty"`
	}
	aux.alias = (*alias)(c)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if len(aux.RawModel) > 0 {
		if ms, err := ParseModelSelection(aux.RawModel); err == nil {
			c.ModelSel = ms
			c.Model = ms.String()
		}
	}
	if c.Subagent {
		c.Subtask = true
	}
	return nil
}

// ProviderModelLimit holds context/input/output token limits for a custom provider model.
type ProviderModelLimit struct {
	Context int `json:"context,omitempty"`
	Input   int `json:"input,omitempty"`
	Output  int `json:"output,omitempty"`
}

// ProviderModelEntry holds a model entry inside a custom provider declaration.
type ProviderModelEntry struct {
	ID            string               `json:"id,omitempty"`
	ModelID       string               `json:"modelID,omitempty"`
	Name          string               `json:"name,omitempty"`
	Type          string               `json:"type,omitempty"`
	Family        string               `json:"family,omitempty"`
	ReleaseDate   string               `json:"releaseDate,omitempty"`
	Package       string               `json:"package,omitempty"`
	Compatibility *ModelCompatibility  `json:"compatibility,omitempty"`
	Capabilities  *ModelCapabilities   `json:"capabilities,omitempty"`
	Settings      map[string]any       `json:"settings,omitempty"`
	Headers       map[string]string    `json:"headers,omitempty"`
	Body          map[string]any       `json:"body,omitempty"`
	Variants      []ModelVariantConfig `json:"variants,omitempty"`
	Cost          ModelCostList        `json:"cost,omitempty"`
	Disabled      bool                 `json:"disabled,omitempty"`
	Limit         ProviderModelLimit   `json:"limit,omitempty"`
	Reasoning     bool                 `json:"reasoning,omitempty"`
}

// ProviderOptions holds transport/auth options for a custom provider.
type ProviderOptions struct {
	BaseURL string            `json:"baseURL,omitempty"`
	APIKey  string            `json:"apiKey,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// ProviderEntry holds a provider declaration from opencode.json (`provider` / `providers`).
type ProviderEntry struct {
	Name          string                        `json:"name,omitempty"`
	Canonical     string                        `json:"canonical,omitempty"`
	Env           []string                      `json:"env,omitempty"`
	NPM           string                        `json:"npm,omitempty"`
	Package       string                        `json:"package,omitempty"`
	API           string                        `json:"api,omitempty"`
	Compatibility *ProviderCompatibility        `json:"compatibility,omitempty"`
	Settings      map[string]any                `json:"settings,omitempty"`
	Headers       map[string]string             `json:"headers,omitempty"`
	Body          map[string]any                `json:"body,omitempty"`
	Options       ProviderOptions               `json:"options,omitempty"`
	Models        map[string]ProviderModelEntry `json:"models,omitempty"`
}

// CLIConfig holds read-only preferences from cli.json / tui.json (theme, keybinds).
// Upstream v2 (packages/cli/src/config/config.ts:31, migrate.ts:100, tui/src/config/index.tsx:71-78)
// stores theme as `{ "name": "...", "mode": "..." }` in cli.json (or legacy string in tui.json).
type CLIConfig struct {
	Theme    json.RawMessage   `json:"theme,omitempty"`
	Keybinds map[string]string `json:"keybinds,omitempty"`
}

// CommandDef holds a discovered custom slash command from .opencode/commands/*.md or config.
type CommandDef struct {
	Name        string
	Description string
	Agent       string
	Model       string
	ModelSel    ModelSelection
	Subtask     bool
	Subagent    bool
	Template    string
	SourcePath  string
}

// SkillDef holds a discovered skill from SKILL.md.
type SkillDef struct {
	Name        string
	Description string
	Content     string
	BaseDir     string
	SourcePath  string
}

// PluginDef holds a discovered native OpenCode plugin from .opencode/plugins/ or opencode.json.
type PluginDef struct {
	Name       string   `json:"name"`
	SourcePath string   `json:"source_path,omitempty"`
	Kind       string   `json:"kind,omitempty"` // "configured", "manifest", "script"
	Bridged    []string `json:"bridged,omitempty"`
	Notes      string   `json:"notes,omitempty"`
}

// pluginManifest is the optional JSON manifest a native OpenCode plugin directory
// or file can provide (plugin.json / manifest.json / opencode-plugin.json) so
// pig-opencode can bridge its MCP servers, skills, agents, commands, and providers.
type pluginManifest struct {
	Name        string                     `json:"name,omitempty"`
	Description string                     `json:"description,omitempty"`
	MCP         map[string]MCPServerConfig `json:"mcp,omitempty"`
	MCPServers  map[string]MCPServerConfig `json:"mcpServers,omitempty"`
	Skills      SkillsConfig               `json:"skills,omitempty"`
	SkillPaths  []string                   `json:"skill_paths,omitempty"`
	Agent       map[string]*AgentConfig    `json:"agent,omitempty"`
	Agents      map[string]*AgentConfig    `json:"agents,omitempty"`
	Command     map[string]*CommandConfig  `json:"command,omitempty"`
	Commands    map[string]*CommandConfig  `json:"commands,omitempty"`
	Provider    map[string]*ProviderEntry  `json:"provider,omitempty"`
	Providers   map[string]*ProviderEntry  `json:"providers,omitempty"`
	Tools       []string                   `json:"tools,omitempty"`
}

// MCPServerConfig holds an MCP server declaration from opencode.json.
type MCPServerConfig struct {
	Type        string            `json:"type,omitempty"` // "local" or "remote"
	Command     []string          `json:"command,omitempty"`
	URL         string            `json:"url,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     *bool             `json:"enabled,omitempty"`
	Disabled    bool              `json:"disabled,omitempty"`
	CodeMode    *bool             `json:"codemode,omitempty"`
	Timeout     int               `json:"-"`
	Timeouts    MCPTimeoutConfig  `json:"-"`
	Protocol    string            `json:"protocol,omitempty"`
	Pool        bool              `json:"pool,omitempty"`
	OAuth       *MCPOAuthConfig   `json:"oauth,omitempty"`
	Args        []string          `json:"args,omitempty"`
}

func (m *MCPServerConfig) UnmarshalJSON(data []byte) error {
	type alias MCPServerConfig
	var aux struct {
		*alias
		RawTimeout json.RawMessage `json:"timeout,omitempty"`
	}
	aux.alias = (*alias)(m)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if len(aux.RawTimeout) > 0 {
		var tc MCPTimeoutConfig
		if err := json.Unmarshal(aux.RawTimeout, &tc); err == nil {
			m.Timeouts = tc
			if tc.Execution > 0 {
				m.Timeout = tc.Execution
			} else if tc.Startup > 0 {
				m.Timeout = tc.Startup
			} else if tc.Catalog > 0 {
				m.Timeout = tc.Catalog
			}
		}
	}
	return nil
}

// FormatterConfig holds an optional post-edit auto-formatter configuration.
type FormatterConfig struct {
	Command     []string          `json:"command,omitempty"`
	Extensions  []string          `json:"extensions,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Disabled    bool              `json:"disabled,omitempty"`
}

// WebsearchConfig holds optional websearch provider settings.
type WebsearchConfig struct {
	Disabled bool   `json:"-"`
	Provider string `json:"provider,omitempty"` // random, exa, firecrawl, brave, tavily, parallel, tinyfish, ddg
	APIKey   string `json:"api_key,omitempty"`
	BaseURL  string `json:"base_url,omitempty"`
}

// WorktreeConfig holds optional git worktree defaults.
type WorktreeConfig struct {
	Directory  string `json:"directory,omitempty"`
	BaseDir    string `json:"base_dir,omitempty"`
	AutoCreate bool   `json:"auto_create,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
}

// WatcherConfig holds file watcher / search ignore patterns.
type WatcherConfig struct {
	Ignore []string `json:"ignore,omitempty"`
}

// ReferenceConfig describes an external reference repo/path/URL surfaced in the prompt.
type ReferenceConfig struct {
	Name        string `json:"name,omitempty"`
	Path        string `json:"path,omitempty"`
	URL         string `json:"url,omitempty"`
	Repository  string `json:"repository,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Description string `json:"description,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
}

// OpenCodeConfig is the merged read-only OpenCode configuration (supports both v1 and v2.4.3 keys).
type OpenCodeConfig struct {
	Model             string                     `json:"-"`
	ModelSel          ModelSelection             `json:"-"`
	SmallModel        string                     `json:"-"`
	SmallModelSel     ModelSelection             `json:"-"`
	Theme             string                     `json:"theme,omitempty"`
	DefaultAgent      string                     `json:"default_agent,omitempty"`
	Shell             string                     `json:"shell,omitempty"`
	Claude            *bool                      `json:"claude,omitempty"`
	Instructions      []string                   `json:"instructions,omitempty"`
	Permission        any                        `json:"permission,omitempty"`  // v1 string or map[string]any
	Permissions       any                        `json:"permissions,omitempty"` // v2 array of {action,resource,effect} or map
	Agent             map[string]*AgentConfig    `json:"agent,omitempty"`       // v1 singular
	Agents            map[string]*AgentConfig    `json:"agents,omitempty"`      // v2 plural
	Command           map[string]*CommandConfig  `json:"command,omitempty"`     // v1 singular
	Commands          map[string]*CommandConfig  `json:"commands,omitempty"`    // v2 plural
	Provider          map[string]*ProviderEntry  `json:"provider,omitempty"`    // v1 singular
	Providers         map[string]*ProviderEntry  `json:"providers,omitempty"`   // v2 plural
	Plugin            []string                   `json:"plugin,omitempty"`      // v1 singular
	Plugins           []string                   `json:"plugins,omitempty"`     // v2 plural
	Experimental      map[string]any             `json:"experimental,omitempty"`
	Automations       map[string]any             `json:"automations,omitempty"`
	Compaction        CompactionConfig           `json:"compaction,omitempty"`
	MCP               map[string]MCPServerConfig `json:"mcp,omitempty"`
	ToolOutput        ToolOutputConfig           `json:"tool_output,omitempty"`
	Skills            SkillsConfig               `json:"skills,omitempty"`
	Keybinds          map[string]string          `json:"keybinds,omitempty"`
	Timezone          string                     `json:"timezone,omitempty"`
	Username          string                     `json:"username,omitempty"`
	Formatter         map[string]FormatterConfig `json:"-"`
	FormatterDisabled bool                       `json:"-"`
	Websearch         WebsearchConfig            `json:"-"`
	Snapshots         *bool                      `json:"snapshots,omitempty"`
	Worktree          WorktreeConfig             `json:"worktree,omitempty"`
	Policies          any                        `json:"policies,omitempty"`
	Watcher           WatcherConfig              `json:"watcher,omitempty"`
	References        []ReferenceConfig          `json:"-"`
	LSP               map[string]any             `json:"-"`
	LSPServers        map[string]LSPServerConfig `json:"-"`
	LSPDisabled       bool                       `json:"-"`

	Cwd                string                   `json:"-"`
	ManagedPolicies    []ManagedPolicyStatement `json:"-"`
	MCPTimeout         int                      `json:"-"`
	MCPTimeouts        MCPTimeoutConfig         `json:"-"`
	DisabledAgents     map[string]bool          `json:"-"`
	NormalizationDiags []string                 `json:"-"`
	// Runtime discovery metadata (never written back to disk).
	LoadedFiles       []string               `json:"-"`
	Warnings          []string               `json:"-"`
	PermissionRules   []PermissionRule       `json:"-"`
	PolicyRules       []PermissionRule       `json:"-"`
	CustomAgents      map[string]AgentConfig `json:"-"`
	CustomCommands    map[string]CommandDef  `json:"-"`
	DiscoveredSkills  map[string]SkillDef    `json:"-"`
	InstructionFiles  []InstructionFile      `json:"-"`
	DiscoveredPlugins []PluginDef            `json:"-"`
	ConfigReferences  []string               `json:"-"`
}

// InstructionFile is a discovered instruction file (AGENTS.md, CLAUDE.md, etc.).
type InstructionFile struct {
	Path    string
	Content string
}

// StripJSONC strips // line comments, /* */ block comments, and trailing commas
// before } or ] while preserving string literals verbatim.
func StripJSONC(input []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(input))

	inString := false
	escaped := false
	inLineComment := false
	inBlockComment := false

	for i := 0; i < len(input); i++ {
		c := input[i]

		if inLineComment {
			if c == '\n' {
				inLineComment = false
				out.WriteByte(c)
			}
			continue
		}
		if inBlockComment {
			if c == '*' && i+1 < len(input) && input[i+1] == '/' {
				inBlockComment = false
				i++
			} else if c == '\n' {
				out.WriteByte('\n')
			}
			continue
		}
		if inString {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}

		if c == '"' {
			inString = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(input) {
			if input[i+1] == '/' {
				inLineComment = true
				i++
				continue
			}
			if input[i+1] == '*' {
				inBlockComment = true
				i++
				continue
			}
		}
		out.WriteByte(c)
	}

	// Second pass: remove trailing commas before '}' or ']'.
	cleaned := out.Bytes()
	var final bytes.Buffer
	final.Grow(len(cleaned))
	inString = false
	escaped = false
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		if inString {
			final.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			final.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(cleaned) && (cleaned[j] == ' ' || cleaned[j] == '\t' || cleaned[j] == '\r' || cleaned[j] == '\n') {
				j++
			}
			if j < len(cleaned) && (cleaned[j] == '}' || cleaned[j] == ']') {
				continue
			}
		}
		final.WriteByte(c)
	}
	return final.Bytes()
}

var (
	configEnvVarRE  = regexp.MustCompile(`\{env:([^}]+)\}`)
	configFileVarRE = regexp.MustCompile(`\{file:([^}]+)\}`)
)

// SubstituteConfigVariables implements upstream ConfigVariable.substitute
// (packages/core/src/config/variable.ts):
//   - `{env:VAR}` across the entire config document, with automatic JSON-escaping
//     fallback when raw substitution breaks JSONC parsing
//   - `{file:path}` relative to configDir (with `~/` home expansion), skipping
//     `//` comment lines, JSON-escaping trimmed file content, and substituting
//     empty + warning on missing/unreadable files.
func SubstituteConfigVariables(text, configDir, source string) (string, []string, []string) {
	var warnings []string
	var refs []string

	subEnv := func(escape bool) string {
		return configEnvVarRE.ReplaceAllStringFunc(text, func(tok string) string {
			m := configEnvVarRE.FindStringSubmatch(tok)
			if len(m) < 2 {
				return ""
			}
			val := os.Getenv(m[1])
			if escape {
				b, err := json.Marshal(val)
				if err == nil && len(b) >= 2 {
					return string(b[1 : len(b)-1])
				}
			}
			return val
		})
	}

	subFiles := func(in string) (string, []string, []string) {
		var out strings.Builder
		var fWarns []string
		var fRefs []string
		cursor := 0
		matches := configFileVarRE.FindAllStringSubmatchIndex(in, -1)
		for _, idx := range matches {
			start, end := idx[0], idx[1]
			out.WriteString(in[cursor:start])
			lineStart := strings.LastIndexByte(in[:start], '\n') + 1
			prefix := strings.TrimLeft(in[lineStart:start], " \t")
			if strings.HasPrefix(prefix, "//") {
				out.WriteString(in[start:end])
				cursor = end
				continue
			}
			rawPath := in[idx[2]:idx[3]]
			expanded := expandHomePath(rawPath)
			resolved := expanded
			if !filepath.IsAbs(resolved) && configDir != "" {
				resolved = filepath.Join(configDir, resolved)
			}
			resolved = filepath.Clean(resolved)
			fRefs = append(fRefs, resolved)
			data, err := os.ReadFile(resolved)
			if err != nil {
				fWarns = append(fWarns, fmt.Sprintf("config file reference %s in %s is missing or unreadable: %v", in[start:end], source, err))
				cursor = end
				continue
			}
			trimmed := strings.TrimSpace(string(data))
			b, err := json.Marshal(trimmed)
			if err == nil && len(b) >= 2 {
				out.Write(b[1 : len(b)-1])
			}
			cursor = end
		}
		out.WriteString(in[cursor:])
		return out.String(), fWarns, fRefs
	}

	raw, fWarns, fRefs := subFiles(subEnv(false))
	if strings.Contains(text, "{env:") {
		var probe any
		if err := json.Unmarshal(StripJSONC([]byte(raw)), &probe); err != nil {
			escaped, eWarns, eRefs := subFiles(subEnv(true))
			return escaped, eWarns, eRefs
		}
	}
	warnings = append(warnings, fWarns...)
	refs = append(refs, fRefs...)
	return raw, warnings, refs
}

// SystemConfigDir returns the platform system managed configuration directory
// matching upstream ConfigDiscovery.systemDirectory.
func SystemConfigDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/opencode"
	case "windows":
		pd := os.Getenv("ProgramData")
		if pd == "" {
			pd = `C:\ProgramData`
		}
		return filepath.Join(pd, "opencode")
	default:
		return "/etc/opencode"
	}
}

// macOSPreferencePaths returns macOS MDM managed preference plist paths, most specific first.
func macOSPreferencePaths() []string {
	if u, err := user.Current(); err == nil {
		return macOSPreferencePathsForUser(u.Username)
	}
	return macOSPreferencePathsForUser("")
}

func macOSPreferencePathsForUser(username string) []string {
	const machine = "/Library/Managed Preferences/ai.opencode.managed.plist"
	if username == "" || username == "." || username == ".." || strings.ContainsAny(username, "/\\\x00") {
		return []string{machine}
	}
	return []string{
		path.Join("/Library/Managed Preferences", username, "ai.opencode.managed.plist"),
		machine,
	}
}

var mdmPreferenceMetadataKeys = map[string]bool{
	"PayloadDisplayName": true,
	"PayloadIdentifier":  true,
	"PayloadType":        true,
	"PayloadUUID":        true,
	"PayloadVersion":     true,
	"_manualProfile":     true,
}

// StripMDMPreferenceMetadata removes macOS MDM payload metadata keys from JSON.
func StripMDMPreferenceMetadata(data []byte) []byte {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return data
	}
	for k := range mdmPreferenceMetadataKeys {
		delete(obj, k)
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return data
	}
	return out
}

func (cfg *OpenCodeConfig) loadMacOSMDMPlist() []byte {
	if runtime.GOOS != "darwin" {
		return nil
	}
	for _, p := range macOSPreferencePaths() {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		out, err := exec.Command("plutil", "-convert", "json", "-o", "-", p).Output()
		if err != nil {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("failed to read managed plist %s: %v", p, err))
			continue
		}
		return StripMDMPreferenceMetadata(out)
	}
	return nil
}

// parseManagedPolicies parses upstream ConfigPolicy statements (`{action, resource, effect}`),
// including legacy `integration.use` prefix migration (`mcp:`, `skill:`, `plugin:`).
func parseManagedPolicies(raw any, message string) []ManagedPolicyStatement {
	if message == "" {
		message = "Blocked by configuration policy"
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	legacyPrefix := map[string]string{
		"mcp":    "mcp.use",
		"skill":  "skill.use",
		"plugin": "plugin.use",
	}
	var out []ManagedPolicyStatement
	for _, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		action, _ := obj["action"].(string)
		resource, _ := obj["resource"].(string)
		effect, _ := obj["effect"].(string)
		effect = strings.ToLower(strings.TrimSpace(effect))
		if effect != "allow" && effect != "deny" {
			continue
		}
		if action == "integration.use" {
			if sep := strings.IndexByte(resource, ':'); sep > 0 {
				if migrated, ok := legacyPrefix[resource[:sep]]; ok {
					action = migrated
					resource = resource[sep+1:]
				}
			}
		}
		switch action {
		case "provider.use", "tool.use", "integration.connect", "integration.use", "mcp.use", "skill.use", "plugin.use", "websearch.use":
			out = append(out, ManagedPolicyStatement{
				Action:   action,
				Resource: resource,
				Effect:   effect,
				Message:  message,
			})
		}
	}
	return out
}

// parseEnvToggle parses an environment variable toggle value:
// truthy ("1", "true", "yes", "on") -> (true, true)
// falsy ("0", "false", "no", "off") -> (false, true)
// unset / unrecognized -> (false, false)
func parseEnvToggle(key string) (val bool, set bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

// envTruthy reports whether the named environment variable is set to a truthy
// toggle value ("1", "true", "yes", "on", case-insensitive).
func envTruthy(key string) bool {
	val, set := parseEnvToggle(key)
	return set && val
}

// pigAgentDir returns $PIG_CODING_AGENT_DIR or ~/.pig/agent.
func pigAgentDir() string {
	if dir := strings.TrimSpace(os.Getenv("PIG_CODING_AGENT_DIR")); dir != "" {
		return expandHomePath(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".pig", "agent")
}

// readHarnessDiscoverySetting reads the optional boolean "harnessDiscovery"
// field from a PiG settings.json file.
func readHarnessDiscoverySetting(path string) (enabled bool, found bool) {
	if strings.TrimSpace(path) == "" {
		return false, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	var raw map[string]any
	if err := json.Unmarshal(StripJSONC(data), &raw); err != nil {
		return false, false
	}
	v, ok := raw["harnessDiscovery"]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	if !ok {
		return false, false
	}
	return b, true
}

// isHarnessDropInDisabledFor reports whether native OpenCode/Claude/Agents drop-in
// discovery is disabled for the given cwd and agentDir, along with the winning source.
//
// Precedence:
//  1. Env vars (PIG_DISABLE_HARNESS_DISCOVERY, OPENCODE_DISABLE_DROPIN):
//     truthy (1/true/yes/on) -> disabled; falsy (0/false/no/off) -> enabled.
//  2. Project <cwd>/.pig/settings.json "harnessDiscovery" bool.
//  3. Global <agentDir>/settings.json "harnessDiscovery" bool.
//  4. Default -> enabled.
func isHarnessDropInDisabledFor(cwd, agentDir string) (disabled bool, source string) {
	for _, key := range []string{"PIG_DISABLE_HARNESS_DISCOVERY", "OPENCODE_DISABLE_DROPIN"} {
		if val, set := parseEnvToggle(key); set {
			return val, fmt.Sprintf("env %s=%s", key, strings.TrimSpace(os.Getenv(key)))
		}
	}
	if strings.TrimSpace(cwd) != "" {
		projectSettings := filepath.Join(cwd, ".pig", "settings.json")
		if enabled, found := readHarnessDiscoverySetting(projectSettings); found {
			return !enabled, projectSettings
		}
	}
	if strings.TrimSpace(agentDir) == "" {
		agentDir = pigAgentDir()
	}
	if agentDir != "" {
		globalSettings := filepath.Join(agentDir, "settings.json")
		if enabled, found := readHarnessDiscoverySetting(globalSettings); found {
			return !enabled, globalSettings
		}
	}
	return false, "default"
}

// isHarnessDropInDisabled reports whether native OpenCode/Claude/Agents drop-in
// discovery has been opted out via env vars or PiG settings.json.
func isHarnessDropInDisabled() bool {
	cwd, _ := os.Getwd()
	disabled, _ := isHarnessDropInDisabledFor(cwd, pigAgentDir())
	return disabled
}

// setHarnessDiscoverySetting atomically sets "harnessDiscovery" in settingsPath
// while preserving all other existing keys.
func setHarnessDiscoverySetting(settingsPath string, enabled bool) error {
	if strings.TrimSpace(settingsPath) == "" {
		return fmt.Errorf("settings path is empty")
	}
	existing := make(map[string]any)
	if data, err := os.ReadFile(settingsPath); err == nil {
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) > 0 {
			if err := json.Unmarshal(StripJSONC(trimmed), &existing); err != nil {
				return fmt.Errorf("parse %s: %w", settingsPath, err)
			}
			if existing == nil {
				existing = make(map[string]any)
			}
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", settingsPath, err)
	}

	existing["harnessDiscovery"] = enabled
	out, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	out = append(out, '\n')

	dir := filepath.Dir(settingsPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create settings dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp settings file: %w", err)
	}
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp settings file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp settings file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp settings file: %w", err)
	}
	if err := os.Rename(tmpName, settingsPath); err != nil {
		return fmt.Errorf("rename temp settings file: %w", err)
	}
	cleanup = false
	return nil
}

// globalConfigDir returns $XDG_CONFIG_HOME/opencode or ~/.config/opencode.
func globalConfigDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "opencode")
}

// LoadOpenCodeConfig loads OpenCode configuration and discovers agents, commands,
// skills, and instruction files strictly read-only. Without an explicit host trust
// decision it fails closed (project-scoped files are NOT loaded); callers that have
// verified trusted via ctx.IsProjectTrusted() use
// LoadOpenCodeConfigWithTrust(cwd, true).
func LoadOpenCodeConfig(cwd string) *OpenCodeConfig {
	return LoadOpenCodeConfigWithTrust(cwd, false)
}

// LoadOpenCodeConfigWithTrust loads OpenCode configuration with an explicit
// projectTrusted decision (fail-closed: untrusted repositories never load
// project opencode.json, MCP servers, permissions, shell, plugins, agents,
// commands, skills, or AGENTS.md).
func LoadOpenCodeConfigWithTrust(cwd string, projectTrusted bool) *OpenCodeConfig {
	cfg := &OpenCodeConfig{
		Theme:            "opencode",
		DefaultAgent:     "build",
		Agent:            make(map[string]*AgentConfig),
		Agents:           make(map[string]*AgentConfig),
		Command:          make(map[string]*CommandConfig),
		Commands:         make(map[string]*CommandConfig),
		Provider:         make(map[string]*ProviderEntry),
		Providers:        make(map[string]*ProviderEntry),
		Experimental:     make(map[string]any),
		Automations:      make(map[string]any),
		MCP:              make(map[string]MCPServerConfig),
		Keybinds:         make(map[string]string),
		Formatter:        make(map[string]FormatterConfig),
		LSP:              make(map[string]any),
		LSPServers:       make(map[string]LSPServerConfig),
		DisabledAgents:   make(map[string]bool),
		CustomAgents:     make(map[string]AgentConfig),
		CustomCommands:   make(map[string]CommandDef),
		DiscoveredSkills: make(map[string]SkillDef),
		ToolOutput: ToolOutputConfig{
			MaxBytes: 50 * 1024,
			MaxLines: 2000,
		},
	}

	if cwd == "" {
		if d, err := os.Getwd(); err == nil {
			cwd = d
		}
	}
	absCwd, err := filepath.Abs(cwd)
	if err == nil {
		cwd = absCwd
	}
	cfg.Cwd = cwd

	// Pure-PiG opt-out: skip all native OpenCode/Claude/Agents drop-in discovery
	// while keeping PiG-native config/resources untouched.
	if disabled, _ := isHarnessDropInDisabledFor(cwd, pigAgentDir()); disabled {
		return cfg
	}

	// 0. Pre-scan managed policies from system dir and macOS MDM plist so earliest-loaded wins.
	var managedDocs [][]byte
	var managedSources []string
	if sysDir := SystemConfigDir(); sysDir != "" && !envTruthy("OPENCODE_DISABLE_SYSTEM_CONFIG") {
		for _, name := range []string{"opencode.json", "opencode.jsonc"} {
			p := filepath.Join(sysDir, name)
			if data, err := os.ReadFile(p); err == nil {
				managedDocs = append(managedDocs, data)
				managedSources = append(managedSources, p)
			}
		}
	}
	if plistData := cfg.loadMacOSMDMPlist(); len(plistData) > 0 {
		managedDocs = append(managedDocs, plistData)
		managedSources = append(managedSources, "mdm:ai.opencode.managed.plist")
	}
	// Extract managed policies first (earliest-loaded -> highest precedence).
	var docPolicyGroups [][]ManagedPolicyStatement
	for i, doc := range managedDocs {
		if pols := extractPoliciesFromBytes(doc, filepath.Dir(managedSources[i]), managedSources[i]); len(pols) > 0 {
			docPolicyGroups = append(docPolicyGroups, pols)
		}
	}
	// 1. Global config files in precedence order (including v2 cli.json read-only).
	gDir := globalConfigDir()
	if gDir != "" {
		for _, name := range []string{"config.json", "opencode.json", "opencode.jsonc"} {
			cfg.mergeConfigFile(filepath.Join(gDir, name))
		}
		cfg.mergeCLIConfigFile(filepath.Join(gDir, "tui.json"))
		cfg.mergeCLIConfigFile(filepath.Join(gDir, "cli.json"))
	}

	// 2. $OPENCODE_CONFIG explicit file path.
	if envPath := strings.TrimSpace(os.Getenv("OPENCODE_CONFIG")); envPath != "" {
		cfg.mergeConfigFile(expandHomePath(envPath))
	}

	// 3. Project ancestor configs (top-down from root/git-root to cwd) unless disabled or untrusted.
	// When cwd is the global config directory itself, read its own nested .opencode/ entries
	// without walking ancestors above globalConfigDir (#68342).
	disableProject := envTruthy("OPENCODE_DISABLE_PROJECT_CONFIG") || !projectTrusted
	var ancestors []string
	if cwd != "" {
		if gDir != "" && filepath.Clean(cwd) == filepath.Clean(gDir) {
			ancestors = []string{filepath.Clean(cwd)}
		} else {
			ancestors = projectAncestors(cwd)
		}
	}
	if !disableProject {
		for _, dir := range ancestors {
			for _, rel := range []string{
				"opencode.json",
				"opencode.jsonc",
				filepath.Join(".opencode", "opencode.json"),
				filepath.Join(".opencode", "opencode.jsonc"),
			} {
				cfg.mergeConfigFile(filepath.Join(dir, rel))
			}
			cfg.mergeCLIConfigFile(filepath.Join(dir, ".opencode", "tui.json"))
			cfg.mergeCLIConfigFile(filepath.Join(dir, ".opencode", "cli.json"))
		}
	}
	// 3b. Personal per-project overlay dir ~/.config/opencode/project/<project-id>/
	// layered above repo .opencode/ when project_overlay flag is enabled.
	if gDir != "" && cwd != "" && cfg.FeatureEnabled("project_overlay") {
		overlayDir := filepath.Join(gDir, "project", ComputeProjectOverlayID(cwd))
		for _, name := range []string{"opencode.json", "opencode.jsonc"} {
			cfg.mergeConfigFile(filepath.Join(overlayDir, name))
		}
		cfg.mergeCLIConfigFile(filepath.Join(overlayDir, "cli.json"))
	}
	// 4. $OPENCODE_CONFIG_CONTENT inline JSONC.
	if inline := strings.TrimSpace(os.Getenv("OPENCODE_CONFIG_CONTENT")); inline != "" {
		cfg.mergeConfigBytes([]byte(inline), "env:OPENCODE_CONFIG_CONTENT")
	}
	// 4b. Managed config settings load LAST (highest authority; MDM outranks system dir).
	for i, doc := range managedDocs {
		if cfg.mergeConfigBytes(doc, managedSources[i]) {
			cfg.LoadedFiles = append(cfg.LoadedFiles, managedSources[i])
		}
	}

	// 5. $OPENCODE_PERMISSION inline JSON.
	if permEnv := strings.TrimSpace(os.Getenv("OPENCODE_PERMISSION")); permEnv != "" {
		var raw any
		if err := json.Unmarshal(StripJSONC([]byte(permEnv)), &raw); err != nil {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("invalid OPENCODE_PERMISSION JSON: %v", err))
		} else {
			rules := parsePermissionConfig(raw)
			cfg.PermissionRules = append(cfg.PermissionRules, rules...)
		}
	}

	// 6. Discover custom agents, commands, skills, plugins, and instructions.
	var searchRoots []string
	if gDir != "" {
		searchRoots = append(searchRoots, gDir)
	}
	if !disableProject {
		for _, dir := range ancestors {
			searchRoots = append(searchRoots, filepath.Join(dir, ".opencode"))
		}
	}
	if gDir != "" && cwd != "" && cfg.FeatureEnabled("project_overlay") {
		searchRoots = append(searchRoots, filepath.Join(gDir, "project", ComputeProjectOverlayID(cwd)))
	}

	for _, root := range searchRoots {
		cfg.discoverAgents(root)
		cfg.discoverCommands(root)
		cfg.discoverSkills(root)
		cfg.discoverPlugins(root)
	}
	cfg.bridgeConfiguredPlugins(cwd)

	// Additional compatibility locations: .claude (unless claude: false) and .agents, plus config.skills.paths / URLs.
	claudeEnabled := cfg.Claude == nil || *cfg.Claude
	home, _ := os.UserHomeDir()
	if home != "" {
		if claudeEnabled {
			cfg.discoverSkillsFromDir(filepath.Join(home, ".claude", "skills"))
			cfg.discoverAgents(filepath.Join(home, ".claude"))
			cfg.discoverCommands(filepath.Join(home, ".claude"))
		}
		cfg.discoverSkillsFromDir(filepath.Join(home, ".agents", "skills"))
	}
	if !disableProject {
		for _, dir := range ancestors {
			if claudeEnabled {
				cfg.discoverSkillsFromDir(filepath.Join(dir, ".claude", "skills"))
				cfg.discoverAgents(filepath.Join(dir, ".claude"))
				cfg.discoverCommands(filepath.Join(dir, ".claude"))
			}
			cfg.discoverSkillsFromDir(filepath.Join(dir, ".agents", "skills"))
		}
	}
	for _, p := range cfg.Skills.Paths {
		trimmed := strings.TrimSpace(p)
		if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
			cfg.discoverSkillsFromURL(trimmed)
			continue
		}
		resolved := expandHomePath(trimmed)
		if !filepath.IsAbs(resolved) && cwd != "" {
			resolved = filepath.Join(cwd, resolved)
		}
		cfg.discoverSkillsFromDir(resolved)
	}
	// Merge agent overrides from opencode.json (both v1 `agent` and v2 `agents`) into CustomAgents.
	mergeAgentMap := func(m map[string]*AgentConfig) {
		for name, ac := range m {
			if ac == nil {
				continue
			}
			if ac.Disabled {
				cfg.DisabledAgents[name] = true
				delete(cfg.CustomAgents, name)
				continue
			}
			existing := cfg.CustomAgents[name]
			if existing.Name == "" {
				existing.Name = name
			}
			if ac.Name != "" {
				existing.Name = ac.Name
			}
			if ac.Description != "" {
				existing.Description = ac.Description
			}
			if ac.Mode != "" {
				existing.Mode = ac.Mode
			}
			if ac.Model != "" {
				existing.Model = ac.Model
				existing.ModelSel = ac.ModelSel
			}
			if ac.Request != nil {
				existing.Request = ac.Request
			}
			if ac.System != "" {
				existing.System = ac.System
			}
			if ac.Prompt != "" {
				existing.Prompt = ac.Prompt
			}
			if ac.Color != "" {
				existing.Color = SanitizeHexColor(ac.Color)
			}
			if ac.Hidden {
				existing.Hidden = true
			}
			if ac.Steps > 0 {
				existing.Steps = ac.Steps
			}
			if ac.Permission != nil {
				existing.Permission = ac.Permission
			}
			if ac.Permissions != nil {
				existing.Permissions = ac.Permissions
			}
			cfg.CustomAgents[name] = existing
		}
	}
	mergeAgentMap(cfg.Agent)
	mergeAgentMap(cfg.Agents)

	// Merge inline commands from opencode.json (both v1 `command` and v2 `commands`).
	mergeCmdMap := func(m map[string]*CommandConfig) {
		for name, cc := range m {
			if cc == nil || strings.TrimSpace(cc.Template) == "" {
				continue
			}
			cfg.CustomCommands[name] = CommandDef{
				Name:        name,
				Description: cc.Description,
				Agent:       cc.Agent,
				Model:       cc.Model,
				ModelSel:    cc.ModelSel,
				Subtask:     cc.Subtask || cc.Subagent,
				Subagent:    cc.Subagent || cc.Subtask,
				Template:    strings.TrimSpace(cc.Template),
				SourcePath:  "opencode.json",
			}
		}
	}
	mergeCmdMap(cfg.Command)
	mergeCmdMap(cfg.Commands)

	RegisterBuiltinSkills(cfg)
	cfg.discoverInstructions(gDir, ancestors, cwd, disableProject)
	// Assemble ManagedPolicies with earliest-loaded LAST so reverse scan finds earliest-loaded first
	// (matching upstream ManagedPolicy.statements: managed > global > project).
	if len(cfg.ManagedPolicies) > 0 {
		docPolicyGroups = append(docPolicyGroups, cfg.ManagedPolicies)
	}
	var reversedPolicies []ManagedPolicyStatement
	for i := len(docPolicyGroups) - 1; i >= 0; i-- {
		reversedPolicies = append(reversedPolicies, docPolicyGroups[i]...)
	}
	cfg.ManagedPolicies = reversedPolicies
	// Enforce skill.use, mcp.use, provider.use, and integration.use managed policies.
	if len(cfg.ManagedPolicies) > 0 {
		for name := range cfg.DiscoveredSkills {
			if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "skill.use", name); eff == "deny" {
				delete(cfg.DiscoveredSkills, name)
			}
		}
		for name := range cfg.MCP {
			if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "mcp.use", name); eff == "deny" {
				delete(cfg.MCP, name)
				continue
			}
			if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "integration.use", name); eff == "deny" {
				delete(cfg.MCP, name)
			}
		}
		for name := range cfg.Provider {
			if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "provider.use", name); eff == "deny" {
				delete(cfg.Provider, name)
				delete(cfg.Providers, name)
				continue
			}
			if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "integration.use", name); eff == "deny" {
				delete(cfg.Provider, name)
				delete(cfg.Providers, name)
			}
		}
	}
	return cfg
}

func (cfg *OpenCodeConfig) mergeCLIConfigFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	stripped := StripJSONC(data)
	var cli CLIConfig
	if err := json.Unmarshal(stripped, &cli); err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("failed to parse %s: %v", path, err))
		return
	}
	cfg.LoadedFiles = append(cfg.LoadedFiles, path)
	if name := parseCLIThemeName(cli.Theme); name != "" {
		cfg.Theme = name
	}
	for k, v := range cli.Keybinds {
		if strings.EqualFold(strings.TrimSpace(k), "model.dialog.usage") {
			continue // removed upstream in OpenCode v2.7.0; /usage replaces it
		}
		cfg.Keybinds[k] = v
	}
}

// parseCLIThemeName extracts the theme name from cli.json (`{"name":"nord","mode":"dark"}`)
// or legacy tui.json (`"nord"`).
func parseCLIThemeName(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	var obj struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Name)
	}
	return ""
}
func (cfg *OpenCodeConfig) mergeConfigFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if cfg.mergeConfigBytes(data, path) {
		cfg.LoadedFiles = append(cfg.LoadedFiles, path)
	}
}

func extractPoliciesFromBytes(data []byte, configDir, source string) []ManagedPolicyStatement {
	sub, _, _ := SubstituteConfigVariables(string(data), configDir, source)
	stripped := StripJSONC([]byte(sub))
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(stripped, &raw); err != nil {
		return nil
	}
	polRaw, ok := raw["policies"]
	if !ok || len(polRaw) == 0 {
		return nil
	}
	var p any
	if err := json.Unmarshal(polRaw, &p); err != nil {
		return nil
	}
	return parseManagedPolicies(p, "Blocked by configuration policy")
}

func (cfg *OpenCodeConfig) mergeConfigBytes(data []byte, source string) bool {
	configDir := ""
	if source != "" && !strings.HasPrefix(source, "env:") && !strings.HasPrefix(source, "mdm:") {
		configDir = filepath.Dir(source)
	}
	subText, subWarns, subRefs := SubstituteConfigVariables(string(data), configDir, source)
	if len(subWarns) > 0 {
		cfg.Warnings = append(cfg.Warnings, subWarns...)
	}
	if len(subRefs) > 0 {
		cfg.ConfigReferences = append(cfg.ConfigReferences, subRefs...)
	}
	stripped := StripJSONC([]byte(subText))
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(stripped, &raw); err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("failed to parse %s: %v", source, err))
		return false
	}

	var partial OpenCodeConfig
	if err := json.Unmarshal(stripped, &partial); err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("partial parse warning in %s: %v", source, err))
	}

	if modelRaw, ok := raw["model"]; ok && len(modelRaw) > 0 {
		if ms, err := ParseModelSelection(modelRaw); err == nil && !ms.IsEmpty() {
			cfg.ModelSel = ms
			cfg.Model = ms.String()
		}
	}
	if smRaw, ok := raw["small_model"]; ok && len(smRaw) > 0 {
		if ms, err := ParseModelSelection(smRaw); err == nil && !ms.IsEmpty() {
			cfg.SmallModelSel = ms
			cfg.SmallModel = ms.String()
			cfg.NormalizationDiags = append(cfg.NormalizationDiags, source+": normalized v1 small_model")
		}
	}
	// Upstream OpenCode v2 ignores legacy top-level `theme` in opencode.json (theme lives in
	// cli.json/tui.json as `theme.name`; packages/cli/src/config/config.ts:31, migrate.ts:100).
	if partial.Theme != "" {
		cfg.NormalizationDiags = append(cfg.NormalizationDiags, source+": ignored legacy opencode.json theme (use cli.json/tui.json theme.name)")
	}
	if partial.DefaultAgent != "" {
		cfg.DefaultAgent = partial.DefaultAgent
	}
	if partial.Shell != "" {
		cfg.Shell = partial.Shell
	}
	if partial.Claude != nil {
		v := *partial.Claude
		cfg.Claude = &v
	}
	if len(partial.Instructions) > 0 {
		cfg.Instructions = append(cfg.Instructions, partial.Instructions...)
	}
	if partial.ToolOutput.MaxBytes > 0 {
		cfg.ToolOutput.MaxBytes = partial.ToolOutput.MaxBytes
	}
	if partial.ToolOutput.MaxLines > 0 {
		cfg.ToolOutput.MaxLines = partial.ToolOutput.MaxLines
	}
	if len(partial.Skills.Paths) > 0 {
		cfg.Skills.Paths = append(cfg.Skills.Paths, partial.Skills.Paths...)
	}
	// Merge compaction settings.
	if partial.Compaction.Auto != nil {
		v := *partial.Compaction.Auto
		cfg.Compaction.Auto = &v
	}
	if partial.Compaction.Prune != nil {
		v := *partial.Compaction.Prune
		cfg.Compaction.Prune = &v
	}
	if partial.Compaction.Background != nil {
		v := *partial.Compaction.Background
		cfg.Compaction.Background = &v
	}
	if partial.Compaction.Keep.Tokens != nil {
		v := *partial.Compaction.Keep.Tokens
		cfg.Compaction.Keep.Tokens = &v
	}
	if partial.Compaction.Buffer != nil {
		bufCopy := *partial.Compaction.Buffer
		cfg.Compaction.Buffer = &bufCopy
	}
	if partial.Compaction.Reserved != nil {
		v := *partial.Compaction.Reserved
		cfg.Compaction.Reserved = &v
	}
	// Support both v1 `mcp: { name: server }` and v2 `mcp: { timeout?: ..., servers: { name: server } }`.
	if mcpRaw, ok := raw["mcp"]; ok && len(mcpRaw) > 0 {
		var v2MCP struct {
			Timeout MCPTimeoutConfig           `json:"timeout,omitempty"`
			Servers map[string]MCPServerConfig `json:"servers,omitempty"`
		}
		if err := json.Unmarshal(mcpRaw, &v2MCP); err == nil && (v2MCP.Servers != nil || v2MCP.Timeout.Startup > 0 || v2MCP.Timeout.Catalog > 0 || v2MCP.Timeout.Execution > 0) {
			if v2MCP.Timeout.Startup > 0 {
				cfg.MCPTimeouts.Startup = v2MCP.Timeout.Startup
			}
			if v2MCP.Timeout.Catalog > 0 {
				cfg.MCPTimeouts.Catalog = v2MCP.Timeout.Catalog
			}
			if v2MCP.Timeout.Execution > 0 {
				cfg.MCPTimeouts.Execution = v2MCP.Timeout.Execution
				cfg.MCPTimeout = v2MCP.Timeout.Execution
			} else if v2MCP.Timeout.Startup > 0 {
				cfg.MCPTimeout = v2MCP.Timeout.Startup
			}
			for k, v := range v2MCP.Servers {
				cfg.MCP[k] = v
			}
		} else {
			for k, v := range partial.MCP {
				cfg.MCP[k] = v
			}
		}
	}
	// Support v2 `skills` array of paths/URLs in addition to v1 `{ paths: [...] }`.
	if skillsRaw, ok := raw["skills"]; ok && len(skillsRaw) > 0 {
		var skillList []string
		if err := json.Unmarshal(skillsRaw, &skillList); err == nil {
			for _, item := range skillList {
				if strings.TrimSpace(item) != "" {
					cfg.Skills.Paths = append(cfg.Skills.Paths, strings.TrimSpace(item))
				}
			}
		}
	}
	// Support v1 `snapshot` singular alias for `snapshots`.
	if snapRaw, ok := raw["snapshot"]; ok && len(snapRaw) > 0 && partial.Snapshots == nil {
		var b bool
		if err := json.Unmarshal(snapRaw, &b); err == nil {
			cfg.Snapshots = &b
		}
	}
	// Support v1 `tools` map -> permission rules normalization (`false` -> deny, `true` -> allow).
	if toolsRaw, ok := raw["tools"]; ok && len(toolsRaw) > 0 {
		var toolsMap map[string]bool
		if err := json.Unmarshal(toolsRaw, &toolsMap); err == nil {
			keys := make([]string, 0, len(toolsMap))
			for k := range toolsMap {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				eff := ActionAllow
				if !toolsMap[k] {
					eff = ActionDeny
				}
				cfg.PermissionRules = append(cfg.PermissionRules, PermissionRule{
					Permission: normalizePermissionKey(k),
					Pattern:    "*",
					Action:     eff,
				})
			}
		}
	}
	// Support v1 `mode` alias for `agents`.
	if modeRaw, ok := raw["mode"]; ok && len(modeRaw) > 0 {
		var modes map[string]*AgentConfig
		if err := json.Unmarshal(modeRaw, &modes); err == nil {
			for k, v := range modes {
				if v != nil {
					cfg.Agents[k] = v
					cfg.Agent[k] = v
				}
			}
		}
	}
	for k, v := range partial.Agent {
		if v != nil {
			cfg.Agent[k] = v
		}
	}
	for k, v := range partial.Agents {
		if v != nil {
			cfg.Agents[k] = v
			cfg.Agent[k] = v
		}
	}
	for k, v := range partial.Command {
		if v != nil {
			cfg.Command[k] = v
		}
	}
	for k, v := range partial.Commands {
		if v != nil {
			cfg.Commands[k] = v
			cfg.Command[k] = v
		}
	}
	for k, v := range partial.Provider {
		if v != nil {
			cfg.Provider[k] = mergeProviderEntry(cfg.Provider[k], v)
		}
	}
	for k, v := range partial.Providers {
		if v != nil {
			merged := mergeProviderEntry(cfg.Providers[k], v)
			cfg.Providers[k] = merged
			cfg.Provider[k] = mergeProviderEntry(cfg.Provider[k], v)
		}
	}
	if len(partial.Plugin) > 0 {
		cfg.Plugin = append(cfg.Plugin, partial.Plugin...)
	}
	if len(partial.Plugins) > 0 {
		cfg.Plugins = append(cfg.Plugins, partial.Plugins...)
	}
	for k, v := range partial.Experimental {
		cfg.Experimental[k] = v
	}
	// Deprecated experimental.policies alias for top-level policies.
	if expPol, ok := partial.Experimental["policies"]; ok && expPol != nil {
		mp := parseManagedPolicies(expPol, "Blocked by configuration policy")
		if len(mp) > 0 {
			cfg.ManagedPolicies = append(cfg.ManagedPolicies, mp...)
		}
		cfg.NormalizationDiags = append(cfg.NormalizationDiags, source+": normalized deprecated experimental.policies -> policies")
	}
	for k, v := range partial.Automations {
		cfg.Automations[k] = v
	}
	for k, v := range partial.Keybinds {
		if strings.EqualFold(strings.TrimSpace(k), "model.dialog.usage") {
			continue // removed upstream in OpenCode v2.7.0; /usage replaces it
		}
		cfg.Keybinds[k] = v
	}
	if partial.Timezone != "" {
		cfg.Timezone = partial.Timezone
	}
	if partial.Username != "" {
		cfg.Username = partial.Username
	}
	if partial.Snapshots != nil {
		val := *partial.Snapshots
		cfg.Snapshots = &val
	}
	// Websearch: supports boolean false (disable websearch) or object {provider, api_key, base_url}.
	if wsRaw, ok := raw["websearch"]; ok && len(wsRaw) > 0 {
		var b bool
		if err := json.Unmarshal(wsRaw, &b); err == nil {
			cfg.Websearch.Disabled = !b
		} else {
			var ws WebsearchConfig
			if err := json.Unmarshal(wsRaw, &ws); err == nil {
				cfg.Websearch.Disabled = false
				if ws.Provider != "" {
					cfg.Websearch.Provider = ws.Provider
				}
				if ws.APIKey != "" {
					cfg.Websearch.APIKey = ws.APIKey
				}
				if ws.BaseURL != "" {
					cfg.Websearch.BaseURL = ws.BaseURL
				}
			}
		}
	}
	if partial.Worktree.Directory != "" {
		cfg.Worktree.Directory = partial.Worktree.Directory
		if cfg.Worktree.BaseDir == "" {
			cfg.Worktree.BaseDir = partial.Worktree.Directory
		}
	}
	if partial.Worktree.BaseDir != "" {
		cfg.Worktree.BaseDir = partial.Worktree.BaseDir
	}
	if partial.Worktree.AutoCreate {
		cfg.Worktree.AutoCreate = true
	}
	if partial.Worktree.Prefix != "" {
		cfg.Worktree.Prefix = partial.Worktree.Prefix
	}
	if len(partial.Watcher.Ignore) > 0 {
		cfg.Watcher.Ignore = append(cfg.Watcher.Ignore, partial.Watcher.Ignore...)
	}
	// Formatter: supports false (disable all), true (enable), or map[string]FormatterConfig.
	if fmtRaw, ok := raw["formatter"]; ok && len(fmtRaw) > 0 {
		var b bool
		if err := json.Unmarshal(fmtRaw, &b); err == nil {
			cfg.FormatterDisabled = !b
			if !b {
				cfg.Formatter = make(map[string]FormatterConfig)
			}
		} else {
			var fm map[string]FormatterConfig
			if err := json.Unmarshal(fmtRaw, &fm); err == nil {
				cfg.FormatterDisabled = false
				for name, fc := range fm {
					cfg.Formatter[name] = fc
				}
			}
		}
	}
	// References: supports array of ReferenceConfig or map[string](string|ReferenceConfig).
	for _, refKey := range []string{"reference", "references"} {
		if refRaw, ok := raw[refKey]; ok && len(refRaw) > 0 {
			cfg.References = append(cfg.References, parseReferencesConfig(refRaw)...)
		}
	}
	// LSP: supports false (disable all), true (enable), or map[string]LSPServerConfig.
	if lspRaw, ok := raw["lsp"]; ok && len(lspRaw) > 0 {
		var b bool
		if err := json.Unmarshal(lspRaw, &b); err == nil {
			cfg.LSPDisabled = !b
			if !b {
				cfg.LSP = make(map[string]any)
				cfg.LSPServers = make(map[string]LSPServerConfig)
			}
		} else {
			var lm map[string]any
			if err := json.Unmarshal(lspRaw, &lm); err == nil {
				cfg.LSPDisabled = false
				for k, v := range lm {
					cfg.LSP[k] = v
				}
			}
			var rawServers map[string]json.RawMessage
			if err := json.Unmarshal(lspRaw, &rawServers); err == nil {
				for k, entryRaw := range rawServers {
					var aux struct {
						Command        []string          `json:"command"`
						Extensions     []string          `json:"extensions"`
						Disabled       *bool             `json:"disabled"`
						Env            map[string]string `json:"env"`
						Initialization map[string]any    `json:"initialization"`
					}
					if err := json.Unmarshal(entryRaw, &aux); err != nil {
						continue
					}
					merged := cfg.LSPServers[k]
					if len(aux.Command) > 0 {
						merged.Command = aux.Command
					}
					if len(aux.Extensions) > 0 {
						merged.Extensions = aux.Extensions
					}
					if aux.Disabled != nil {
						merged.Disabled = *aux.Disabled
					}
					if len(aux.Env) > 0 {
						if merged.Env == nil {
							merged.Env = make(map[string]string, len(aux.Env))
						}
						for ek, ev := range aux.Env {
							merged.Env[ek] = ev
						}
					}
					if len(aux.Initialization) > 0 {
						if merged.Initialization == nil {
							merged.Initialization = make(map[string]any, len(aux.Initialization))
						}
						for ik, iv := range aux.Initialization {
							merged.Initialization[ik] = iv
						}
					}
					cfg.LSPServers[k] = merged
				}
			}
		}
	}
	if polRaw, ok := raw["policies"]; ok && len(polRaw) > 0 {
		var p any
		if err := json.Unmarshal(polRaw, &p); err == nil {
			cfg.Policies = p
			mp := parseManagedPolicies(p, "Blocked by configuration policy")
			if len(mp) > 0 {
				cfg.ManagedPolicies = append(cfg.ManagedPolicies, mp...)
			} else {
				rules := parsePermissionConfig(p)
				cfg.PolicyRules = append(cfg.PolicyRules, rules...)
			}
		}
	}
	// Support both v1 singular `permission` and v2 plural `permissions`.
	if permRaw, ok := raw["permission"]; ok && len(permRaw) > 0 {
		var p any
		if err := json.Unmarshal(permRaw, &p); err == nil {
			cfg.Permission = p
			cfg.PermissionRules = append(cfg.PermissionRules, parsePermissionConfig(p)...)
		}
	}
	if permsRaw, ok := raw["permissions"]; ok && len(permsRaw) > 0 {
		var p any
		if err := json.Unmarshal(permsRaw, &p); err == nil {
			cfg.Permissions = p
			cfg.PermissionRules = append(cfg.PermissionRules, parsePermissionConfig(p)...)
		}
	}
	return true
}

func mergeProviderEntry(base, over *ProviderEntry) *ProviderEntry {
	if base == nil {
		cp := *over
		if over.Options.Headers != nil {
			cp.Options.Headers = make(map[string]string, len(over.Options.Headers))
			for k, v := range over.Options.Headers {
				cp.Options.Headers[k] = v
			}
		}
		if over.Headers != nil {
			cp.Headers = make(map[string]string, len(over.Headers))
			for k, v := range over.Headers {
				cp.Headers[k] = v
			}
		}
		if over.Settings != nil {
			cp.Settings = make(map[string]any, len(over.Settings))
			for k, v := range over.Settings {
				cp.Settings[k] = v
			}
		}
		if over.Body != nil {
			cp.Body = make(map[string]any, len(over.Body))
			for k, v := range over.Body {
				cp.Body[k] = v
			}
		}
		if over.Models != nil {
			cp.Models = make(map[string]ProviderModelEntry, len(over.Models))
			for k, v := range over.Models {
				cp.Models[k] = v
			}
		}
		return &cp
	}
	cp := *base
	if over.Name != "" {
		cp.Name = over.Name
	}
	if over.Canonical != "" {
		cp.Canonical = over.Canonical
	}
	if len(over.Env) > 0 {
		cp.Env = append([]string(nil), over.Env...)
	}
	if over.NPM != "" {
		cp.NPM = over.NPM
	}
	if over.Package != "" {
		cp.Package = over.Package
	}
	if over.API != "" {
		cp.API = over.API
	}
	if over.Compatibility != nil {
		cp.Compatibility = over.Compatibility
	}
	if len(over.Settings) > 0 {
		if cp.Settings == nil {
			cp.Settings = make(map[string]any)
		}
		for k, v := range over.Settings {
			cp.Settings[k] = v
		}
	}
	if len(over.Headers) > 0 {
		if cp.Headers == nil {
			cp.Headers = make(map[string]string)
		}
		for k, v := range over.Headers {
			cp.Headers[k] = v
		}
	}
	if len(over.Body) > 0 {
		if cp.Body == nil {
			cp.Body = make(map[string]any)
		}
		for k, v := range over.Body {
			cp.Body[k] = v
		}
	}
	if over.Options.BaseURL != "" {
		cp.Options.BaseURL = over.Options.BaseURL
	}
	if over.Options.APIKey != "" {
		cp.Options.APIKey = over.Options.APIKey
	}
	if len(over.Options.Headers) > 0 {
		if cp.Options.Headers == nil {
			cp.Options.Headers = make(map[string]string)
		}
		for k, v := range over.Options.Headers {
			cp.Options.Headers[k] = v
		}
	}
	if len(over.Models) > 0 {
		if cp.Models == nil {
			cp.Models = make(map[string]ProviderModelEntry)
		}
		for k, v := range over.Models {
			cp.Models[k] = v
		}
	}
	return &cp
}

// parseReferencesConfig decodes OpenCode v2.4.3 references from either an array
// of ReferenceConfig objects or a map[name](path/url | ReferenceConfig).
func parseReferencesConfig(raw json.RawMessage) []ReferenceConfig {
	var arr []ReferenceConfig
	if err := json.Unmarshal(raw, &arr); err == nil {
		var out []ReferenceConfig
		for _, r := range arr {
			if r.URL == "" && r.Repository != "" {
				r.URL = ReferenceRepoCloneURL(r.Repository)
			}
			if r.Name != "" || r.Path != "" || r.URL != "" {
				out = append(out, r)
			}
		}
		return out
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []ReferenceConfig
	for _, name := range keys {
		val := obj[name]
		var s string
		if err := json.Unmarshal(val, &s); err == nil {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			rc := ReferenceConfig{Name: name}
			if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "git@") {
				rc.URL = s
			} else {
				rc.Path = s
			}
			out = append(out, rc)
			continue
		}
		var rc ReferenceConfig
		if err := json.Unmarshal(val, &rc); err == nil {
			if rc.Name == "" {
				rc.Name = name
			}
			if rc.URL == "" && rc.Repository != "" {
				rc.URL = ReferenceRepoCloneURL(rc.Repository)
			}
			out = append(out, rc)
		}
	}
	return out
}

// SnapshotsEnabled reports whether pre-edit file snapshots are enabled (default true).
func (cfg *OpenCodeConfig) SnapshotsEnabled() bool {
	if cfg == nil || cfg.Snapshots == nil {
		return true
	}
	return *cfg.Snapshots
}

// ShouldIgnorePath reports whether relSlash or baseName matches any configured watcher.ignore pattern.
func (cfg *OpenCodeConfig) ShouldIgnorePath(relSlash, baseName string) bool {
	if cfg == nil || len(cfg.Watcher.Ignore) == 0 {
		return false
	}
	for _, pat := range cfg.Watcher.Ignore {
		p := strings.TrimSpace(filepath.ToSlash(pat))
		if p == "" {
			continue
		}
		if matchGlobPath(p, relSlash) || matchGlobPath(p, baseName) {
			return true
		}
	}
	return false
}

// ExperimentalBool returns true if cfg.Experimental[key] is boolean true.
func (cfg *OpenCodeConfig) ExperimentalBool(key string) bool {
	if cfg == nil || cfg.Experimental == nil {
		return false
	}
	v, ok := cfg.Experimental[key]
	if !ok {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

// ExperimentalInt returns an integer value from cfg.Experimental[key], or def if absent.
func (cfg *OpenCodeConfig) ExperimentalInt(key string, def int) int {
	if cfg == nil || cfg.Experimental == nil {
		return def
	}
	v, ok := cfg.Experimental[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return def
	}
}

// projectAncestors returns directories from the git root (or cwd if no git root)
// down to cwd in top-down order so closer directories override parent ones.
func projectAncestors(cwd string) []string {
	var chain []string
	cur := filepath.Clean(cwd)
	for {
		chain = append(chain, cur)
		if info, err := os.Stat(filepath.Join(cur, ".git")); err == nil && info != nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	// Reverse to top-down order.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func (cfg *OpenCodeConfig) discoverAgents(root string) {
	for _, sub := range []string{"agent", "agents", "mode", "modes"} {
		dir := filepath.Join(root, sub)
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return nil
			}
			name := strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel))
			fm, body := ParseFrontmatterEnhanced(string(data))
			// v2.4.3 supports optional `name` override in markdown agent frontmatter.
			if override := strings.TrimSpace(fm["name"]); override != "" {
				name = override
			}
			if strings.EqualFold(fm["disabled"], "true") {
				cfg.DisabledAgents[name] = true
				delete(cfg.CustomAgents, name)
				return nil
			}
			ms := ParseModelSelectionString(fm["model"])
			ac := AgentConfig{
				Name:        name,
				Description: fm["description"],
				Mode:        fm["mode"],
				Model:       ms.String(),
				ModelSel:    ms,
				Color:       SanitizeHexColor(fm["color"]),
				Hidden:      strings.EqualFold(fm["hidden"], "true"),
				Prompt:      strings.TrimSpace(body),
				SourcePath:  path,
			}
			if ac.Mode == "" {
				ac.Mode = "all"
			}
			cfg.CustomAgents[name] = ac
			return nil
		})
	}
}

func (cfg *OpenCodeConfig) discoverCommands(root string) {
	for _, sub := range []string{"command", "commands"} {
		dir := filepath.Join(root, sub)
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return nil
			}
			name := strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel))
			fm, body := ParseFrontmatterEnhanced(string(data))
			ms := ParseModelSelectionString(fm["model"])
			subagent := strings.EqualFold(fm["subagent"], "true") || strings.EqualFold(fm["subtask"], "true")
			cfg.CustomCommands[name] = CommandDef{
				Name:        name,
				Description: fm["description"],
				Agent:       fm["agent"],
				Model:       ms.String(),
				ModelSel:    ms,
				Subtask:     subagent,
				Subagent:    subagent,
				Template:    strings.TrimSpace(body),
				SourcePath:  path,
			}
			return nil
		})
	}
}

func (cfg *OpenCodeConfig) discoverSkills(root string) {
	for _, sub := range []string{"skill", "skills"} {
		cfg.discoverSkillsFromDir(filepath.Join(root, sub))
	}
}

// discoverSkillsFromURL fetches a remote HTTP(S) skill index JSON or SKILL.md URL
// (matching upstream packages/core/src/config/plugin/skill.ts).
func (cfg *OpenCodeConfig) discoverSkillsFromURL(rawURL string) {
	text, err := fetchRemoteText(rawURL, 5*time.Second)
	if err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("failed to fetch remote skill %s: %v", rawURL, err))
		return
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var idx struct {
			Skills []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				URL         string `json:"url"`
				Content     string `json:"content"`
			} `json:"skills"`
		}
		if err := json.Unmarshal([]byte(trimmed), &idx); err == nil && len(idx.Skills) > 0 {
			for _, item := range idx.Skills {
				name := strings.TrimSpace(item.Name)
				if name == "" {
					continue
				}
				body := item.Content
				if body == "" && item.URL != "" {
					if fetched, ferr := fetchRemoteText(item.URL, 5*time.Second); ferr == nil {
						_, body = ParseFrontmatterEnhanced(fetched)
					}
				}
				cfg.DiscoveredSkills[name] = SkillDef{
					Name:        name,
					Description: item.Description,
					Content:     strings.TrimSpace(body),
					SourcePath:  rawURL,
				}
			}
			return
		}
	}
	fm, body := ParseFrontmatterEnhanced(text)
	name := strings.TrimSpace(fm["name"])
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(rawURL), filepath.Ext(rawURL))
	}
	if name == "" {
		name = "remote-skill"
	}
	cfg.DiscoveredSkills[name] = SkillDef{
		Name:        name,
		Description: fm["description"],
		Content:     strings.TrimSpace(body),
		SourcePath:  rawURL,
	}
}

func (cfg *OpenCodeConfig) discoverSkillsFromDir(dir string) {
	if dir == "" {
		return
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "SKILL.md" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		fm, body := parseFrontmatter(string(data))
		name := strings.TrimSpace(fm["name"])
		if name == "" {
			name = filepath.Base(filepath.Dir(path))
		}
		cfg.DiscoveredSkills[name] = SkillDef{
			Name:        name,
			Description: fm["description"],
			Content:     strings.TrimSpace(body),
			BaseDir:     filepath.Dir(path),
			SourcePath:  path,
		}
		return nil
	})
}

// discoverPlugins scans <root>/plugins and <root>/plugin for native OpenCode plugins.
// Directory plugins containing a JSON manifest (plugin.json / manifest.json /
// opencode-plugin.json) or skills/agents/commands subdirectories are bridged into
// cfg; standalone script plugins (.ts/.js/.mjs/.cjs) are recorded for /plugins.
func (cfg *OpenCodeConfig) discoverPlugins(root string) {
	seen := make(map[string]bool)
	for _, existing := range cfg.DiscoveredPlugins {
		if existing.SourcePath != "" {
			seen[existing.SourcePath] = true
		}
	}
	for _, sub := range []string{"plugin", "plugins"} {
		dir := filepath.Join(root, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join(dir, name)
			if seen[full] {
				continue
			}
			seen[full] = true
			if entry.IsDir() {
				cfg.loadPluginDir(name, full)
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			switch ext {
			case ".json", ".jsonc":
				pName := strings.TrimSuffix(name, filepath.Ext(name))
				if pd, ok := cfg.loadPluginManifestFile(pName, full, dir); ok {
					cfg.DiscoveredPlugins = append(cfg.DiscoveredPlugins, pd)
				}
			case ".ts", ".js", ".mjs", ".cjs":
				pName := strings.TrimSuffix(name, filepath.Ext(name))
				cfg.DiscoveredPlugins = append(cfg.DiscoveredPlugins, PluginDef{
					Name:       pName,
					SourcePath: full,
					Kind:       "script",
					Notes:      "native JS/TS OpenCode plugin (not executed in Go runtime; provide plugin.json for MCP/skills/agents bridging)",
				})
			}
		}
	}
}

// bridgeConfiguredPlugins inspects `plugin`/`plugins` entries from opencode.json.
// Entries pointing to local directories or JSON manifests are bridged; package
// specifiers are surfaced cleanly in /plugins.
func (cfg *OpenCodeConfig) bridgeConfiguredPlugins(cwd string) {
	seenPaths := make(map[string]bool)
	seenSpecs := make(map[string]bool)
	for _, existing := range cfg.DiscoveredPlugins {
		if existing.SourcePath != "" {
			seenPaths[filepath.Clean(existing.SourcePath)] = true
		}
	}
	all := append(append([]string(nil), cfg.Plugin...), cfg.Plugins...)
	for _, raw := range all {
		spec := strings.TrimSpace(raw)
		if spec == "" || seenSpecs[spec] {
			continue
		}
		seenSpecs[spec] = true

		candidate := expandHomePath(strings.TrimPrefix(spec, "file://"))
		if !filepath.IsAbs(candidate) && cwd != "" && (strings.HasPrefix(candidate, ".") || strings.Contains(candidate, string(filepath.Separator)) || strings.Contains(candidate, "/")) {
			candidate = filepath.Join(cwd, candidate)
		}
		if filepath.IsAbs(candidate) {
			clean := filepath.Clean(candidate)
			if info, err := os.Stat(clean); err == nil {
				if seenPaths[clean] {
					continue
				}
				seenPaths[clean] = true
				if info.IsDir() {
					cfg.loadPluginDir(filepath.Base(clean), clean)
					continue
				}
				ext := strings.ToLower(filepath.Ext(clean))
				if ext == ".json" || ext == ".jsonc" {
					pName := strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))
					if pd, ok := cfg.loadPluginManifestFile(pName, clean, filepath.Dir(clean)); ok {
						cfg.DiscoveredPlugins = append(cfg.DiscoveredPlugins, pd)
						continue
					}
				}
				cfg.DiscoveredPlugins = append(cfg.DiscoveredPlugins, PluginDef{
					Name:       filepath.Base(clean),
					SourcePath: clean,
					Kind:       "script",
					Notes:      "local plugin file from opencode.json (JS/TS hooks not executed in Go runtime)",
				})
				continue
			}
		}
		cfg.DiscoveredPlugins = append(cfg.DiscoveredPlugins, PluginDef{
			Name:  spec,
			Kind:  "configured",
			Notes: "declared in opencode.json (npm/remote plugin package; not executed in Go runtime)",
		})
	}
}

func (cfg *OpenCodeConfig) loadPluginDir(defaultName, dir string) {
	var bridged []string
	pluginName := defaultName
	manifestPath := ""
	for _, m := range []string{"plugin.json", "manifest.json", "opencode-plugin.json"} {
		candidate := filepath.Join(dir, m)
		if _, err := os.Stat(candidate); err == nil {
			manifestPath = candidate
			break
		}
	}
	var notes string
	if manifestPath != "" {
		if pd, ok := cfg.loadPluginManifestFile(defaultName, manifestPath, dir); ok {
			if pd.Name != "" {
				pluginName = pd.Name
			}
			bridged = append(bridged, pd.Bridged...)
			notes = pd.Notes
		}
	}

	skillsBefore := len(cfg.DiscoveredSkills)
	cfg.discoverSkills(dir)
	if len(cfg.DiscoveredSkills) > skillsBefore {
		bridged = append(bridged, fmt.Sprintf("skills(+%d)", len(cfg.DiscoveredSkills)-skillsBefore))
	}
	agentsBefore := len(cfg.CustomAgents)
	cfg.discoverAgents(dir)
	if len(cfg.CustomAgents) > agentsBefore {
		bridged = append(bridged, fmt.Sprintf("agents(+%d)", len(cfg.CustomAgents)-agentsBefore))
	}
	cmdsBefore := len(cfg.CustomCommands)
	cfg.discoverCommands(dir)
	if len(cfg.CustomCommands) > cmdsBefore {
		bridged = append(bridged, fmt.Sprintf("commands(+%d)", len(cfg.CustomCommands)-cmdsBefore))
	}

	kind := "manifest"
	if len(bridged) == 0 {
		kind = "script"
		if notes == "" {
			notes = "plugin directory without bridgeable manifest/skills/agents/commands"
		}
	}
	cfg.DiscoveredPlugins = append(cfg.DiscoveredPlugins, PluginDef{
		Name:       pluginName,
		SourcePath: dir,
		Kind:       kind,
		Bridged:    bridged,
		Notes:      notes,
	})
}

func (cfg *OpenCodeConfig) loadPluginManifestFile(defaultName, path, baseDir string) (PluginDef, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PluginDef{}, false
	}
	var pm pluginManifest
	if err := json.Unmarshal(StripJSONC(data), &pm); err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("failed to parse plugin manifest %s: %v", path, err))
		return PluginDef{
			Name:       defaultName,
			SourcePath: path,
			Kind:       "manifest",
			Notes:      fmt.Sprintf("invalid manifest JSON: %v", err),
		}, true
	}
	name := strings.TrimSpace(pm.Name)
	if name == "" {
		name = defaultName
	}
	var bridged []string
	mcpCount := 0
	for k, v := range pm.MCP {
		if _, exists := cfg.MCP[k]; !exists {
			cfg.MCP[k] = v
			mcpCount++
		}
	}
	for k, v := range pm.MCPServers {
		if _, exists := cfg.MCP[k]; !exists {
			cfg.MCP[k] = v
			mcpCount++
		}
	}
	if mcpCount > 0 {
		bridged = append(bridged, fmt.Sprintf("mcp(+%d)", mcpCount))
	}

	skillDirs := append(append([]string(nil), pm.Skills.Paths...), pm.SkillPaths...)
	skillsBefore := len(cfg.DiscoveredSkills)
	for _, sp := range skillDirs {
		resolved := expandHomePath(sp)
		if !filepath.IsAbs(resolved) && baseDir != "" {
			resolved = filepath.Join(baseDir, resolved)
		}
		cfg.discoverSkillsFromDir(resolved)
	}
	if len(cfg.DiscoveredSkills) > skillsBefore {
		bridged = append(bridged, fmt.Sprintf("skills(+%d)", len(cfg.DiscoveredSkills)-skillsBefore))
	}

	agentCount := 0
	for k, v := range pm.Agent {
		if v != nil && cfg.Agent[k] == nil {
			cfg.Agent[k] = v
			agentCount++
		}
	}
	for k, v := range pm.Agents {
		if v != nil && cfg.Agents[k] == nil {
			cfg.Agents[k] = v
			if cfg.Agent[k] == nil {
				cfg.Agent[k] = v
			}
			agentCount++
		}
	}
	if agentCount > 0 {
		bridged = append(bridged, fmt.Sprintf("agents(+%d)", agentCount))
	}

	cmdCount := 0
	for k, v := range pm.Command {
		if v != nil && cfg.Command[k] == nil {
			cfg.Command[k] = v
			cmdCount++
		}
	}
	for k, v := range pm.Commands {
		if v != nil && cfg.Commands[k] == nil {
			cfg.Commands[k] = v
			if cfg.Command[k] == nil {
				cfg.Command[k] = v
			}
			cmdCount++
		}
	}
	if cmdCount > 0 {
		bridged = append(bridged, fmt.Sprintf("commands(+%d)", cmdCount))
	}

	provCount := 0
	for k, v := range pm.Provider {
		if v != nil && cfg.Provider[k] == nil {
			cfg.Provider[k] = mergeProviderEntry(nil, v)
			provCount++
		}
	}
	for k, v := range pm.Providers {
		if v != nil && cfg.Providers[k] == nil {
			cfg.Providers[k] = mergeProviderEntry(nil, v)
			if cfg.Provider[k] == nil {
				cfg.Provider[k] = mergeProviderEntry(nil, v)
			}
			provCount++
		}
	}
	if provCount > 0 {
		bridged = append(bridged, fmt.Sprintf("providers(+%d)", provCount))
	}

	notes := strings.TrimSpace(pm.Description)
	if len(pm.Tools) > 0 {
		toolNote := fmt.Sprintf("declared JS/TS tools (%s) not directly executable in Go runtime", strings.Join(pm.Tools, ", "))
		if notes != "" {
			notes += "; " + toolNote
		} else {
			notes = toolNote
		}
	}
	return PluginDef{
		Name:       name,
		SourcePath: path,
		Kind:       "manifest",
		Bridged:    bridged,
		Notes:      notes,
	}, true
}

func (cfg *OpenCodeConfig) discoverInstructions(gDir string, ancestors []string, cwd string, disableProject bool) {
	seen := make(map[string]bool)
	addFile := func(path string) {
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}
		if seen[abs] {
			return
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return
		}
		seen[abs] = true
		cfg.InstructionFiles = append(cfg.InstructionFiles, InstructionFile{
			Path:    abs,
			Content: strings.TrimSpace(string(data)),
		})
	}

	// Global AGENTS.md, fallback ~/.claude/CLAUDE.md.
	globalFound := false
	if gDir != "" {
		p := filepath.Join(gDir, "AGENTS.md")
		if _, err := os.Stat(p); err == nil {
			addFile(p)
			globalFound = true
		}
	}
	if !globalFound {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			addFile(filepath.Join(home, ".claude", "CLAUDE.md"))
		}
	}

	// Project upward instruction files (first matching filename per directory).
	if !disableProject {
		for _, dir := range ancestors {
			for _, name := range []string{"AGENTS.md", "CLAUDE.md", "CONTEXT.md"} {
				p := filepath.Join(dir, name)
				if _, err := os.Stat(p); err == nil {
					addFile(p)
					break
				}
			}
		}
	}

	// Config-specified instructions: remote HTTP(S) URLs, globUp relative patterns, or direct paths.
	for _, pat := range cfg.Instructions {
		trimmed := strings.TrimSpace(pat)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
			if seen[trimmed] {
				continue
			}
			content, err := fetchRemoteText(trimmed, 5*time.Second)
			if err != nil {
				cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("failed to fetch remote instruction %s: %v", trimmed, err))
				continue
			}
			seen[trimmed] = true
			cfg.InstructionFiles = append(cfg.InstructionFiles, InstructionFile{
				Path:    trimmed,
				Content: strings.TrimSpace(content),
			})
			continue
		}
		expanded := expandHomePath(trimmed)
		if !filepath.IsAbs(expanded) && cwd != "" {
			// globUp across ancestors (top-down) for relative patterns.
			foundAny := false
			searchDirs := ancestors
			if len(searchDirs) == 0 {
				searchDirs = []string{cwd}
			}
			for _, dir := range searchDirs {
				cand := filepath.Join(dir, expanded)
				matches, err := filepath.Glob(cand)
				if err == nil && len(matches) > 0 {
					sort.Strings(matches)
					for _, m := range matches {
						addFile(m)
						foundAny = true
					}
				}
			}
			if !foundAny {
				addFile(filepath.Join(cwd, expanded))
			}
			continue
		}
		matches, err := filepath.Glob(expanded)
		if err == nil && len(matches) > 0 {
			sort.Strings(matches)
			for _, m := range matches {
				addFile(m)
			}
		} else {
			addFile(expanded)
		}
	}
}

// parseFrontmatter parses simple YAML frontmatter delimited by --- lines.
func parseFrontmatter(content string) (map[string]string, string) {
	fm := make(map[string]string)
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return fm, content
	}
	rest := normalized[4:]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return fm, content
	}
	header := rest[:idx]
	body := rest[idx+4:]
	if strings.HasPrefix(body, "\n") {
		body = body[1:]
	}
	lines := strings.Split(header, "\n")
	for i := 0; i < len(lines); i++ {
		rawLine := lines[i]
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:colon])
		v := strings.TrimSpace(line[colon+1:])
		if v == ">" || v == ">-" || v == ">+" || v == "|" || v == "|-" || v == "|+" {
			folded := strings.HasPrefix(v, ">")
			var block []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if next == "" {
					block = append(block, "")
					i++
					continue
				}
				if next[0] != ' ' && next[0] != '\t' {
					break
				}
				block = append(block, strings.TrimSpace(next))
				i++
			}
			if folded {
				v = strings.TrimSpace(strings.Join(block, " "))
			} else {
				v = strings.TrimSpace(strings.Join(block, "\n"))
			}
		} else {
			v = strings.Trim(v, `"'`)
		}
		fm[k] = v
	}
	return fm, body
}

func expandHomePath(p string) string {
	if p == "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" || p == "$HOME" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		return filepath.Join(home, p[2:])
	}
	if strings.HasPrefix(p, "$HOME/") || strings.HasPrefix(p, "$HOME\\") {
		return filepath.Join(home, p[6:])
	}
	return p
}
