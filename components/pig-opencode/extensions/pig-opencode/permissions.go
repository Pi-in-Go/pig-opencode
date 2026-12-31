package pigopencode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// PermissionAction is the action for a permission rule: "allow", "deny", or "ask".
type PermissionAction string

const (
	ActionAllow PermissionAction = "allow"
	ActionDeny  PermissionAction = "deny"
	ActionAsk   PermissionAction = "ask"
)

// PermissionRule represents a single (permissionKey, pattern, action) rule.
// Rules are evaluated in order; the last matching rule wins.
type PermissionRule struct {
	Permission string
	Pattern    string
	Action     PermissionAction
}

// ManagedPolicyStatement mirrors upstream ConfigPolicy.Info with org-attributed message.
type ManagedPolicyStatement struct {
	Action   string // "provider.use", "tool.use", "integration.connect", "integration.use", "mcp.use", "skill.use", "plugin.use", "websearch.use"
	Resource string
	Effect   string // "allow" or "deny"
	Message  string // e.g. "Blocked by configuration policy" or "Blocked by <org>'s policy"
}

// PolicyDeny is a monotone deny rule that floats above override and fallback layers.
type PolicyDeny struct {
	Action   string
	Resource string
	Message  string
}

// CorrectedError is returned when the user rejects a permission request with feedback.
type CorrectedError struct {
	Feedback string
}

func (e *CorrectedError) Error() string {
	return e.Feedback
}

// DeclinedError is returned when the user rejects a permission request without feedback.
type DeclinedError struct {
	Permission string
	Pattern    string
}

func (e *DeclinedError) Error() string {
	return fmt.Sprintf("permission denied by user: %s on %q", e.Permission, truncateSingleLine(e.Pattern, 80))
}

var (
	windowsMachinePathRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}:(?:[A-Za-z]:/|//)`)
	universalPatternRE   = regexp.MustCompile(`^\*+(?: \*)?$`)
	siteOriginRE         = regexp.MustCompile(`(?i)^https?://[^/\\?#@\s*]+`)
)

// IsPathPermissionAction reports whether action's resources are file paths.
func IsPathPermissionAction(action string) bool {
	switch normalizePermissionKey(action) {
	case "external_directory", "read", "edit", "write", "patch":
		return true
	default:
		return false
	}
}

// IgnoresCase reports whether path matching should be case-insensitive
// (macOS volumes, Windows, or Windows machine paths like `win:C:/...`).
// Mirrors packages/core/src/permission/policy.ts:10-14.
func IgnoresCase(action, resource string) bool {
	return IgnoresCaseForOS(runtime.GOOS, action, resource)
}

// IgnoresCaseForOS is the GOOS-independent form of IgnoresCase for cross-OS testing.
func IgnoresCaseForOS(goos, action, resource string) bool {
	if !IsPathPermissionAction(action) {
		return false
	}
	return goos == "darwin" || goos == "windows" || windowsMachinePathRE.MatchString(resource)
}

// IsUniversalPattern reports whether pattern matches every possible string under
// WildcardMatch: one or more `*`, optionally followed by trailing ` *`.
func IsUniversalPattern(pattern string) bool {
	return universalPatternRE.MatchString(pattern)
}

// PermissionSite computes the "Allow always" patterns for a web URL matching
// upstream Permission.site (packages/core/src/permission.ts).
func PermissionSite(rawURL string) []string {
	if loc := siteOriginRE.FindStringIndex(rawURL); loc != nil {
		end := loc[1]
		if end == len(rawURL) || strings.ContainsRune(`/\\?#`, rune(rawURL[end])) {
			origin := rawURL[:end]
			return []string{origin, origin + "/*"}
		}
	}
	if strings.ContainsAny(rawURL, "*?") {
		return nil
	}
	return []string{rawURL}
}

// expandRulePattern expands ~/ and $HOME/ only for path actions, preserving
// shell and non-path resources verbatim (matching upstream agent.ts:111).
func expandRulePattern(action, pattern string) string {
	if IsPathPermissionAction(action) {
		return expandHomePath(pattern)
	}
	return pattern
}

// BuiltinAgentInfo describes a built-in OpenCode agent.
type BuiltinAgentInfo struct {
	Name        string
	Description string
	Mode        string // "primary" or "subagent"
	Hidden      bool
	Rules       []PermissionRule
}

// PlanDirectory returns the OpenCode v2.4.3 plan directory (~/.opencode/plan).
func PlanDirectory() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".opencode/plan"
	}
	return filepath.Join(home, ".opencode", "plan")
}

// normalizePermissionKey maps v1 and v2 tool permission keys onto canonical v2 names
// so both v1 (`bash`, `task`, `apply_patch`) and v2 (`shell`, `subagent`, `patch`)
// rules match identically in either direction.
func normalizePermissionKey(key string) string {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "bash", "shell":
		return "shell"
	case "task", "subagent":
		return "subagent"
	case "apply_patch", "patch":
		return "patch"
	default:
		return strings.TrimSpace(key)
	}
}

// BuiltinAgents returns the built-in OpenCode v2.4.3 agents.
func BuiltinAgents() map[string]BuiltinAgentInfo {
	defaults := defaultBasePermissionRules()
	planDir := filepath.ToSlash(PlanDirectory())
	return map[string]BuiltinAgentInfo{
		"build": {
			Name:        "build",
			Description: "The default agent. Executes tools based on configured permissions.",
			Mode:        "primary",
			Rules: append(cloneRules(defaults),
				PermissionRule{Permission: "question", Pattern: "*", Action: ActionAllow},
			),
		},
		"plan": {
			Name:        "plan",
			Description: "Read-only agent for exploring the codebase and planning work before implementation.",
			Mode:        "primary",
			Rules: append(cloneRules(defaults),
				PermissionRule{Permission: "question", Pattern: "*", Action: ActionAllow},
				PermissionRule{Permission: "edit", Pattern: "*", Action: ActionDeny},
				PermissionRule{Permission: "edit", Pattern: planDir + "/*", Action: ActionAllow},
				PermissionRule{Permission: "edit", Pattern: ".opencode/plans/*.md", Action: ActionAllow},
				PermissionRule{Permission: "edit", Pattern: "**/.opencode/plans/*.md", Action: ActionAllow},
				PermissionRule{Permission: "write", Pattern: "*", Action: ActionDeny},
				PermissionRule{Permission: "write", Pattern: planDir + "/*", Action: ActionAllow},
				PermissionRule{Permission: "write", Pattern: ".opencode/plans/*.md", Action: ActionAllow},
				PermissionRule{Permission: "write", Pattern: "**/.opencode/plans/*.md", Action: ActionAllow},
				PermissionRule{Permission: "patch", Pattern: "*", Action: ActionDeny},
				PermissionRule{Permission: "patch", Pattern: planDir + "/*", Action: ActionAllow},
				PermissionRule{Permission: "patch", Pattern: ".opencode/plans/*.md", Action: ActionAllow},
				PermissionRule{Permission: "patch", Pattern: "**/.opencode/plans/*.md", Action: ActionAllow},
				PermissionRule{Permission: "execute", Pattern: "*", Action: ActionDeny},
				PermissionRule{Permission: "opencode_api", Pattern: "*", Action: ActionDeny},
			),
		},
		"general": {
			Name:        "general",
			Description: "General-purpose agent for researching complex questions and executing multi-step tasks. Use this agent to execute multiple units of work in parallel.",
			Mode:        "subagent",
			Rules: append(cloneRules(defaults),
				PermissionRule{Permission: "question", Pattern: "*", Action: ActionDeny},
				PermissionRule{Permission: "todowrite", Pattern: "*", Action: ActionDeny},
			),
		},
		"explore": {
			Name:        "explore",
			Description: "Fast agent specialized for exploring codebases.",
			Mode:        "subagent",
			Rules: []PermissionRule{
				{Permission: "*", Pattern: "*", Action: ActionDeny},
				{Permission: "shell", Pattern: "*", Action: ActionAllow},
				{Permission: "grep", Pattern: "*", Action: ActionAllow},
				{Permission: "glob", Pattern: "*", Action: ActionAllow},
				{Permission: "webfetch", Pattern: "*", Action: ActionAllow},
				{Permission: "websearch", Pattern: "*", Action: ActionAllow},
				{Permission: "execute", Pattern: "*", Action: ActionAllow},
				{Permission: "read", Pattern: "*", Action: ActionAllow},
				{Permission: "read", Pattern: "*.env", Action: ActionAsk},
				{Permission: "read", Pattern: "*.env.*", Action: ActionAsk},
				{Permission: "read", Pattern: "*.env.example", Action: ActionAllow},
				{Permission: "subagent", Pattern: "*", Action: ActionDeny},
				{Permission: "external_directory", Pattern: "*", Action: ActionAllow},
			},
		},
	}
}

func defaultBasePermissionRules() []PermissionRule {
	return []PermissionRule{
		{Permission: "*", Pattern: "*", Action: ActionAllow},
		{Permission: "doom_loop", Pattern: "*", Action: ActionAsk},
		{Permission: "external_directory", Pattern: "*", Action: ActionAsk},
		{Permission: "question", Pattern: "*", Action: ActionDeny},
		{Permission: "read", Pattern: "*", Action: ActionAllow},
		{Permission: "read", Pattern: "*.env", Action: ActionAsk},
		{Permission: "read", Pattern: "*.env.*", Action: ActionAsk},
		{Permission: "read", Pattern: "*.env.example", Action: ActionAllow},
	}
}

func cloneRules(in []PermissionRule) []PermissionRule {
	out := make([]PermissionRule, len(in))
	copy(out, in)
	return out
}

// parsePermissionConfig converts a JSON-decoded permission value (v1 string/map
// or v2 array of {action, resource, effect}) into an ordered list of PermissionRules.
func parsePermissionConfig(raw any) []PermissionRule {
	var rules []PermissionRule
	switch v := raw.(type) {
	case string:
		if act := normalizeAction(v); act != "" {
			rules = append(rules, PermissionRule{Permission: "*", Pattern: "*", Action: act})
		}
	case []any:
		// v2.4.3 array format: [{ "action": "shell", "resource": "*", "effect": "deny" }]
		for _, item := range v {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			permStr, _ := obj["action"].(string)
			if permStr == "" {
				permStr, _ = obj["permission"].(string)
			}
			if permStr == "" {
				permStr = "*"
			}
			resStr, _ := obj["resource"].(string)
			if resStr == "" {
				resStr, _ = obj["pattern"].(string)
			}
			if resStr == "" {
				resStr = "*"
			}
			effStr, _ := obj["effect"].(string)
			if act := normalizeAction(effStr); act != "" {
				normPerm := normalizePermissionKey(permStr)
				rules = append(rules, PermissionRule{
					Permission: normPerm,
					Pattern:    expandRulePattern(normPerm, resStr),
					Action:     act,
				})
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, perm := range keys {
			normPerm := normalizePermissionKey(perm)
			val := v[perm]
			switch pv := val.(type) {
			case string:
				if act := normalizeAction(pv); act != "" {
					rules = append(rules, PermissionRule{Permission: normPerm, Pattern: "*", Action: act})
				}
			case map[string]any:
				pkeys := make([]string, 0, len(pv))
				for pk := range pv {
					pkeys = append(pkeys, pk)
				}
				sort.Strings(pkeys)
				for _, pat := range pkeys {
					if s, ok := pv[pat].(string); ok {
						if act := normalizeAction(s); act != "" {
							rules = append(rules, PermissionRule{
								Permission: normPerm,
								Pattern:    expandRulePattern(normPerm, pat),
								Action:     act,
							})
						}
					}
				}
			}
		}
	}
	return rules
}

func normalizeAction(s string) PermissionAction {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "allow":
		return ActionAllow
	case "deny":
		return ActionDeny
	case "ask":
		return ActionAsk
	default:
		return ""
	}
}

// SavedPermissionStore persists "Allow always" approvals per project directory.
type SavedPermissionStore struct {
	mu    sync.Mutex
	path  string
	rules []PermissionRule
}

// opencodeDataDir returns OpenCode's read-only data directory ($XDG_DATA_HOME/opencode
// or ~/.local/share/opencode). Used only for read-only inspection (never written to).
func opencodeDataDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", "opencode")
}

func savedPermissionsFile(cwd string) string {
	base := pigAgentDir()
	if base == "" {
		return ""
	}
	key := "default"
	if cwd != "" {
		key = strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(filepath.Clean(cwd))
		if len(key) > 96 {
			key = key[len(key)-96:]
		}
	}
	return filepath.Join(base, "opencode-permissions", key+".json")
}
func loadSavedPermissions(cwd string) *SavedPermissionStore {
	s := &SavedPermissionStore{path: savedPermissionsFile(cwd)}
	if s.path == "" {
		return s
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(data, &s.rules)
	return s
}

func (s *SavedPermissionStore) Rules() []PermissionRule {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneRules(s.rules)
}

func (s *SavedPermissionStore) Add(permission string, patterns []string) error {
	if s == nil || len(patterns) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	normPerm := normalizePermissionKey(permission)
	for _, pat := range patterns {
		if pat == "" {
			continue
		}
		dup := false
		for _, existing := range s.rules {
			if existing.Permission == normPerm && existing.Pattern == pat && existing.Action == ActionAllow {
				dup = true
				break
			}
		}
		if !dup {
			s.rules = append(s.rules, PermissionRule{
				Permission: normPerm,
				Pattern:    pat,
				Action:     ActionAllow,
			})
		}
	}
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.rules, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o600)
}

// PermissionEngine evaluates OpenCode layered permission policies:
//   - rules: ordered last-match-wins (builtin defaults -> config -> custom agent)
//   - restricts: monotone deny layer (cannot be undone by override or fallback)
//   - fallback: saved "Allow always" rules that settle `ask` without overriding `deny` or `allow`
//   - managedPolicies: earliest-loaded-wins org/config policy statements
//   - unattended: optional unattended ruleset settling `ask` when non-interactive (default denies)
type PermissionEngine struct {
	rules           []PermissionRule
	restricts       []PolicyDeny
	saved           *SavedPermissionStore
	managedPolicies []ManagedPolicyStatement
	unattended      []PermissionRule
	unattendedSet   bool
	shellPath       string
	nestedMu        sync.Mutex
	nestedParents   map[string]string
}

// NewPermissionEngine constructs an engine for the active agent + user overrides.
func NewPermissionEngine(agentName string, cfg *OpenCodeConfig) *PermissionEngine {
	builtins := BuiltinAgents()
	var rules []PermissionRule
	if bi, ok := builtins[agentName]; ok {
		rules = append(rules, bi.Rules...)
	} else {
		rules = append(rules, defaultBasePermissionRules()...)
	}
	var restricts []PolicyDeny
	var managed []ManagedPolicyStatement
	cwd := ""
	if cfg != nil {
		cwd = cfg.Cwd
		if len(cfg.PermissionRules) > 0 {
			rules = append(rules, cfg.PermissionRules...)
		}
		if custom, ok := cfg.CustomAgents[agentName]; ok {
			if custom.Permission != nil {
				rules = append(rules, parsePermissionConfig(custom.Permission)...)
			}
			if custom.Permissions != nil {
				rules = append(rules, parsePermissionConfig(custom.Permissions)...)
			}
		}
		// Managed policies and legacy PolicyRules float in the monotone restrict layer
		// so custom agent permissions or saved approvals can never undo them.
		if len(cfg.ManagedPolicies) > 0 {
			managed = append(managed, cfg.ManagedPolicies...)
		}
		for _, pr := range cfg.PolicyRules {
			if pr.Action == ActionDeny {
				restricts = append(restricts, PolicyDeny{
					Action:   pr.Permission,
					Resource: pr.Pattern,
					Message:  "Blocked by configuration policy",
				})
			}
		}
	}
	return &PermissionEngine{
		rules:           rules,
		restricts:       restricts,
		saved:           loadSavedPermissions(cwd),
		managedPolicies: managed,
		shellPath:       resolveShellForConfig(cfg),
		nestedParents:   make(map[string]string),
	}
}

func (pe *PermissionEngine) resolvedShell() string {
	if pe != nil && pe.shellPath != "" {
		return pe.shellPath
	}
	return defaultRuntimeShell()
}

// WithRestrict adds monotone deny rules that cannot be undone by override or fallback.
func (pe *PermissionEngine) WithRestrict(denies ...PolicyDeny) *PermissionEngine {
	if pe == nil || len(denies) == 0 {
		return pe
	}
	pe.restricts = append(pe.restricts, denies...)
	return pe
}

// WithSavedRules attaches an in-memory saved-approvals fallback store (useful in tests).
func (pe *PermissionEngine) WithSavedRules(rules ...PermissionRule) *PermissionEngine {
	if pe == nil {
		return pe
	}
	pe.saved = &SavedPermissionStore{rules: cloneRules(rules)}
	return pe
}

// WithUnattended enables unattended mode with an explicit ruleset settling `ask`.
func (pe *PermissionEngine) WithUnattended(rules ...PermissionRule) *PermissionEngine {
	if pe == nil {
		return pe
	}
	pe.unattended = cloneRules(rules)
	pe.unattendedSet = true
	return pe
}

// RegisterNested maps a nested Code Mode tool call ID to its parent call ID.
// Nested calls within nested calls resolve transitively to the outermost parent.
func (pe *PermissionEngine) RegisterNested(callID, parentID string) func() {
	if pe == nil || callID == "" || parentID == "" {
		return func() {}
	}
	pe.nestedMu.Lock()
	if pe.nestedParents == nil {
		pe.nestedParents = make(map[string]string)
	}
	if outer, ok := pe.nestedParents[parentID]; ok {
		parentID = outer
	}
	pe.nestedParents[callID] = parentID
	pe.nestedMu.Unlock()
	return func() {
		pe.nestedMu.Lock()
		delete(pe.nestedParents, callID)
		pe.nestedMu.Unlock()
	}
}

// ResolveNestedParent returns the attributed outer call ID for a nested call.
func (pe *PermissionEngine) ResolveNestedParent(callID string) string {
	if pe == nil || callID == "" {
		return callID
	}
	pe.nestedMu.Lock()
	defer pe.nestedMu.Unlock()
	if p, ok := pe.nestedParents[callID]; ok {
		return p
	}
	return callID
}

func matchRulePattern(normPerm, rulePat, resource string) bool {
	return matchRulePatternForOS(runtime.GOOS, normPerm, rulePat, resource)
}

func matchRulePatternForOS(goos, normPerm, rulePat, resource string) bool {
	ignoreCase := IgnoresCaseForOS(goos, normPerm, resource)
	normRes := resource
	normRule := rulePat
	if IsPathPermissionAction(normPerm) {
		normRes = filepath.ToSlash(expandHomePath(resource))
		normRule = filepath.ToSlash(expandHomePath(rulePat))
	}
	return WildcardMatchForOS(goos, normRes, normRule, ignoreCase)
}

func matchLastRule(rules []PermissionRule, normPerm, resource string) (PermissionRule, bool) {
	return matchLastRuleForOS(runtime.GOOS, rules, normPerm, resource)
}

func matchLastRuleForOS(goos string, rules []PermissionRule, normPerm, resource string) (PermissionRule, bool) {
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		rulePerm := normalizePermissionKey(r.Permission)
		if !WildcardMatchForOS(goos, normPerm, rulePerm, false) {
			continue
		}
		if matchRulePatternForOS(goos, normPerm, r.Pattern, resource) {
			return r, true
		}
	}
	return PermissionRule{}, false
}

// EvaluateManagedPolicy evaluates earliest-loaded-wins managed policies for
// (action, resource). Returns ("allow", "") when no statement matches.
func EvaluateManagedPolicy(policies []ManagedPolicyStatement, action, resource string) (string, string) {
	// Statements are stored with earliest-loaded LAST so reverse scan finds earliest-loaded first.
	for i := len(policies) - 1; i >= 0; i-- {
		p := policies[i]
		if p.Action == action && WildcardMatch(resource, p.Resource, false) {
			msg := p.Message
			if msg == "" {
				msg = "Blocked by configuration policy"
			}
			return p.Effect, msg
		}
	}
	return "allow", ""
}

// Evaluate returns the winning PermissionAction for (permission, pattern).
// Monotone restrict layer wins first; then last-match-wins rules; then saved
// fallback settles `ask` without overriding `deny` or `allow`.
func (pe *PermissionEngine) Evaluate(permission, pattern string) PermissionAction {
	act, _ := pe.EvaluateWithReason(permission, pattern)
	return act
}

// EvaluateForOS evaluates (permission, pattern) using the case-sensitivity rules of goos
// ("darwin", "linux", "windows") so tests on any OS verify all three platforms.
func (pe *PermissionEngine) EvaluateForOS(goos, permission, pattern string) PermissionAction {
	if pe == nil {
		return ActionAsk
	}
	normPerm := normalizePermissionKey(permission)
	for i := len(pe.restricts) - 1; i >= 0; i-- {
		d := pe.restricts[i]
		if WildcardMatchForOS(goos, normPerm, normalizePermissionKey(d.Action), false) && matchRulePatternForOS(goos, normPerm, d.Resource, pattern) {
			return ActionDeny
		}
	}
	primary, found := matchLastRuleForOS(goos, pe.rules, normPerm, pattern)
	if found && primary.Action != ActionAsk {
		return primary.Action
	}
	if pe.saved != nil {
		if fb, ok := matchLastRuleForOS(goos, pe.saved.Rules(), normPerm, pattern); ok {
			return fb.Action
		}
	}
	if found {
		return primary.Action
	}
	return ActionAsk
}

func (pe *PermissionEngine) EvaluateWithReason(permission, pattern string) (PermissionAction, string) {
	if pe == nil {
		return ActionAsk, ""
	}
	normPerm := normalizePermissionKey(permission)
	// 1. Managed policies (`tool.use` with `<tool>:<input>` resource).
	if len(pe.managedPolicies) > 0 {
		res := normPerm + ":" + pattern
		if eff, msg := EvaluateManagedPolicy(pe.managedPolicies, "tool.use", res); eff == "deny" {
			return ActionDeny, msg
		}
	}

	// 2. Monotone restrict layer (cannot be undone by override or fallback).
	for i := len(pe.restricts) - 1; i >= 0; i-- {
		d := pe.restricts[i]
		if WildcardMatch(normPerm, normalizePermissionKey(d.Action), false) && matchRulePattern(normPerm, d.Resource, pattern) {
			return ActionDeny, d.Message
		}
	}

	// 3. Base + override rules (last-match-wins).
	primary, found := matchLastRule(pe.rules, normPerm, pattern)
	if found && primary.Action != ActionAsk {
		return primary.Action, ""
	}

	// 4. Fallback layer (saved "Allow always" approvals settle `ask` only).
	if pe.saved != nil {
		if fb, ok := matchLastRule(pe.saved.Rules(), normPerm, pattern); ok {
			return fb.Action, ""
		}
	}
	if found {
		return primary.Action, ""
	}
	return ActionAsk, ""
}

// EvaluateAll combines evaluations across multiple resources under the effect
// lattice `deny > ask > allow` (matching upstream PermissionPolicy.evaluateAll).
func (pe *PermissionEngine) EvaluateAll(permission string, resources []string) PermissionAction {
	if len(resources) == 0 {
		return ActionAllow
	}
	hasAsk := false
	for _, r := range resources {
		eff := pe.Evaluate(permission, r)
		if eff == ActionDeny {
			return ActionDeny
		}
		if eff == ActionAsk {
			hasAsk = true
		}
	}
	if hasAsk {
		return ActionAsk
	}
	return ActionAllow
}

func foldReachableEffects(initial map[PermissionAction]bool, rules []PermissionRule, normPerm string) map[PermissionAction]bool {
	reachable := make(map[PermissionAction]bool, len(initial))
	for k, v := range initial {
		if v {
			reachable[k] = true
		}
	}
	for _, r := range rules {
		if !WildcardMatch(normPerm, normalizePermissionKey(r.Permission), false) {
			continue
		}
		if IsUniversalPattern(r.Pattern) {
			reachable = map[PermissionAction]bool{r.Action: true}
			continue
		}
		reachable[r.Action] = true
	}
	return reachable
}

// ReachableEffects computes a sound over-approximation of effects Evaluate can
// return for any resource of permission (matching PermissionPolicy.reachableEffects).
func (pe *PermissionEngine) ReachableEffects(permission string) map[PermissionAction]bool {
	if pe == nil {
		return map[PermissionAction]bool{ActionAsk: true}
	}
	normPerm := normalizePermissionKey(permission)
	reachable := foldReachableEffects(map[PermissionAction]bool{ActionAsk: true}, pe.rules, normPerm)

	// Fallback settles `ask` if reachable.
	if reachable[ActionAsk] && pe.saved != nil {
		savedRules := pe.saved.Rules()
		if len(savedRules) > 0 {
			savedReachable := foldReachableEffects(map[PermissionAction]bool{ActionAsk: true}, savedRules, normPerm)
			delete(reachable, ActionAsk)
			for eff := range savedReachable {
				reachable[eff] = true
			}
		}
	}

	// Monotone restrict layer.
	for _, d := range pe.restricts {
		if !WildcardMatch(normPerm, normalizePermissionKey(d.Action), false) {
			continue
		}
		if IsUniversalPattern(d.Resource) {
			return map[PermissionAction]bool{ActionDeny: true}
		}
		reachable[ActionDeny] = true
	}
	return reachable
}

// IsActionDenied returns true only when every resource for permission is
// guaranteed to evaluate to `deny` (matching PermissionPolicy.isActionDenied).
func (pe *PermissionEngine) IsActionDenied(permission string) bool {
	effects := pe.ReachableEffects(permission)
	return len(effects) == 1 && effects[ActionDeny]
}

// ScopedRules returns live non-universal rules matching permission that have
// not been superseded by a later universal rule.
func (pe *PermissionEngine) ScopedRules(permission string) []PermissionRule {
	if pe == nil {
		return nil
	}
	normPerm := normalizePermissionKey(permission)
	var out []PermissionRule
	for _, r := range pe.rules {
		if !WildcardMatch(normPerm, normalizePermissionKey(r.Permission), false) {
			continue
		}
		if IsUniversalPattern(r.Pattern) {
			out = nil
			continue
		}
		out = append(out, r)
	}
	return out
}

// Check enforces permission for a tool invocation. If action is "deny", returns
// an error. If action is "ask" and ctx has UI, prompts via inline FormDialog
// (once / always / reject + optional feedback) with fallback to ctx.Confirm.
func (pe *PermissionEngine) Check(ctx sdk.Context, permission, pattern, agentName string) error {
	return pe.check(ctx, permission, pattern, agentName, nil)
}

// CheckWithSavePatterns enforces permission like Check, but records
// saveOverride for "Allow always" instead of deriving them from pattern (used by
// opencode_api so saved approvals match the curated route pattern such as
// "GET /api/session/*").
func (pe *PermissionEngine) CheckWithSavePatterns(ctx sdk.Context, permission, pattern string, saveOverride []string, agentName string) error {
	return pe.check(ctx, permission, pattern, agentName, saveOverride)
}

func (pe *PermissionEngine) check(ctx sdk.Context, permission, pattern, agentName string, saveOverride []string) error {
	normPerm := normalizePermissionKey(permission)

	// Plan mode additionally blocks mutating shell/bash commands and Code Mode execution.
	if agentName == "plan" && normPerm == "shell" && isMutatingBashCommand(pattern) {
		return fmt.Errorf("permission denied in plan mode: mutating shell command %q is disallowed; switch to /build to make changes", truncateSingleLine(pattern, 80))
	}
	if normPerm == "execute" {
		if agentName == "plan" {
			return fmt.Errorf("permission denied in plan mode: execute tool is disallowed; switch to /build to run Code Mode")
		}
		if agentName != "explore" && (pe.IsActionDenied("shell") || pe.IsActionDenied("edit")) {
			return fmt.Errorf("permission denied: execute requires shell and edit permissions (agent: %s)", agentName)
		}
	}
	if normPerm == "shell" {
		scan := ScanShellCommandForShell(pattern, pe.resolvedShell(), "")
		if scan.Opaque {
			// If any shell deny rule exists, fail closed with UnverifiableError;
			// otherwise request external_directory: * and shell on raw command with save: undefined.
			if pe.ReachableEffects("shell")[ActionDeny] {
				return &ShellUnverifiableError{Reason: scan.Reason}
			}
			if err := pe.Check(ctx, "external_directory", "*", agentName); err != nil {
				return err
			}
		} else if len(scan.Commands) > 0 {
			// Evaluate each scanned subcommand under the deny > ask > allow lattice
			// (matching OpenCode packages/core/src/shell/permissions.ts:16-60).
			eff := pe.EvaluateAll("shell", scan.Commands)
			if eff == ActionDeny {
				return fmt.Errorf("permission denied: %s on %q (agent: %s)", permission, truncateSingleLine(pattern, 80), agentName)
			}
			if eff == ActionAllow {
				return nil
			}
			// eff == ActionAsk falls through to the interactive prompt below.
		}
	}

	action, reason := pe.EvaluateWithReason(normPerm, pattern)
	if normPerm == "shell" {
		scan := ScanShellCommandForShell(pattern, pe.resolvedShell(), "")
		if scan.Opaque {
			action, reason = pe.EvaluateWithReason("shell", pattern)
		} else if len(scan.Commands) == 0 {
			action = ActionAllow
		} else {
			action = pe.EvaluateAll("shell", scan.Commands)
		}
	}
	switch action {
	case ActionAllow:
		return nil
	case ActionDeny:
		if reason != "" {
			return fmt.Errorf("%s: %s on %q", reason, permission, truncateSingleLine(pattern, 80))
		}
		if agentName == "plan" && (normPerm == "edit" || normPerm == "write" || normPerm == "patch") {
			return fmt.Errorf("Cannot use %s to modify files outside the Plan directory: %s", permission, PlanDirectory())
		}
		return fmt.Errorf("permission denied: %s on %q (agent: %s)", permission, truncateSingleLine(pattern, 80), agentName)
	case ActionAsk:
		if ctx.HasUI() {
			savePatterns := saveOverride
			if savePatterns == nil {
				savePatterns = computeSavePatternsForShell(normPerm, pattern, pe.resolvedShell())
			}
			options := []sdk.FormOption{
				{Value: "once", Label: "Allow once"},
			}
			if len(savePatterns) > 0 {
				options = append(options, sdk.FormOption{
					Value:       "always",
					Label:       "Allow always",
					Description: strings.Join(savePatterns, ", "),
				})
			}
			options = append(options, sdk.FormOption{Value: "reject", Label: "Reject"})
			resp, err := ctx.FormDialog(sdk.FormDialogRequest{
				Title:  "Permission required",
				Inline: true,
				Sections: []sdk.FormSection{{
					ID:          "opencode-permission",
					Title:       permission,
					Description: truncateSingleLine(pattern, 200),
					Fields: []sdk.FormField{
						{
							ID:       "decision",
							Kind:     "radio",
							Label:    fmt.Sprintf("Agent %q requests %s", agentName, permission),
							Required: true,
							Default:  "once",
							Options:  options,
						},
						{
							ID:          "reason",
							Kind:        "text",
							Label:       "Feedback (optional)",
							Placeholder: "Tell the model what to do differently...",
						},
					},
				}},
			})
			if err == nil {
				if !resp.Submitted {
					// Upstream packages/core/src/permission.ts:301-306, 345-366:
					// plain rejection without feedback aborts the turn immediately.
					ctx.Abort()
					return &DeclinedError{Permission: permission, Pattern: pattern}
				}
				decision, _ := resp.Values["decision"].(string)
				feedback := strings.TrimSpace(fmt.Sprint(resp.Values["reason"]))
				if resp.Values["reason"] == nil {
					feedback = ""
				}
				switch decision {
				case "once":
					return nil
				case "always":
					if pe.saved != nil && len(savePatterns) > 0 {
						_ = pe.saved.Add(normPerm, savePatterns)
					}
					return nil
				default:
					// Upstream permission.ts:304-305, 348: rejection WITH feedback returns
					// CorrectedError as tool output so the model continues with user guidance;
					// plain rejection without feedback aborts the turn (DeclinedError).
					if feedback != "" {
						return &CorrectedError{Feedback: feedback}
					}
					ctx.Abort()
					return &DeclinedError{Permission: permission, Pattern: pattern}
				}
			}
			// Fallback to ctx.Confirm when FormDialog is not supported by the host.
			cResp, cErr := ctx.Confirm(
				fmt.Sprintf("Allow %s?", permission),
				fmt.Sprintf("Agent %q requests %s on %s", agentName, permission, truncateSingleLine(pattern, 120)),
			)
			if cErr != nil {
				return fmt.Errorf("permission prompt failed for %s: %w", permission, cErr)
			}
			if allowed, ok := cResp.(bool); ok && allowed {
				return nil
			}
			ctx.Abort()
			return &DeclinedError{Permission: permission, Pattern: pattern}
		}
		// Unattended / non-interactive mode: settle `ask` against unattended ruleset if set,
		// otherwise deny when unattended mode is active (matching Permission.Unattended).
		if pe.unattendedSet {
			if r, ok := matchLastRule(pe.unattended, normPerm, pattern); ok && r.Action == ActionAllow {
				return nil
			}
			return fmt.Errorf("Permission %s needs approval, and nobody is present to give it", permission)
		}
		return fmt.Errorf("Permission %s needs approval, and nobody is present to give it", permission)
	default:
		return nil
	}
}

func computeSavePatterns(normPerm, pattern string) []string {
	return computeSavePatternsForShell(normPerm, pattern, defaultRuntimeShell())
}

// computeSavePatternsForShell derives the "Allow always" patterns matching OpenCode v2.4.3:
//   - shell: ShellParse.scan save patterns (packages/core/src/shell/parse.ts:239-259, 648-654)
//   - webfetch: Permission.site(url) (packages/core/src/permission.ts:105-109)
//   - read / edit / write / patch: ["*"] on local machine (packages/core/src/file-access.ts:76,370; file-write.ts:76)
//   - glob / grep / websearch: ["*"] (tool/plugin/{glob,grep,websearch}.ts)
//   - external_directory: [pattern] (`<dir>/*`, file-access.ts:64,282)
//   - subagent / skill: [pattern] (tool/plugin/subagent.ts:106; skill.ts:332-334)
func computeSavePatternsForShell(normPerm, pattern, shell string) []string {
	if normPerm == "webfetch" || strings.HasPrefix(pattern, "http://") || strings.HasPrefix(pattern, "https://") {
		return PermissionSite(pattern)
	}
	if normPerm == "shell" || normPerm == "bash" {
		return ComputeShellSavePatterns(pattern, shell, "")
	}
	switch normPerm {
	case "read", "edit", "write", "patch", "glob", "grep", "websearch", "execute", "todowrite", "question", "doom_loop":
		return []string{"*"}
	case "external_directory":
		if pattern == "" || pattern == "*" {
			return nil
		}
		return []string{pattern}
	case "subagent", "task", "skill":
		if pattern == "" {
			return []string{"*"}
		}
		return []string{pattern}
	case "opencode_api":
		if pattern == "" {
			return nil
		}
		return []string{pattern}
	}
	if pattern == "" {
		return []string{"*"}
	}
	return []string{pattern}
}

func splitShellSubcommands(cmd string) []string {
	var parts []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble {
			if (c == '&' && i+1 < len(cmd) && cmd[i+1] == '&') || (c == '|' && i+1 < len(cmd) && cmd[i+1] == '|') {
				if s := strings.TrimSpace(cur.String()); s != "" {
					parts = append(parts, s)
				}
				cur.Reset()
				i++
				continue
			}
			if c == ';' || c == '|' {
				if s := strings.TrimSpace(cur.String()); s != "" {
					parts = append(parts, s)
				}
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(c)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		parts = append(parts, s)
	}
	return parts
}

// isMutatingBashCommand detects common mutating shell commands in plan mode.
func isMutatingBashCommand(cmd string) bool {
	lower := strings.ToLower(strings.TrimSpace(cmd))
	if lower == "" {
		return false
	}
	// Redirections that write files.
	if strings.Contains(lower, " > ") || strings.Contains(lower, ">>") || strings.Contains(lower, " | tee ") {
		return true
	}
	mutatingPrefixes := []string{
		"rm ", "rm\t", "mv ", "cp ", "mkdir ", "rmdir ", "touch ", "chmod ", "chown ",
		"git commit", "git push", "git reset", "git checkout", "git merge", "git rebase",
		"git cherry-pick", "git revert", "git clean", "git rm", "git add", "git apply",
		"sed -i", "perl -i", "npm install", "npm i ", "yarn add", "pnpm add", "go get",
		"pip install", "cargo add",
	}
	for _, p := range mutatingPrefixes {
		if strings.HasPrefix(lower, p) || strings.Contains(lower, "&& "+p) || strings.Contains(lower, "; "+p) {
			return true
		}
	}
	return false
}

// globMatch matches pattern against text supporting *, ?, and trailing ` *`.
func globMatch(pattern, text string) bool {
	return WildcardMatch(text, pattern, false)
}

// WildcardMatch implements upstream Wildcard.match (packages/core/src/util/wildcard.ts):
// - normalizes `\` to `/` in both input and pattern
// - `*` matches any chars (including newlines), `?` matches single char
// - trailing ` *` matches optional arguments `( .*)?`, so `git *` matches bare `git`
// - case-insensitive on Windows or when ignoreCase is true
func WildcardMatch(input, pattern string, ignoreCase bool) bool {
	return WildcardMatchForOS(runtime.GOOS, input, pattern, ignoreCase)
}

// WildcardMatchForOS is the GOOS-independent form of WildcardMatch for cross-OS testing.
func WildcardMatchForOS(goos, input, pattern string, ignoreCase bool) bool {
	if pattern == "*" || pattern == "**" {
		return true
	}
	normInput := strings.ReplaceAll(input, "\\", "/")
	normPat := strings.ReplaceAll(pattern, "\\", "/")
	if goos == "windows" || ignoreCase {
		normInput = strings.ToLower(normInput)
		normPat = strings.ToLower(normPat)
	}
	// Trailing ` *` matches optional arguments: `git *` matches both `git` and `git status`.
	if strings.HasSuffix(normPat, " *") {
		prefix := normPat[:len(normPat)-2]
		if matchWildcard(prefix, normInput) {
			return true
		}
	}
	return matchWildcard(normPat, normInput)
}

func matchWildcard(pat, str string) bool {
	pIdx, sIdx := 0, 0
	starIdx, matchIdx := -1, 0

	for sIdx < len(str) {
		if pIdx < len(pat) && (pat[pIdx] == '?' || pat[pIdx] == str[sIdx]) {
			pIdx++
			sIdx++
		} else if pIdx < len(pat) && pat[pIdx] == '*' {
			// Collapse consecutive '*' (including '**').
			for pIdx < len(pat) && pat[pIdx] == '*' {
				pIdx++
			}
			starIdx = pIdx - 1
			matchIdx = sIdx
		} else if starIdx != -1 {
			pIdx = starIdx + 1
			matchIdx++
			sIdx = matchIdx
		} else {
			return false
		}
	}
	for pIdx < len(pat) && pat[pIdx] == '*' {
		pIdx++
	}
	return pIdx == len(pat)
}

func truncateSingleLine(s string, maxLen int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "…"
}
