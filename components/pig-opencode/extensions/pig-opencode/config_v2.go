package pigopencode

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ModelSelection represents OpenCode's ConfigModel.Selection, supporting both:
//   - shorthand string: "<providerID>/<modelID>[#<variant>]"
//   - explicit object:  {"providerID": "...", "model": "...", "variant": "..."}
type ModelSelection struct {
	ProviderID string `json:"providerID,omitempty"`
	Model      string `json:"model,omitempty"`
	Variant    string `json:"variant,omitempty"`
}

// ParseModelSelection parses a ConfigModel.Selection from raw JSON (string or object).
func ParseModelSelection(raw json.RawMessage) (ModelSelection, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ModelSelection{}, nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return ModelSelection{}, err
		}
		return ParseModelSelectionString(s), nil
	}
	var obj struct {
		ProviderID string `json:"providerID"`
		Provider   string `json:"provider"`
		Model      string `json:"model"`
		ModelID    string `json:"modelID"`
		Variant    string `json:"variant"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ModelSelection{}, err
	}
	ms := ModelSelection{
		ProviderID: strings.TrimSpace(obj.ProviderID),
		Model:      strings.TrimSpace(obj.Model),
		Variant:    strings.TrimSpace(obj.Variant),
	}
	if ms.ProviderID == "" {
		ms.ProviderID = strings.TrimSpace(obj.Provider)
	}
	if ms.Model == "" {
		ms.Model = strings.TrimSpace(obj.ModelID)
	}
	return ms, nil
}

// ParseModelSelectionString parses "<providerID>/<modelID>[#<variant>]" or "<modelID>[#<variant>]".
func ParseModelSelectionString(s string) ModelSelection {
	s = strings.TrimSpace(s)
	if s == "" {
		return ModelSelection{}
	}
	variant := ""
	if idx := strings.LastIndex(s, "#"); idx >= 0 {
		variant = strings.TrimSpace(s[idx+1:])
		s = strings.TrimSpace(s[:idx])
	}
	prov, mod := "", s
	if slash := strings.Index(s, "/"); slash >= 0 {
		prov = strings.TrimSpace(s[:slash])
		mod = strings.TrimSpace(s[slash+1:])
	}
	return ModelSelection{
		ProviderID: prov,
		Model:      mod,
		Variant:    variant,
	}
}

// String formats ModelSelection back to "<providerID>/<modelID>[#<variant>]".
func (m ModelSelection) String() string {
	base := m.Model
	if m.ProviderID != "" && m.Model != "" {
		base = m.ProviderID + "/" + m.Model
	} else if m.ProviderID != "" {
		base = m.ProviderID
	}
	if base != "" && m.Variant != "" {
		return base + "#" + m.Variant
	}
	return base
}

// IsEmpty reports whether no provider or model is set.
func (m ModelSelection) IsEmpty() bool {
	return m.ProviderID == "" && m.Model == ""
}

// UnmarshalJSON accepts either shorthand string or object form.
func (m *ModelSelection) UnmarshalJSON(data []byte) error {
	parsed, err := ParseModelSelection(data)
	if err != nil {
		return err
	}
	*m = parsed
	return nil
}

// RequestOverlay holds HTTP headers and extra JSON body fields overlaid on model requests.
type RequestOverlay struct {
	Settings map[string]any    `json:"settings,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     map[string]any    `json:"body,omitempty"`
}

// CompactionKeepConfig configures the uncompacted recent token budget.
type CompactionKeepConfig struct {
	Tokens *int `json:"tokens,omitempty"`
}

// CompactionBuffer represents either a percentage ("1%"-"99%") or a non-negative integer token count.
type CompactionBuffer struct {
	Percent *int `json:"-"`
	Tokens  *int `json:"-"`
	Raw     string
}

func (b *CompactionBuffer) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		b.Raw = s
		if strings.HasSuffix(s, "%") {
			n, err := strconv.Atoi(strings.TrimSuffix(s, "%"))
			if err != nil || n < 1 || n > 99 {
				return fmt.Errorf("compaction.buffer percent must be 1%%-99%%, got %q", s)
			}
			b.Percent = &n
			return nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return fmt.Errorf("compaction.buffer must be non-negative int or percent, got %q", s)
		}
		b.Tokens = &n
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	if n < 0 {
		return fmt.Errorf("compaction.buffer must be non-negative, got %d", n)
	}
	b.Tokens = &n
	b.Raw = strconv.Itoa(n)
	return nil
}

// CompactionConfig mirrors packages/schema/src/config/compaction.ts.
type CompactionConfig struct {
	Auto       *bool                `json:"auto,omitempty"`
	Prune      *bool                `json:"prune,omitempty"`
	Background *bool                `json:"background,omitempty"`
	Keep       CompactionKeepConfig `json:"keep,omitempty"`
	Buffer     *CompactionBuffer    `json:"buffer,omitempty"`
	Reserved   *int                 `json:"reserved,omitempty"`
}

// BackgroundEnabled reports whether background compaction pre-generation is enabled (default true).
func (c CompactionConfig) BackgroundEnabled() bool {
	if c.Background == nil {
		return true
	}
	return *c.Background
}

// LSPServerConfig mirrors packages/schema/src/config/lsp.ts.
type LSPServerConfig struct {
	Command        []string          `json:"command,omitempty"`
	Extensions     []string          `json:"extensions,omitempty"`
	Disabled       bool              `json:"disabled,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Initialization map[string]any    `json:"initialization,omitempty"`
}

// MCPTimeoutConfig holds granular MCP timeouts in milliseconds.
type MCPTimeoutConfig struct {
	Startup   int `json:"startup,omitempty"`
	Catalog   int `json:"catalog,omitempty"`
	Execution int `json:"execution,omitempty"`
}

// UnmarshalJSON supports both v1 integer ms (applies to startup/catalog/execution) and v2 object form.
func (t *MCPTimeoutConfig) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var single int
	if err := json.Unmarshal(data, &single); err == nil {
		if single > 0 {
			t.Startup = single
			t.Catalog = single
			t.Execution = single
		}
		return nil
	}
	type alias MCPTimeoutConfig
	var obj alias
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*t = MCPTimeoutConfig(obj)
	return nil
}

// MCPOAuthConfig mirrors packages/schema/src/mcp.ts remote oauth config (false | object).
type MCPOAuthConfig struct {
	Disabled              bool   `json:"-"`
	ClientID              string `json:"client_id,omitempty"`
	ClientSecret          string `json:"client_secret,omitempty"`
	Scope                 string `json:"scope,omitempty"`
	CallbackPort          *int   `json:"callback_port,omitempty"`
	RedirectURI           string `json:"redirect_uri,omitempty"`
	AuthServerMetadataURL string `json:"auth_server_metadata_url,omitempty"`
}

func (o *MCPOAuthConfig) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var b bool
	if err := json.Unmarshal(data, &b); err == nil {
		o.Disabled = !b
		return nil
	}
	type alias MCPOAuthConfig
	var obj alias
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*o = MCPOAuthConfig(obj)
	return nil
}

// ProviderCompatibility mirrors packages/schema/src/config/provider.ts ProviderCompatibility.
type ProviderCompatibility struct {
	ReasoningField            string `json:"reasoningField,omitempty"`
	RequireReasoning          *bool  `json:"requireReasoning,omitempty"`
	MaxTokensField            string `json:"maxTokensField,omitempty"`
	RequireFinishReason       *bool  `json:"requireFinishReason,omitempty"`
	RequireAssistantAfterTool *bool  `json:"requireAssistantAfterTool,omitempty"`
	SupportsPromptCacheKey    *bool  `json:"supportsPromptCacheKey,omitempty"`
	StreamUsage               *bool  `json:"streamUsage,omitempty"`
	CacheFormat               string `json:"cacheFormat,omitempty"`
	MediaInput                any    `json:"mediaInput,omitempty"`
}

// ModelCompatibility mirrors Model.Compatibility.
type ModelCompatibility struct {
	ProviderCompatibility
	SupportsThinkingBlockBinding *bool `json:"supportsThinkingBlockBinding,omitempty"`
	SupportsEffortUpdates        *bool `json:"supportsEffortUpdates,omitempty"`
	SupportsSystemUpdates        *bool `json:"supportsSystemUpdates,omitempty"`
}

// ModelCapabilities mirrors providers.<id>.models.<m>.capabilities.
type ModelCapabilities struct {
	Tools       *bool `json:"tools,omitempty"`
	Freeform    *bool `json:"freeform,omitempty"`
	Input       any   `json:"input,omitempty"`
	Output      any   `json:"output,omitempty"`
	Temperature *bool `json:"temperature,omitempty"`
	Reasoning   *bool `json:"reasoning,omitempty"`
}

// ModelVariantConfig mirrors providers.<id>.models.<m>.variants entries.
type ModelVariantConfig struct {
	ID       string            `json:"id"`
	Settings map[string]any    `json:"settings,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     map[string]any    `json:"body,omitempty"`
}

// ModelCostCache holds cache read/write token pricing.
type ModelCostCache struct {
	Read  float64 `json:"read,omitempty"`
	Write float64 `json:"write,omitempty"`
}

// ModelCostTier holds per-tier token pricing.
type ModelCostTier struct {
	Tier   string         `json:"tier,omitempty"`
	Input  float64        `json:"input,omitempty"`
	Output float64        `json:"output,omitempty"`
	Cache  ModelCostCache `json:"cache,omitempty"`
}

// ModelCostList supports either a single cost object or an array of cost tiers.
type ModelCostList []ModelCostTier

func (c *ModelCostList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []ModelCostTier
		if err := json.Unmarshal(data, &list); err != nil {
			return err
		}
		*c = list
		return nil
	}
	var single ModelCostTier
	if err := json.Unmarshal(data, &single); err != nil {
		return err
	}
	*c = []ModelCostTier{single}
	return nil
}

// FeatureFlags holds all known OpenCode feature flags.
var knownFeatureFlags = map[string]bool{
	"media_blob":             false,
	"recommended_api":        false,
	"model_speeds":           false,
	"full_codemode":          false,
	"home_memory":            false,
	"project_overlay":        false,
	"mcp_skills":             false,
	"compaction_jobs":        false,
	"sqlite_fts":             false,
	"todo":                   false,
	"opencode_api":           false,
	"subagent_join":          false,
	"codemode_shell_timeout": false,
	"litellm_gateways":       false,
}

// graduatedFeatureFlags are always on in OpenCode v2.7.0. Leftover
// experimental.<flag> entries in config are ignored, so false opt-outs no
// longer apply.
var graduatedFeatureFlags = map[string]bool{
	"subagent_join":          true,
	"codemode_shell_timeout": true,
	"opencode_api":           true,
	"compaction_jobs":        true,
	"litellm_gateways":       true,
}

// removedFeatureFlags were removed upstream and are ignored when present in config.
var removedFeatureFlags = map[string]bool{
	"no_project": true,
}

// ResolveFeatureFlags evaluates all OpenCode feature flags using upstream precedence:
//
//	OPENCODE_FLAGS env > experimental.<key> > experimental.all_flags > channel default.
//
// Channel default is true when OPENCODE_CHANNEL=local/dev or OPENCODE_TUI_CHANNEL=local/dev,
// false in releases.
func ResolveFeatureFlags(cfg *OpenCodeConfig) map[string]bool {
	out := make(map[string]bool, len(knownFeatureFlags))
	ch := strings.ToLower(strings.TrimSpace(os.Getenv("OPENCODE_CHANNEL")))
	if ch == "" {
		ch = strings.ToLower(strings.TrimSpace(os.Getenv("OPENCODE_TUI_CHANNEL")))
	}
	channelDefault := ch == "local" || ch == "dev"
	allFlags := cfg != nil && cfg.ExperimentalBool("all_flags")

	for name := range knownFeatureFlags {
		out[name] = channelDefault || allFlags || graduatedFeatureFlags[name]
	}
	if cfg != nil && cfg.Experimental != nil {
		for k, v := range cfg.Experimental {
			norm := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(k)), "-", "_")
			if norm == "all_flags" || norm == "policies" || norm == "part_rows" {
				continue
			}
			if graduatedFeatureFlags[norm] || removedFeatureFlags[norm] {
				continue
			}
			if b, ok := v.(bool); ok {
				out[k] = b
				out[norm] = b
			}
		}
	}
	if envRaw := strings.TrimSpace(os.Getenv("OPENCODE_FLAGS")); envRaw != "" {
		tokens := strings.FieldsFunc(envRaw, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == ';'
		})
		for _, tok := range tokens {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			neg := false
			if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "!") {
				neg = true
				tok = strings.TrimSpace(tok[1:])
			}
			tok = strings.ToLower(tok)
			if tok == "all" {
				for k := range out {
					out[k] = !neg || graduatedFeatureFlags[k]
				}
				continue
			}
			if graduatedFeatureFlags[tok] {
				continue
			}
			out[tok] = !neg
		}
	}
	for name := range graduatedFeatureFlags {
		out[name] = true
	}
	return out
}

// FeatureEnabled reports whether the named OpenCode feature flag is enabled.
func (cfg *OpenCodeConfig) FeatureEnabled(name string) bool {
	flags := ResolveFeatureFlags(cfg)
	return flags[strings.ToLower(strings.TrimSpace(name))]
}

var hexColorRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// SanitizeHexColor validates a #RRGGBB hex color, returning "" for invalid values
// (matching upstream packages/schema/src/config/agent.ts:19).
func SanitizeHexColor(raw string) string {
	s := strings.TrimSpace(raw)
	if hexColorRE.MatchString(s) {
		return s
	}
	return ""
}

// PatchGlobalShell updates the `shell` key in global opencode.json/opencode.jsonc in-place
// while preserving comments and surrounding JSONC formatting (Config.Patch {shell: string | null}).
func PatchGlobalShell(configPath string, shell *string) error {
	if strings.TrimSpace(configPath) == "" {
		gDir := globalConfigDir()
		if gDir == "" {
			return fmt.Errorf("cannot determine global opencode config directory")
		}
		jsoncPath := filepath.Join(gDir, "opencode.jsonc")
		jsonPath := filepath.Join(gDir, "opencode.json")
		if _, err := os.Stat(jsoncPath); err == nil {
			configPath = jsoncPath
		} else {
			configPath = jsonPath
		}
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			if shell == nil {
				return nil
			}
			if mkErr := os.MkdirAll(filepath.Dir(configPath), 0o755); mkErr != nil {
				return mkErr
			}
			valBytes, _ := json.Marshal(*shell)
			content := fmt.Sprintf("{\n  \"shell\": %s\n}\n", string(valBytes))
			return atomicWriteFile(configPath, []byte(content), 0o644)
		}
		return err
	}

	text := string(data)
	shellKeyRE := regexp.MustCompile(`(?m)^([ \t]*"shell"[ \t]*:[ \t]*)(?:"(?:\\.|[^"\\])*"|null)([ \t]*,?)`)
	if loc := shellKeyRE.FindStringSubmatchIndex(text); loc != nil {
		if shell == nil {
			// Remove the line containing "shell": ...
			lineStart := strings.LastIndex(text[:loc[0]], "\n") + 1
			lineEnd := strings.Index(text[loc[1]:], "\n")
			if lineEnd < 0 {
				text = text[:lineStart]
			} else {
				text = text[:lineStart] + text[loc[1]+lineEnd+1:]
			}
		} else {
			valBytes, _ := json.Marshal(*shell)
			prefix := text[loc[2]:loc[3]]
			suffix := text[loc[4]:loc[5]]
			text = text[:loc[0]] + prefix + string(valBytes) + suffix + text[loc[1]:]
		}
		return atomicWriteFile(configPath, []byte(text), 0o644)
	}

	if shell == nil {
		return nil
	}
	// Insert "shell" before the final closing brace.
	lastBrace := strings.LastIndex(text, "}")
	if lastBrace < 0 {
		return fmt.Errorf("invalid JSONC in %s: missing closing brace", configPath)
	}
	valBytes, _ := json.Marshal(*shell)
	before := strings.TrimRight(text[:lastBrace], " \t\r\n")
	needComma := len(before) > 0 && before[len(before)-1] != '{' && before[len(before)-1] != ','
	sep := ""
	if needComma {
		sep = ","
	}
	updated := before + sep + "\n  \"shell\": " + string(valBytes) + "\n" + text[lastBrace:]
	return atomicWriteFile(configPath, []byte(updated), 0o644)
}

// ComputeProjectOverlayID returns a stable project identifier for `~/.config/opencode/project/<project-id>/`.
func ComputeProjectOverlayID(cwd string) string {
	root := workspaceRoot(cwd)
	if root == "" {
		root = cwd
	}
	abs, err := filepath.Abs(root)
	if err == nil {
		root = abs
	}
	base := filepath.Base(root)
	clean := regexp.MustCompile(`[^a-zA-Z0-9._-]+`).ReplaceAllString(base, "-")
	clean = strings.Trim(clean, "-")
	if clean == "" {
		clean = "project"
	}
	return clean
}

// fetchRemoteText performs a bounded HTTP(S) GET for remote instructions or skill indexes.
func fetchRemoteText(rawURL string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}
	buf := make([]byte, 0, 8192)
	tmp := make([]byte, 4096)
	const maxRemoteBytes = 512 * 1024
	for {
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			if len(buf)+n > maxRemoteBytes {
				buf = append(buf, tmp[:maxRemoteBytes-len(buf)]...)
				break
			}
			buf = append(buf, tmp[:n]...)
		}
		if rerr != nil {
			break
		}
	}
	return string(buf), nil
}

// ParseFrontmatterEnhanced parses YAML frontmatter with fallback sanitization for unquoted colons
// and `[Tag]` values, and joins legacy `model` + `variant` into `model#variant`
// (matching upstream ConfigMarkdown.parse / joinLegacyVariant).
func ParseFrontmatterEnhanced(content string) (map[string]string, string) {
	fm, body := parseFrontmatter(content)
	if v := strings.TrimSpace(fm["variant"]); v != "" {
		if m := strings.TrimSpace(fm["model"]); m != "" && !strings.Contains(m, "#") {
			fm["model"] = m + "#" + v
		}
	}
	return fm, body
}

// ReferenceRepoCloneURL builds the GitHub clone URL for a reference repository,
// respecting OPENCODE_REPO_CLONE_GITHUB_BASE_URL (default https://github.com).
func ReferenceRepoCloneURL(repo string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return ""
	}
	if strings.HasPrefix(repo, "http://") || strings.HasPrefix(repo, "https://") || strings.HasPrefix(repo, "git@") || strings.HasPrefix(repo, "ssh://") {
		return repo
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("OPENCODE_REPO_CLONE_GITHUB_BASE_URL")), "/")
	if base == "" {
		base = "https://github.com"
	}
	repo = strings.TrimPrefix(repo, "/")
	if !strings.HasSuffix(repo, ".git") {
		repo += ".git"
	}
	return base + "/" + repo
}

// FormatNormalizationDiagnostics formats sorted v1-to-v2 normalization diagnostics.
func FormatNormalizationDiagnostics(diags []string) string {
	if len(diags) == 0 {
		return ""
	}
	cp := append([]string(nil), diags...)
	sort.Strings(cp)
	return strings.Join(cp, "\n")
}

// isFreeTierModel reports whether a model map represents an OpenCode hosted free-tier model
// (hidden when OPENCODE_DISABLE_FREE_MODELS=1|true, matching packages/core/src/model.ts:100
// and packages/core/src/plugin/provider/opencode.ts:195). Custom/local providers with 0 cost
// (e.g. Ollama, local stubs) are NOT hidden.
func isFreeTierModel(m map[string]any, id string) bool {
	lower := strings.ToLower(id)
	if strings.Contains(lower, ":free") || strings.HasSuffix(lower, "-free") {
		return true
	}
	prov, _ := m["provider"].(string)
	if !strings.EqualFold(strings.TrimSpace(prov), "opencode") {
		return false
	}
	if cost, ok := m["cost"].(map[string]any); ok {
		inCost, _ := cost["input"].(float64)
		outCost, _ := cost["output"].(float64)
		if inCost == 0 && outCost == 0 {
			if _, hasIn := cost["input"]; hasIn {
				return true
			}
		}
	}
	return false
}
