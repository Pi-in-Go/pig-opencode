package pigopencode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// fileSnapshot captures a file's pre-edit state for /undo and /redo.
// Snapshots are held strictly in memory by this installation and scoped to WorkspaceRoot.
type fileSnapshot struct {
	Path          string
	RelPath       string
	WorkspaceRoot string
	Existed       bool
	Content       []byte
	Mode          os.FileMode
}

// undoFrame captures all file edits and conversation tree anchors for one turn.
type undoFrame struct {
	// Files maps absPath -> pre-turn snapshot (for undo) or pre-undo snapshot (for redo).
	Files map[string]fileSnapshot
	// LeafID is the leaf entry ID at the end of this turn (used to restore on /redo).
	LeafID string
	// PromptText is the user message text reverted by /undo (restored into the composer).
	PromptText string
}

type runtimeState struct {
	mu               sync.RWMutex
	cwd              string
	cfg              *OpenCodeConfig
	agent            string
	leftPlanMode     bool
	theme            string
	speed            string
	recentModels     []string
	todos            []TodoItem
	modifiedFiles    []string
	modifiedSet      map[string]bool
	readFiles        map[string]bool
	seenInstructions map[string]bool
	subagentDepth    int
	subagentSessions map[string]*subagentSession
	registeredMCPs   []string
	customCmdsBound  bool

	// Turn-level undo/redo state.
	currentTurnFiles map[string]fileSnapshot
	undoStack        []undoFrame
	redoStack        []undoFrame
	// Active session goal (/goal), fork notice, queued prompts, and switch sequence.
	goal          *GoalState
	forkNotice    string
	queuedPrompts []string
	switchSeq     int
	lastModelSpec string
	runStepCount  int
	lsp           *lspManager
	bgShells      *bgShellManager
	compaction    *compactionState
}

func newRuntimeState(cwd string) *runtimeState {
	cfg := LoadOpenCodeConfig(cwd)
	agent := cfg.DefaultAgent
	if agent == "" {
		agent = "build"
	}
	theme := cfg.Theme
	if theme == "" {
		theme = "opencode"
	}
	seen := make(map[string]bool)
	for _, inst := range cfg.InstructionFiles {
		seen[inst.Path] = true
	}
	return &runtimeState{
		cwd:              cwd,
		cfg:              cfg,
		agent:            agent,
		theme:            theme,
		modifiedSet:      make(map[string]bool),
		readFiles:        make(map[string]bool),
		seenInstructions: seen,
		subagentSessions: make(map[string]*subagentSession),
		currentTurnFiles: make(map[string]fileSnapshot),
		lsp:              newLSPManager(),
		bgShells:         newBgShellManager(),
		compaction:       newCompactionState(),
	}
}

// Extension returns the fused pig-opencode PiG extension.
func Extension() *sdk.Extension {
	ext := sdk.New("pig-opencode")
	state := newRuntimeState("")

	state.registerTools(ext)
	state.registerV2Tools(ext)
	state.registerCommands(ext)
	state.registerV2Commands(ext)
	state.registerShortcuts(ext)
	state.registerFlags(ext)

	ext.OnSessionStart(func(ctx sdk.Context, _ map[string]any) (any, error) {
		cwd := ctx.Cwd()
		trusted, trustErr := projectTrustStatus(ctx)
		state.reloadForCwdWithTrust(cwd, trusted)
		state.applyStartupFlags(ctx)
		cfg := state.getConfig()
		if !trusted && !envTruthy("OPENCODE_DISABLE_PROJECT_CONFIG") {
			if trustErr == nil || !ctx.HasUI() {
				if ignored := DetectUntrustedProjectResources(cwd); len(ignored) > 0 {
					safeNotify(ctx, fmt.Sprintf("Project config (%s) was not loaded because this project is not trusted. Run /trust to enable it.", strings.Join(ignored, ", ")), "warning")
				}
			}
		}
		state.mu.Lock()
		bindCustom := !state.customCmdsBound
		state.customCmdsBound = true
		state.mu.Unlock()
		if bindCustom {
			state.registerCustomCommands(ext, cfg)
		}

		state.registerConfiguredMCPServers(ctx, cfg)
		state.registerConfiguredProviders(ctx, cfg)
		state.syncActiveTools(ctx, "")
		if ctx.HasUI() {
			ctx.SetTitle("OpenCode")
			_ = ctx.RegisterSprite(OpenCodeSpriteDefinition())
			_ = ctx.SetLogin(OpenCodeLoginDefinition())
			_ = ctx.AddAutocompleteProvider(state.autocompleteFactory)
			_, _ = ctx.OnThemeChange(func(tctx sdk.Context, theme sdk.UITheme) {
				mapped := mapHostThemeToOpenCode(theme)
				if mapped != "" && !strings.EqualFold(mapped, state.getTheme()) {
					state.setTheme(tctx, mapped)
				}
			})
		}
		state.publishStatus(ctx)
		state.publishModelsDevStatus(ctx)
		return nil, nil
	})

	ext.OnEvent(sdk.EventSessionBeforeSwitch, func(ctx sdk.Context, _ map[string]any) (any, error) {
		state.checkLocationMissing(ctx)
		return nil, nil
	})

	ext.OnEvent(sdk.EventSessionTree, func(ctx sdk.Context, _ map[string]any) (any, error) {
		state.checkLocationMissing(ctx)
		return nil, nil
	})

	ext.OnEvent(sdk.EventBeforeProviderHeaders, state.applyBeforeProviderHeaders)
	ext.OnEvent(sdk.EventBeforeProviderRequest, state.applyBeforeProviderRequest)
	ext.OnEvent(sdk.EventContext, state.applyMaxStepsContext)
	ext.OnEvent(sdk.EventSessionBeforeCompact, state.handleSessionBeforeCompact)
	ext.OnEvent(sdk.EventSessionCompact, func(_ sdk.Context, _ map[string]any) (any, error) {
		state.compaction.setCompacting(false)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionCompactFailed, func(_ sdk.Context, _ map[string]any) (any, error) {
		state.compaction.setCompacting(false)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionShutdown, func(_ sdk.Context, _ map[string]any) (any, error) {
		state.compaction.shutdown()
		state.lsp.shutdownAll()
		state.getBgShells().shutdownAll()
		return nil, nil
	})

	ext.OnEvent(sdk.EventModelSelect, func(ctx sdk.Context, data map[string]any) (any, error) {
		modelID := ""
		providerID := ""
		if m, ok := data["model"].(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				modelID = id
			}
			if p, ok := m["provider"].(string); ok {
				providerID = p
			}
		}
		if modelID != "" {
			spec := modelID
			if providerID != "" && !strings.Contains(modelID, "/") {
				spec = providerID + "/" + modelID
			}
			state.mu.Lock()
			prevSpec := state.lastModelSpec
			state.lastModelSpec = spec
			state.mu.Unlock()
			if prevSpec != "" && prevSpec != spec {
				state.publishSwitch(ctx, "model", prevSpec, spec)
			}
			state.recordRecentModel(spec)
		}
		state.syncActiveTools(ctx, modelID)
		return nil, nil
	})

	ext.OnEvent(sdk.EventBeforeAgentStart, func(ctx sdk.Context, data map[string]any) (any, error) {
		cwd := state.effectiveCwd(ctx)
		cfg := state.getConfig()
		state.mu.Lock()
		agent := state.agent
		if agent == "" {
			agent = "build"
		}
		leftPlan := state.leftPlanMode
		state.leftPlanMode = false
		// Start fresh snapshot tracking for this turn; committing any staged revert clears redoStack.
		if len(state.currentTurnFiles) > 0 {
			state.undoStack = append(state.undoStack, undoFrame{Files: state.currentTurnFiles})
			state.currentTurnFiles = make(map[string]fileSnapshot)
		}
		state.redoStack = nil
		state.runStepCount = 0
		state.mu.Unlock()
		state.publishRevertStatus(ctx)
		state.checkLocationMissing(ctx)
		providerID := safeModelProvider(ctx)
		modelID := safeModelID(ctx)
		if modelID == "" {
			modelID = safeModelQualified(ctx)
		}
		state.syncActiveTools(ctx, modelID)
		prompt := BuildSystemPromptWithModel(cwd, providerID, modelID, agent, leftPlan, cfg)
		if g := state.getGoal(); g != nil && g.Status == "active" {
			prompt += "\n" + formatGoalReminder(g.Objective) + "\n"
		}
		if hm := EnsureHomeMemoryWorkspace(cfg); hm != "" {
			prompt += "\n" + hm + "\n"
		}
		if mcpInstr := state.buildMCPInstructionsPrompt(ctx, cfg); mcpInstr != "" {
			prompt += "\n" + mcpInstr + "\n"
		}
		if cmSummary := state.buildCodeModeSummaryPrompt(ctx, cfg); cmSummary != "" {
			prompt += "\n" + cmSummary + "\n"
		}
		state.mu.Lock()
		fn := state.forkNotice
		state.forkNotice = ""
		state.mu.Unlock()
		if fn != "" {
			prompt += "\n" + fn + "\n"
		}
		if opts, ok := data["systemPromptOptions"].(map[string]any); ok {
			if sections, ok := opts["sections"].(*sdk.SystemPromptSections); ok && sections != nil {
				sections.Set("opencode", prompt)
				return nil, nil
			}
			if sections, ok := opts["sections"].(map[string]any); ok && sections != nil {
				sections["opencode"] = prompt
				return nil, nil
			}
			opts["appendSystemPrompt"] = prompt
			return nil, nil
		}
		return map[string]any{
			"appendSystemPrompt": prompt,
		}, nil
	})

	ext.OnEvent(sdk.EventAgentStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		state.popQueuedOnStart(ctx)
		return nil, nil
	})

	ext.OnEvent(sdk.EventAgentEnd, func(ctx sdk.Context, _ map[string]any) (any, error) {
		state.commitCurrentTurnSnapshots(ctx)
		state.maybeAutoTitleSession(ctx)
		state.reconcileQueuedPrompts(ctx)
		state.maybeHandleCompactionOnAgentEnd(ctx)
		return nil, nil
	})

	ext.OnEvent(sdk.EventAgentBeforeSettle, state.handleGoalBeforeSettle)

	// Upstream packages/core/src/tool/mcp.ts:63-69: enforce permission rules on every
	// MCP tool call (`mcp__<server>__<tool>` normalized to `mcp_<server>_<tool>`).
	ext.OnEvent(sdk.EventToolCall, func(ctx sdk.Context, data map[string]any) (any, error) {
		if state.isAtMaxSteps() {
			return map[string]any{
				"block":  true,
				"reason": "Maximum steps reached for this agent; tools are disabled until next user input.",
			}, nil
		}
		toolName, _ := data["toolName"].(string)
		if toolName == "" {
			toolName, _ = data["tool"].(string)
		}
		if !strings.HasPrefix(toolName, "mcp__") && !strings.HasPrefix(toolName, "mcp_") {
			return nil, nil
		}
		action := normalizeMCPPermissionAction(toolName)
		if err := state.checkPermission(ctx, action, "*"); err != nil {
			return map[string]any{
				"block":  true,
				"reason": err.Error(),
			}, nil
		}
		return nil, nil
	})

	ext.OnEvent(sdk.EventInput, func(ctx sdk.Context, data map[string]any) (any, error) {
		text, _ := data["text"].(string)
		trimmed := strings.TrimSpace(text)
		if !strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "!!") {
			// Track queued user prompts when the agent is currently busy.
			if trimmed != "" && !strings.HasPrefix(trimmed, "/") && !safeIsIdle(ctx) {
				state.enqueuePrompt(ctx, trimmed)
			}
			return nil, nil
		}
		cmdline := strings.TrimSpace(trimmed[1:])
		if cmdline == "" {
			return nil, nil
		}
		cwd := state.effectiveCwd(ctx)
		output, err := runBangCommand(ctx, cwd, cmdline, 30*time.Second, 256*1024)
		if err != nil {
			if output != "" {
				output += "\n"
			}
			output += fmt.Sprintf("(exit error: %v)", err)
		}
		if output == "" {
			output = "(no output)"
		}
		msg := fmt.Sprintf("$ %s\n%s", cmdline, output)
		if sendErr := ctx.SendMessage("opencode-shell", msg, true, sdk.SendMessageOptions{}); sendErr != nil {
			ctx.Notify(msg, "info")
		}
		return map[string]any{"action": "handled"}, nil
	})
	return ext
}

// normalizeMCPPermissionAction converts PiG's `mcp__<server>__<tool>` (or already
// normalized `mcp_<server>_<tool>`) into OpenCode's MCP permission action name
// (`mcp_<server>_<tool>`, upstream packages/core/src/tool/mcp.ts:23-25, 64).
func normalizeMCPPermissionAction(toolName string) string {
	if rest, ok := strings.CutPrefix(toolName, "mcp__"); ok {
		if idx := strings.Index(rest, "__"); idx >= 0 {
			return "mcp_" + rest[:idx] + "_" + rest[idx+2:]
		}
		return "mcp_" + rest
	}
	return toolName
}

// usesPatchModel reports whether modelID belongs to the GPT-5+ family that uses
// `patch` instead of `edit` + `write` (matching OpenCode v2.4.3).
func usesPatchModel(modelID string) bool {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	if lower == "" {
		return false
	}
	if slash := strings.LastIndexByte(lower, '/'); slash >= 0 {
		lower = lower[slash+1:]
	}
	return strings.Contains(lower, "gpt-") && !strings.Contains(lower, "oss") && !strings.Contains(lower, "gpt-4")
}

// activeToolListForModel returns the exact OpenCode v2.4.3 active wire tool list
// for the given model and configuration.
func activeToolListForModel(modelID string, cfg *OpenCodeConfig) []string {
	var tools []string
	if usesPatchModel(modelID) {
		tools = []string{
			"glob",
			"grep",
			"patch",
			"question",
			"read",
			"shell",
			"skill",
			"subagent",
			"webfetch",
			"websearch",
			"execute",
		}
	} else {
		tools = []string{
			"edit",
			"glob",
			"grep",
			"question",
			"read",
			"shell",
			"skill",
			"subagent",
			"webfetch",
			"websearch",
			"write",
			"execute",
		}
	}
	if cfg != nil && cfg.Websearch.Disabled {
		filtered := tools[:0]
		for _, t := range tools {
			if t != "websearch" {
				filtered = append(filtered, t)
			}
		}
		tools = filtered
	}
	if isTodoFeatureEnabled(cfg) {
		tools = append(tools, "todowrite")
	}
	return tools
}

func isTodoFeatureEnabled(cfg *OpenCodeConfig) bool {
	return cfg.FeatureEnabled("todo")
}

func (s *runtimeState) syncActiveTools(ctx sdk.Context, modelID string) {
	if modelID == "" {
		modelID = safeModelID(ctx)
	}
	active := activeToolListForModel(modelID, s.getConfig())
	ctx.SetActiveTools(active)
}

func safeModelQualified(ctx sdk.Context) string {
	return ctx.ModelQualified()
}

func (s *runtimeState) reloadForCwd(ctx sdk.Context, cwd string) {
	s.reloadForCwdWithTrust(cwd, isProjectTrusted(ctx))
}

func (s *runtimeState) reloadForCwdWithTrust(cwd string, projectTrusted bool) {
	cfg := LoadOpenCodeConfigWithTrust(cwd, projectTrusted)
	if s.lsp != nil {
		s.lsp.shutdownAll()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cwd = cwd
	s.cfg = cfg
	if cfg.DefaultAgent != "" {
		s.agent = cfg.DefaultAgent
	}
	if cfg.Theme != "" {
		s.theme = cfg.Theme
	}
	s.seenInstructions = make(map[string]bool)
	for _, inst := range cfg.InstructionFiles {
		s.seenInstructions[inst.Path] = true
	}
}

func (s *runtimeState) effectiveCwd(ctx sdk.Context) string {
	s.mu.RLock()
	cwd := s.cwd
	s.mu.RUnlock()
	if cwd != "" {
		return cwd
	}
	if c := ctx.Cwd(); c != "" {
		return c
	}
	if d, err := os.Getwd(); err == nil {
		return d
	}
	return ""
}

func (s *runtimeState) getConfig() *OpenCodeConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cfg == nil {
		return &OpenCodeConfig{}
	}
	return s.cfg
}

func (s *runtimeState) getAgent() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.agent == "" {
		return "build"
	}
	return s.agent
}

func (s *runtimeState) setAgent(ctx sdk.Context, agent string) {
	s.mu.Lock()
	prev := s.agent
	s.agent = agent
	if prev == "plan" && agent != "plan" {
		s.leftPlanMode = true
	} else if agent == "plan" {
		s.leftPlanMode = false
	}
	s.mu.Unlock()
	s.safeSetStatus(ctx, "opencode:agent", agent)
}

func (s *runtimeState) cycleAgent(ctx sdk.Context) string {
	primaries := s.primaryAgentNames()
	if len(primaries) == 0 {
		return s.getAgent()
	}
	cur := s.getAgent()
	nextIdx := 0
	for i, name := range primaries {
		if name == cur {
			nextIdx = (i + 1) % len(primaries)
			break
		}
	}
	next := primaries[nextIdx]
	s.setAgent(ctx, next)
	return next
}

func (s *runtimeState) getTheme() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.theme == "" {
		return "opencode"
	}
	return s.theme
}

func (s *runtimeState) setTheme(ctx sdk.Context, theme string) {
	s.mu.Lock()
	s.theme = theme
	s.mu.Unlock()
	s.safeSetStatus(ctx, "opencode:theme", theme)
}

// mapHostThemeToOpenCode maps PiG's host theme (e.g. from `/settings -> Theme`)
// to an OpenCode palette name so `/settings -> Theme` updates OpenCode's rendered palette.
func mapHostThemeToOpenCode(theme sdk.UITheme) string {
	name := strings.ToLower(strings.TrimSpace(theme.Name))
	if name == "" {
		return ""
	}
	if canonical, ok := lookupOpenCodeTheme(name); ok {
		return canonical
	}
	switch name {
	case "light":
		return "opencode-light"
	case "dark":
		return "opencode"
	case "system", "auto":
		return "opencode"
	}
	return ""
}

func (s *runtimeState) getTodos() []TodoItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TodoItem, len(s.todos))
	copy(out, s.todos)
	return out
}

func (s *runtimeState) setTodos(ctx sdk.Context, todos []TodoItem) {
	s.mu.Lock()
	s.todos = append([]TodoItem(nil), todos...)
	s.mu.Unlock()
	s.safeSetStatus(ctx, "opencode:todos", formatTodosStatus(todos))
}

func (s *runtimeState) snapshotBeforeEdit(absPath string) {
	if absPath == "" {
		return
	}
	if cfg := s.getConfig(); !cfg.SnapshotsEnabled() {
		return
	}
	s.mu.RLock()
	cwd := s.cwd
	s.mu.RUnlock()
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}
	snap, err := captureWorkspaceFileSnapshot(cwd, absPath)
	if err != nil {
		// Never snapshot paths outside the workspace or through symlinks.
		return
	}
	clean := filepath.Clean(snap.Path)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.currentTurnFiles == nil {
		s.currentTurnFiles = make(map[string]fileSnapshot)
	}
	// Keep the earliest pre-turn snapshot for this file within the current turn.
	if _, already := s.currentTurnFiles[clean]; already {
		return
	}
	s.currentTurnFiles[clean] = snap
}

func (s *runtimeState) commitCurrentTurnSnapshots(ctx sdk.Context) {
	leafID := ""
	if branch, err := safeGetBranch(ctx); err == nil && len(branch) > 0 {
		leafID = branch[len(branch)-1].ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.currentTurnFiles) == 0 {
		return
	}
	s.undoStack = append(s.undoStack, undoFrame{
		Files:  s.currentTurnFiles,
		LeafID: leafID,
	})
	s.currentTurnFiles = make(map[string]fileSnapshot)
	s.redoStack = nil
}

func (s *runtimeState) resetSessionState(ctx sdk.Context) {
	s.mu.Lock()
	s.todos = nil
	s.modifiedFiles = nil
	s.modifiedSet = make(map[string]bool)
	s.readFiles = make(map[string]bool)
	s.currentTurnFiles = make(map[string]fileSnapshot)
	s.undoStack = nil
	s.redoStack = nil
	s.leftPlanMode = false
	s.mu.Unlock()
	if s.compaction != nil {
		s.compaction.clear()
	}
	s.publishRevertStatus(ctx)
	s.publishStatus(ctx)
}

func (s *runtimeState) recordModifiedFile(ctx sdk.Context, absPath string) {
	s.mu.Lock()
	if !s.modifiedSet[absPath] {
		s.modifiedSet[absPath] = true
		s.modifiedFiles = append(s.modifiedFiles, absPath)
	}
	files := append([]string(nil), s.modifiedFiles...)
	cwd := s.cwd
	s.mu.Unlock()
	s.safeSetStatus(ctx, "opencode:modified", formatModifiedStatus(cwd, files))
}

func (s *runtimeState) getModifiedFiles() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.modifiedFiles))
	copy(out, s.modifiedFiles)
	return out
}

func (s *runtimeState) hasBeenRead(absPath string) bool {
	clean := filepath.Clean(absPath)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readFiles[clean]
}

func (s *runtimeState) markRead(absPath string) {
	clean := filepath.Clean(absPath)
	s.mu.Lock()
	if s.readFiles == nil {
		s.readFiles = make(map[string]bool)
	}
	s.readFiles[clean] = true
	s.mu.Unlock()
}

func safeGetModelDisplayName(ctx sdk.Context) string {
	info, err := ctx.GetModelInfo()
	if err != nil || info == nil {
		return ""
	}
	return strings.TrimSpace(info.Name)
}

func (s *runtimeState) publishStatus(ctx sdk.Context) {
	s.safeSetStatus(ctx, "opencode:agent", s.getAgent())
	s.publishAgentsStatus(ctx)
	s.publishCustomCommandsStatus(ctx)
	if cwd := s.effectiveCwd(ctx); cwd != "" {
		s.safeSetStatus(ctx, "opencode:cwd", cwd)
	}
	if name := safeGetModelDisplayName(ctx); name != "" {
		s.safeSetStatus(ctx, "opencode:model_name", name)
	}
	s.safeSetStatus(ctx, "opencode:theme", s.getTheme())
	s.safeSetStatus(ctx, "opencode:todos", formatTodosStatus(s.getTodos()))
	s.safeSetStatus(ctx, "opencode:modified", formatModifiedStatus(s.effectiveCwd(ctx), s.getModifiedFiles()))
	s.mu.RLock()
	regMCP := append([]string(nil), s.registeredMCPs...)
	s.mu.RUnlock()
	s.safeSetStatus(ctx, "opencode:mcp", formatMCPStatus(s.getConfig(), regMCP))
	if failedPaths := failedPluginPaths(s.getConfig()); len(failedPaths) > 0 {
		s.safeSetStatus(ctx, "opencode:plugins_failed", strconv.Itoa(len(failedPaths)))
		if raw, err := json.Marshal(failedPaths); err == nil {
			s.safeSetStatus(ctx, "opencode:plugins_failed_paths", string(raw))
		}
	} else {
		s.safeSetStatus(ctx, "opencode:plugins_failed", "")
		s.safeSetStatus(ctx, "opencode:plugins_failed_paths", "")
	}
	if lvl, err := safeGetThinkingLevel(ctx); err == nil && lvl != "" {
		s.safeSetStatus(ctx, "opencode:thinking", lvl)
	}
	if sp := s.getSpeed(); sp != "" {
		s.safeSetStatus(ctx, "opencode:speed", sp)
	}
	if cfg := s.getConfig(); cfg != nil && strings.TrimSpace(cfg.Username) != "" {
		s.safeSetStatus(ctx, "opencode:user", strings.TrimSpace(cfg.Username))
	}
	if cfg := s.getConfig(); cfg != nil && cfg.Experimental != nil {
		if v, ok := cfg.Experimental["session-find"].(bool); ok && v {
			s.safeSetStatus(ctx, "opencode:session_find", "true")
		} else {
			s.safeSetStatus(ctx, "opencode:session_find", "")
		}
	} else {
		s.safeSetStatus(ctx, "opencode:session_find", "")
	}
	if g := s.getGoal(); g != nil && g.Status != "complete" {
		label := g.Objective
		if len(label) > 60 {
			label = label[:57] + "..."
		}
		if g.Status == "paused" {
			s.safeSetStatus(ctx, "opencode:goal", "paused:"+label)
		} else {
			s.safeSetStatus(ctx, "opencode:goal", label)
		}
	}
	s.publishQueuedStatus(ctx)
	s.publishInstructionsStatus(ctx)
	s.checkLocationMissing(ctx)
	s.publishComposerStatuses(ctx)
	s.publishAgentColorStatus(ctx)
}

func (s *runtimeState) safeSetStatus(ctx sdk.Context, key, val string) {
	if strings.HasPrefix(key, "opencode:") {
		if val == "" {
			ctx.ClearStatus(key)
			return
		}
		ctx.SetStatus(key, key+"="+val)
		return
	}
	ctx.SetStatus(key, val)
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.limit <= 0 {
		return l.buf.Write(p)
	}
	rem := l.limit - l.buf.Len()
	if rem <= 0 {
		l.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = l.buf.Write(p[:rem])
		l.truncated = true
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *limitedBuffer) Truncated() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.truncated
}

// runBangCommand executes a `!cmd` input hook command with a hard timeout,
// bounded output buffer, and process-group kill on timeout or cancellation.
func runBangCommand(ctx sdk.Context, cwd, cmdline string, timeout time.Duration, maxBytes int) (string, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(runCtx, "cmd", "/C", cmdline)
	} else {
		cmd = exec.CommandContext(runCtx, "sh", "-c", cmdline)
	}
	cmd.Dir = cwd
	setProcAttr(cmd)

	outBuf := &limitedBuffer{limit: maxBytes}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	if err := cmd.Start(); err != nil {
		return "", err
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var reqDone <-chan struct{}
	if ctx.Done() != nil {
		reqDone = ctx.Done()
	}

	var waitErr error
	timedOut := false
	cancelled := false
	select {
	case waitErr = <-waitCh:
	case <-runCtx.Done():
		timedOut = true
		killProcessGroup(cmd)
		waitErr = <-waitCh
	case <-reqDone:
		cancelled = true
		killProcessGroup(cmd)
		waitErr = <-waitCh
	}

	output := strings.TrimRight(outBuf.String(), "\n")
	if outBuf.Truncated() {
		if output != "" {
			output += "\n"
		}
		output += fmt.Sprintf("(output truncated at %d bytes)", maxBytes)
	}
	if timedOut {
		return output, fmt.Errorf("command timed out after %s", timeout)
	}
	if cancelled {
		return output, fmt.Errorf("command cancelled")
	}
	return output, waitErr
}

func (s *runtimeState) checkPermission(ctx sdk.Context, permission, pattern string) error {
	agent := s.getAgent()
	cfg := s.getConfig()
	engine := NewPermissionEngine(agent, cfg)
	return engine.Check(ctx, permission, pattern, agent)
}

func (s *runtimeState) maxOutputBytes() int {
	cfg := s.getConfig()
	if cfg.ToolOutput.MaxBytes > 0 {
		return cfg.ToolOutput.MaxBytes
	}
	return defaultMaxOutputByte
}

func (s *runtimeState) maxOutputLines() int {
	cfg := s.getConfig()
	if cfg.ToolOutput.MaxLines > 0 {
		return cfg.ToolOutput.MaxLines
	}
	return defaultReadLimit
}

func (s *runtimeState) primaryAgentNames() []string {
	cfg := s.getConfig()
	var names []string
	seen := make(map[string]bool)
	for _, def := range []string{"build", "plan"} {
		if cfg != nil && cfg.DisabledAgents[def] {
			continue
		}
		names = append(names, def)
		seen[def] = true
	}
	var custom []string
	if cfg != nil {
		for name, ac := range cfg.CustomAgents {
			if seen[name] || ac.Hidden || ac.Disabled || cfg.DisabledAgents[name] {
				continue
			}
			if ac.Mode == "" || ac.Mode == "primary" || ac.Mode == "all" {
				custom = append(custom, name)
			}
		}
	}
	sort.Strings(custom)
	return append(names, custom...)
}

func (s *runtimeState) isKnownAgent(name string) bool {
	cfg := s.getConfig()
	if cfg != nil && cfg.DisabledAgents[name] {
		return false
	}
	if _, ok := BuiltinAgents()[name]; ok {
		return true
	}
	if cfg == nil {
		return false
	}
	_, ok := cfg.CustomAgents[name]
	return ok
}

// collectUpwardInstructions walks from filepath.Dir(filePath) up to cwd looking for
// any unseen AGENTS.md or CLAUDE.md and returns a <system-reminder> block.
func (s *runtimeState) collectUpwardInstructions(filePath string) string {
	s.mu.RLock()
	cwd := s.cwd
	s.mu.RUnlock()
	return s.discoverUpwardAgentsMD(filePath, cwd)
}

// discoverUpwardAgentsMD walks from filepath.Dir(filePath) up to cwd looking for
// any AGENTS.md (preferred over CLAUDE.md per directory) not yet seen in this session,
// and returns a <system-reminder> block.
func (s *runtimeState) discoverUpwardAgentsMD(filePath, cwd string) string {
	if disabled, _ := isHarnessDropInDisabledFor(cwd, pigAgentDir()); disabled {
		return ""
	}
	dir := filepath.Dir(filePath)
	cleanCwd := filepath.Clean(cwd)
	var found []InstructionFile

	for {
		for _, fname := range []string{"AGENTS.md", "CLAUDE.md"} {
			candidate := filepath.Join(dir, fname)
			abs, err := filepath.Abs(candidate)
			if err != nil {
				abs = candidate
			}
			if _, statErr := os.Stat(abs); statErr != nil {
				continue
			}
			s.mu.RLock()
			alreadySeen := s.seenInstructions[abs]
			s.mu.RUnlock()

			if !alreadySeen {
				if data, err := os.ReadFile(abs); err == nil {
					content := strings.TrimSpace(string(data))
					s.mu.Lock()
					s.seenInstructions[abs] = true
					s.mu.Unlock()
					if content != "" {
						found = append(found, InstructionFile{Path: abs, Content: content})
					}
				}
			}
			// AGENTS.md preferred over CLAUDE.md per directory.
			break
		}

		if cleanCwd != "" && filepath.Clean(dir) == cleanCwd {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	if len(found) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<system-reminder>\n")
	for _, f := range found {
		fmt.Fprintf(&b, "Instructions from: %s\n%s\n", f.Path, f.Content)
	}
	b.WriteString("</system-reminder>")
	return b.String()
}

// sortSlashAutocompleteItems sorts slash-command autocomplete items alphabetically
// by display label (or value), matching OpenCode v2.4.3 autocomplete.tsx:505.

func stripSlashProvenanceTag(desc string) string {
	if strings.HasPrefix(desc, "[") {
		if closeIdx := strings.IndexByte(desc, ']'); closeIdx > 1 && closeIdx < 24 {
			if rest := strings.TrimSpace(desc[closeIdx+1:]); rest != "" {
				return rest
			}
		}
	}
	return desc
}

// hiddenSlashAliases are piglet-only helper commands or non-upstream aliases
// hidden from bare `/` browsing (still matchable when explicitly typed).
var hiddenSlashAliases = map[string]bool{
	"agent":      true,
	"build":      true,
	"plan":       true,
	"background": true,
	"details":    true,
	"takeover":   true,
	"dropin":     true,
	"queue":      true,
	"shell":      true,
	"speed":      true,
	"fast":       true,
}

// sessionOnlySlashCommands are registered only on upstream's Session route
// (packages/tui/src/routes/session/index.tsx), so they do not appear in bare `/`
// on the Home screen before a conversation starts.
var sessionOnlySlashCommands = map[string]bool{
	"compact":  true,
	"copy":     true,
	"export":   true,
	"find":     true,
	"fork":     true,
	"redo":     true,
	"rename":   true,
	"timeline": true,
	"undo":     true,
}

func failedPluginPaths(cfg *OpenCodeConfig) []string {
	if cfg == nil {
		return nil
	}
	var out []string
	for _, p := range cfg.DiscoveredPlugins {
		// JS/TS plugins or unbridged scripts cannot execute in the Go runtime
		// (or failed manifest parsing), mirroring upstream's failed plugin count.
		if p.Kind == "script" && len(p.Bridged) == 0 {
			path := p.SourcePath
			if path == "" {
				path = p.Name
			}
			out = append(out, path)
		} else if p.Kind == "manifest" && strings.HasPrefix(p.Notes, "invalid manifest JSON") {
			path := p.SourcePath
			if path == "" {
				path = p.Name
			}
			out = append(out, path)
		}
	}
	return out
}

func countFailedPlugins(cfg *OpenCodeConfig) int {
	return len(failedPluginPaths(cfg))
}
func sortSlashAutocompleteItems(items []sdk.AutocompleteItem) []sdk.AutocompleteItem {
	return rankSlashAutocompleteItems(items, "")
}

func rankSlashAutocompleteItems(items []sdk.AutocompleteItem, query string) []sdk.AutocompleteItem {
	return rankSlashAutocompleteItemsForRoute(items, query, false)
}

// upstreamKnownSlashCommands are the slash commands registered by OpenCode v2.4.3 TUI + core
// (plus custom commands configured in opencode.json/.opencode/commands).
// Ambient PiG user extensions (e.g. /wt, /search, /search-provider, /harness, /fetch) are not
// OpenCode plugins; hiding them from bare `/` and fuzzy fallback prevents them from widening
// the slash name column or crowding upstream fuzzy results while still allowing exact/prefix use.
var upstreamKnownSlashCommands = map[string]bool{
	"agents": true, "auth": true, "automation": true, "btw": true, "cd": true,
	"clear": true, "compact": true, "connect": true, "continue": true, "copy": true,
	"debug": true, "diff": true, "editor": true, "effort": true, "exit": true,
	"export": true, "fast": true, "find": true, "fork": true, "goal": true,
	"help": true, "highlights": true, "init": true, "login": true,
	"mcps": true, "models": true, "new": true, "open": true, "pair": true,
	"plugins": true, "project": true, "projects": true, "q": true, "quit": true,
	"redo": true, "reload": true, "rename": true, "restart": true, "resume": true,
	"review": true, "sessions": true, "settings": true, "skills": true, "speed": true,
	"stash": true, "stats": true, "status": true, "terminal": true, "themes": true,
	"thinking": true, "timeline": true, "undo": true, "update": true, "usage": true,
	"variants": true, "web": true, "worktrees": true,
}

func rankSlashAutocompleteItemsForRoute(items []sdk.AutocompleteItem, query string, inSession bool) []sdk.AutocompleteItem {
	return rankSlashAutocompleteItemsWithCustom(items, query, inSession, nil)
}

func rankSlashAutocompleteItemsWithCustom(items []sdk.AutocompleteItem, query string, inSession bool, customCommands map[string]CommandDef) []sdk.AutocompleteItem {
	if len(items) == 0 {
		return items
	}
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(query), "/"))
	out := make([]sdk.AutocompleteItem, 0, len(items))
	for _, it := range items {
		name := strings.ToLower(strings.TrimPrefix(it.Value, "/"))
		if name == "" {
			name = strings.ToLower(strings.TrimPrefix(it.Label, "/"))
		}
		// Hide internal bridge command and speed/fast when model has no alternate speed tiers (upstream app.tsx:1031).
		if name == "__opencode_literal_prompt" || name == "speed" || name == "fast" {
			continue
		}
		// Hide non-upstream aliases when browsing bare `/` (still matchable when explicitly typed).
		if hiddenSlashAliases[name] && (q == "" || !strings.HasPrefix(name, q)) {
			continue
		}
		// Upstream only registers session-route slash commands when inside an active session.
		if !inSession && sessionOnlySlashCommands[name] && (q == "" || !strings.HasPrefix(name, q)) {
			continue
		}
		// Ambient PiG user extensions (not OpenCode commands or opencode.json custom commands)
		// should not appear in bare `/` or fuzzy-match unrelated queries like `/th`; only match
		// when the user explicitly types a prefix of that command name.
		isCustom := customCommands != nil && func() bool {
			_, ok := customCommands[name]
			return ok
		}()
		if !upstreamKnownSlashCommands[name] && !isCustom {
			if q == "" || !strings.HasPrefix(name, q) {
				continue
			}
		}
		it.Description = stripSlashProvenanceTag(it.Description)
		// PiG built-in /reload and /login override extension descriptions in the host
		// autocomplete pool; restore OpenCode's own descriptions so fuzzysort matches
		// and displayed rows match upstream.
		switch name {
		case "reload":
			it.Description = "Reload configuration"
		case "login":
			it.Description = "Connect an integration"
		case "quit":
			it.Description = "Exit the app"
		}
		out = append(out, it)
	}
	if len(out) <= 1 {
		return out
	}
	slashKey := func(it sdk.AutocompleteItem) string {
		k := strings.ToLower(strings.TrimPrefix(it.Value, "/"))
		if k == "" {
			k = strings.ToLower(strings.TrimPrefix(it.Label, "/"))
		}
		return k
	}
	// Upstream autocomplete.tsx:505 sorts commands alphabetically by `display` before fuzzysort.
	// Sorting before fuzzysort is required so fuzzysortRank's min-heap sees items in the exact
	// same input order as upstream.
	sort.SliceStable(out, func(i, j int) bool {
		ki, kj := slashKey(out[i]), slashKey(out[j])
		if ki == kj {
			return out[i].Value < out[j].Value
		}
		return ki < kj
	})
	if q == "" {
		return out
	}
	// Upstream autocomplete.tsx:561-582: fuzzysort over [display, description, aliases],
	// threshold 0, limit 10, 2x prefix boost on `/` + query.
	var scored []fuzzysortHeapItem[sdk.AutocompleteItem]
	for _, it := range out {
		key := slashKey(it)
		nameTarget := "/" + key
		ns, nok := fuzzyMatchScore(q, nameTarget)
		ds, dok := fuzzyMatchScore(q, it.Description)
		if !nok && !dok {
			continue
		}
		rawScores := make([]float64, 0, 2)
		if nok {
			rawScores = append(rawScores, fuzzysortDenormalize(ns))
		}
		if dok {
			rawScores = append(rawScores, fuzzysortDenormalize(ds))
		}
		combined := fuzzysortNormalize(fuzzysortCombineRaw(rawScores))
		if nok && strings.HasPrefix(nameTarget, "/"+q) {
			combined *= 2.0
		}
		if combined == 0 {
			continue
		}
		scored = append(scored, fuzzysortHeapItem[sdk.AutocompleteItem]{
			item:  it,
			score: fuzzysortDenormalize(combined),
		})
	}
	return fuzzysortRank(scored, 10)
}

func extractSlashCommandQuery(lines []string, cursorLine, cursorCol int) (string, bool) {
	if cursorLine < 0 || cursorLine >= len(lines) {
		return "", false
	}
	line := lines[cursorLine]
	if cursorCol >= 0 && cursorCol < len(line) {
		line = line[:cursorCol]
	}
	if strings.HasPrefix(line, "/") && !strings.ContainsAny(line, " \t") {
		return line, true
	}
	return "", false
}

func isSlashCommandQuery(lines []string, cursorLine, cursorCol int) bool {
	_, ok := extractSlashCommandQuery(lines, cursorLine, cursorCol)
	return ok
}

func extractMentionQuery(lines []string, cursorLine, cursorCol int) (prefix, query string, ok bool) {
	if cursorLine < 0 || cursorLine >= len(lines) {
		return "", "", false
	}
	line := lines[cursorLine]
	if cursorCol >= 0 && cursorCol < len(line) {
		line = line[:cursorCol]
	}
	// Find nearest '@' before cursor with no whitespace between '@' and cursor,
	// preceded by start-of-line or whitespace (matching upstream mentionTriggerIndex).
	atIdx := strings.LastIndexByte(line, '@')
	if atIdx < 0 {
		return "", "", false
	}
	if atIdx > 0 {
		prev := line[atIdx-1]
		if prev != ' ' && prev != '\t' && prev != '(' && prev != '[' && prev != '{' {
			return "", "", false
		}
	}
	token := line[atIdx:]
	if strings.ContainsAny(token, " \t\r\n") {
		return "", "", false
	}
	return token, token[1:], true
}

func stripFileLineRangeQuery(q string) string {
	if idx := strings.IndexByte(q, '#'); idx >= 0 {
		return q[:idx]
	}
	return q
}

// buildMentionNonFileItems constructs upstream's non-file `@` mention candidates in exact
// upstream order (autocomplete.tsx:552): skills, then references, then non-primary agents.
// Each item encodes its right-aligned kind badge as "\x1f<kind>" at the end of Description
// so renderStructuredAutocompleteLocked renders the `skill` / `reference` / `agent` tag.
func buildMentionNonFileItems(cfg *OpenCodeConfig) []sdk.AutocompleteItem {
	if cfg == nil {
		return nil
	}
	var out []sdk.AutocompleteItem
	// 1. Skills: built-in skills first (opencode, report, browser if present), then discovered skills sorted alphabetically.
	builtinOrder := []string{"opencode", "report", "browser"}
	seenSkill := make(map[string]bool, len(cfg.DiscoveredSkills))
	for _, id := range builtinOrder {
		if sk, ok := cfg.DiscoveredSkills[id]; ok {
			seenSkill[id] = true
			desc := strings.Join(strings.Fields(sk.Description), " ")
			out = append(out, sdk.AutocompleteItem{
				Value:       "@" + id,
				Label:       "@" + id,
				Description: desc + "\x1fskill",
			})
		}
	}
	extraSkills := make([]string, 0, len(cfg.DiscoveredSkills))
	for id := range cfg.DiscoveredSkills {
		if !seenSkill[id] {
			extraSkills = append(extraSkills, id)
		}
	}
	sort.Strings(extraSkills)
	for _, id := range extraSkills {
		sk := cfg.DiscoveredSkills[id]
		desc := strings.Join(strings.Fields(sk.Description), " ")
		out = append(out, sdk.AutocompleteItem{
			Value:       "@" + id,
			Label:       "@" + id,
			Description: desc + "\x1fskill",
		})
	}
	// 2. Non-primary, non-hidden agents (matching upstream autocomplete.tsx:417-434).
	var agentIDs []string
	seenAgent := make(map[string]bool)
	for id, ag := range BuiltinAgents() {
		if cfg.DisabledAgents[id] || ag.Hidden || ag.Mode == "primary" {
			continue
		}
		seenAgent[id] = true
		agentIDs = append(agentIDs, id)
	}
	for id, ag := range cfg.CustomAgents {
		if seenAgent[id] || cfg.DisabledAgents[id] || ag.Disabled || ag.Hidden || ag.Mode == "primary" {
			continue
		}
		agentIDs = append(agentIDs, id)
	}
	sort.Strings(agentIDs)
	for _, id := range agentIDs {
		out = append(out, sdk.AutocompleteItem{
			Value:       "@" + id,
			Label:       "@" + id,
			Description: "\x1fagent",
		})
	}
	return out
}

// rankMentionAutocompleteItems merges non-file mention candidates (skills, references, agents)
// ahead of file candidates, matching upstream autocomplete.tsx:547-585:
//   - Empty query: [...nonFileOptions, ...fileOptions]
//   - Non-empty query: fuzzysort nonFileOptions with threshold 0.5, 2x prefix boost on `@query`,
//     limit 10, then append already-ranked fileOptions and slice to 10.
func rankMentionAutocompleteItems(nonFiles, files []sdk.AutocompleteItem, query string) []sdk.AutocompleteItem {
	q := strings.ToLower(strings.TrimSpace(stripFileLineRangeQuery(query)))
	if q == "" {
		merged := make([]sdk.AutocompleteItem, 0, len(nonFiles)+len(files))
		merged = append(merged, nonFiles...)
		merged = append(merged, files...)
		return merged
	}
	var matched []fuzzysortHeapItem[sdk.AutocompleteItem]
	for _, it := range nonFiles {
		target := strings.ToLower(stripFileLineRangeQuery(strings.TrimSpace(it.Value)))
		if target == "" {
			target = strings.ToLower(stripFileLineRangeQuery(strings.TrimSpace(it.Label)))
		}
		// Upstream autocomplete.tsx:565-569: match display/value only (not description) for `@`, threshold 0.5.
		sc, ok := fuzzyMatchScore(q, target)
		if !ok {
			continue
		}
		if strings.HasPrefix(target, "@"+q) {
			sc *= 2.0
		}
		if sc < 0.5 {
			continue
		}
		matched = append(matched, fuzzysortHeapItem[sdk.AutocompleteItem]{
			item:  it,
			score: fuzzysortDenormalize(sc),
		})
	}
	rankedNonFiles := fuzzysortRank(matched, 10)
	out := make([]sdk.AutocompleteItem, 0, 10)
	out = append(out, rankedNonFiles...)
	for _, f := range files {
		if len(out) >= 10 {
			break
		}
		out = append(out, f)
	}
	return out
}

func alphabeticalSlashAutocompleteFactory(ctx sdk.Context, prev *sdk.AutocompleteProvider) (*sdk.AutocompleteProvider, error) {
	return (&runtimeState{}).autocompleteFactory(ctx, prev)
}

func (s *runtimeState) autocompleteFactory(_ sdk.Context, prev *sdk.AutocompleteProvider) (*sdk.AutocompleteProvider, error) {
	if prev == nil {
		return nil, nil
	}
	var cachedMu sync.Mutex
	var cachedAll []sdk.AutocompleteItem
	return &sdk.AutocompleteProvider{
		TriggerCharacters:           prev.TriggerCharacters,
		ApplyCompletion:             prev.ApplyCompletion,
		ShouldTriggerFileCompletion: prev.ShouldTriggerFileCompletion,
		GetSuggestions: func(ctx sdk.Context, lines []string, cursorLine, cursorCol int, force bool) (*sdk.AutocompleteSuggestions, error) {
			if prev.GetSuggestions == nil {
				return nil, nil
			}
			if q, ok := extractSlashCommandQuery(lines, cursorLine, cursorCol); ok {
				trimmed := strings.TrimPrefix(strings.TrimSpace(q), "/")
				sugg, err := prev.GetSuggestions(ctx, lines, cursorLine, cursorCol, force)
				if err != nil {
					return sugg, err
				}
				var pool []sdk.AutocompleteItem
				if trimmed == "" {
					if sugg != nil {
						pool = sugg.Items
						cachedMu.Lock()
						cachedAll = append([]sdk.AutocompleteItem(nil), sugg.Items...)
						cachedMu.Unlock()
					}
				} else {
					cachedMu.Lock()
					pool = append([]sdk.AutocompleteItem(nil), cachedAll...)
					cachedMu.Unlock()
					if len(pool) == 0 {
						// Cold query (user typed `/th` before bare `/`): fetch full list via bare `/`.
						if fullSugg, ferr := prev.GetSuggestions(ctx, []string{"/"}, 0, 1, force); ferr == nil && fullSugg != nil && len(fullSugg.Items) > 0 {
							pool = fullSugg.Items
							cachedMu.Lock()
							cachedAll = append([]sdk.AutocompleteItem(nil), fullSugg.Items...)
							cachedMu.Unlock()
						} else if sugg != nil {
							pool = sugg.Items
						}
					}
				}
				if len(pool) == 0 {
					return sugg, nil
				}
				prefix := q
				if sugg != nil && sugg.Prefix != "" {
					prefix = sugg.Prefix
				}
				inSession := isActiveSessionContext(ctx)
				var customCmds map[string]CommandDef
				if cfg := s.getConfig(); cfg != nil {
					customCmds = cfg.CustomCommands
				}
				ranked := rankSlashAutocompleteItemsWithCustom(pool, q, inSession, customCmds)
				if len(ranked) == 0 {
					return nil, nil
				}
				return &sdk.AutocompleteSuggestions{
					Prefix: prefix,
					Items:  ranked,
				}, nil
			}
			if mentionPrefix, mentionQuery, ok := extractMentionQuery(lines, cursorLine, cursorCol); ok {
				baseQuery := stripFileLineRangeQuery(mentionQuery)
				lineRangeSuffix := ""
				if hashIdx := strings.IndexByte(mentionQuery, '#'); hashIdx >= 0 {
					lineRangeSuffix = mentionQuery[hashIdx:]
				}
				queryLines := lines
				queryCol := cursorCol
				if lineRangeSuffix != "" && cursorLine >= 0 && cursorLine < len(lines) {
					line := lines[cursorLine]
					if cursorCol >= len(lineRangeSuffix) && cursorCol <= len(line) {
						queryLines = append([]string(nil), lines...)
						queryLines[cursorLine] = line[:cursorCol-len(lineRangeSuffix)] + line[cursorCol:]
						queryCol = cursorCol - len(lineRangeSuffix)
					}
				}
				sugg, err := prev.GetSuggestions(ctx, queryLines, cursorLine, queryCol, force)
				if err != nil {
					return sugg, err
				}
				var fileItems []sdk.AutocompleteItem
				if sugg != nil {
					fileItems = make([]sdk.AutocompleteItem, 0, len(sugg.Items))
					for _, it := range sugg.Items {
						if lineRangeSuffix != "" && !strings.HasSuffix(it.Value, "/") {
							it.Value += lineRangeSuffix
							if it.Label != "" {
								it.Label += lineRangeSuffix
							}
						}
						fileItems = append(fileItems, it)
					}
				}
				nonFiles := buildMentionNonFileItems(s.getConfig())
				if len(nonFiles) == 0 {
					if len(fileItems) == 0 {
						return sugg, nil
					}
					return &sdk.AutocompleteSuggestions{
						Prefix: mentionPrefix,
						Items:  fileItems,
					}, nil
				}
				ranked := rankMentionAutocompleteItems(nonFiles, fileItems, baseQuery)
				if len(ranked) == 0 {
					return nil, nil
				}
				prefix := mentionPrefix
				if lineRangeSuffix == "" && sugg != nil && sugg.Prefix != "" {
					prefix = sugg.Prefix
				}
				return &sdk.AutocompleteSuggestions{
					Prefix: prefix,
					Items:  ranked,
				}, nil
			}
			return prev.GetSuggestions(ctx, lines, cursorLine, cursorCol, force)
		},
	}, nil
}

func isActiveSessionContext(ctx sdk.Context) bool {
	branch, err := ctx.GetBranch()
	if err != nil {
		return false
	}
	for _, entry := range branch {
		if entry.Type == "message" && (entry.Role == "user" || entry.Role == "assistant") {
			return true
		}
	}
	return false
}

func (s *runtimeState) getSpeed() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.speed == "" {
		return "standard"
	}
	return s.speed
}

func (s *runtimeState) setSpeed(ctx sdk.Context, tier string) {
	s.mu.Lock()
	s.speed = tier
	s.mu.Unlock()
	hostTier := serviceTierForSpeed(tier)
	safeSetServiceTier(ctx, hostTier)
	s.safeSetStatus(ctx, "opencode:speed", tier)
}

func serviceTierForSpeed(speed string) string {
	switch strings.ToLower(strings.TrimSpace(speed)) {
	case "", "standard":
		return ""
	case "fast":
		return "priority"
	default:
		return strings.ToLower(strings.TrimSpace(speed))
	}
}

func safeSetServiceTier(ctx sdk.Context, tier string) {
	// Note: PiG SDK v0.9.5 does not expose Context.SetServiceTier.
	_, _ = ctx, tier
}

func (s *runtimeState) recordRecentModel(spec string) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]string, 0, len(s.recentModels)+1)
	next = append(next, spec)
	for _, existing := range s.recentModels {
		if existing != spec {
			next = append(next, existing)
		}
		if len(next) >= 10 {
			break
		}
	}
	s.recentModels = next
}

func (s *runtimeState) getRecentModels() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.recentModels))
	copy(out, s.recentModels)
	return out
}

// setCwd validates target as an existing directory, updates runtimeState.cwd,
// reloads OpenCode config for the new directory, and publishes updated status.
func (s *runtimeState) setCwd(ctx sdk.Context, rawDir string) (string, error) {
	target := strings.TrimSpace(rawDir)
	if target == "" {
		return "", fmt.Errorf("directory path is required")
	}
	target = expandHomePath(target)
	if !filepath.IsAbs(target) {
		base := s.effectiveCwd(ctx)
		if base != "" {
			target = filepath.Join(base, target)
		}
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("invalid directory %q: %w", rawDir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("directory %q does not exist: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", abs)
	}
	prevCwd := s.effectiveCwd(ctx)
	s.reloadForCwd(ctx, abs)
	s.publishStatus(ctx)
	if prevCwd != "" && prevCwd != abs {
		s.publishSwitch(ctx, "location", prevCwd, abs)
	}
	return abs, nil
}

// maybeAutoTitleSession generates a concise 3-5 word session title on the first
// completed turn if the session is still unnamed (matching OpenCode v2.4.3 agent:title).
// It uses the active model via ctx.Complete (with a short prompt and no tools) and falls
// back to deriveSessionTitle when no model/auth is available (e.g. unit tests).
func (s *runtimeState) maybeAutoTitleSession(ctx sdk.Context) {
	namePtr, err := safeGetSessionName(ctx)
	if err == nil && namePtr != nil && strings.TrimSpace(*namePtr) != "" {
		return
	}
	branch, err := safeGetBranch(ctx)
	if err != nil || len(branch) == 0 {
		return
	}
	firstPrompt := ""
	for _, entry := range branch {
		if entry.Type == "message" && entry.Role == "user" && strings.TrimSpace(entry.Content) != "" {
			firstPrompt = strings.TrimSpace(entry.Content)
			break
		}
	}
	if firstPrompt == "" {
		return
	}
	if generated := s.generateSessionTitleWithModel(ctx, firstPrompt); generated != "" {
		_ = safeSetSessionName(ctx, generated)
		return
	}
	title := deriveSessionTitle(firstPrompt)
	if title == "" {
		return
	}
	_ = safeSetSessionName(ctx, title)
}

func (s *runtimeState) generateSessionTitleWithModel(ctx sdk.Context, firstPrompt string) string {
	var providerID, modelID string
	if info, err := safeGetModelInfo(ctx); err == nil && info != nil && strings.TrimSpace(info.ID) != "" {
		providerID = strings.TrimSpace(info.Provider)
		modelID = strings.TrimSpace(info.ID)
	}
	if modelID == "" {
		providerID = safeModelProvider(ctx)
		modelID = safeModelID(ctx)
	}
	if modelID == "" {
		return ""
	}
	resolvedModel := map[string]any{"provider": providerID, "id": modelID}
	if providerID != "" {
		if m, err := safeFindModel(ctx, providerID, modelID); err == nil && m != nil {
			resolvedModel = m
		}
	}
	var auth map[string]any
	if rawAuth, err := safeGetModelAuthRaw(ctx, providerID, modelID); err == nil && len(rawAuth) > 0 {
		_ = json.Unmarshal(rawAuth, &auth)
	}
	if len(auth) == 0 {
		auth, _ = safeGetModelAuth(ctx, resolvedModel)
	}
	snippet := firstPrompt
	if len(snippet) > 400 {
		snippet = snippet[:400]
	}
	req := map[string]any{
		"systemPrompt": "You are a title generator. Output ONLY a concise 2-5 word title (under 40 characters) summarizing the user's request. No quotes, no punctuation, no explanations, no markdown.",
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": []map[string]any{{"type": "text", "text": snippet}},
			},
		},
		"tools":     nil,
		"maxTokens": 512,
	}
	raw, err := safeComplete(ctx, resolvedModel, req, auth)
	if err != nil {
		return ""
	}
	text, _ := extractCompletionResult(raw)
	text = strings.TrimSpace(text)
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		text = strings.TrimSpace(text[:idx])
	}
	text = strings.Trim(text, "`\"'.,:;!?()[]{}")
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 50 {
		return ""
	}
	return text
}

func safeGetModelAuthRaw(ctx sdk.Context, provider, id string) ([]byte, error) {
	return ctx.GetModelAuth(provider, id)
}

// deriveSessionTitle produces a clean 3-5 word session title from the first user prompt.
func deriveSessionTitle(prompt string) string {
	cleaned := strings.ReplaceAll(strings.ReplaceAll(prompt, "\r", " "), "\n", " ")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return ""
	}
	words := strings.Fields(cleaned)
	out := make([]string, 0, 5)
	for _, w := range words {
		trimmed := strings.Trim(w, "`\"'.,:;!?()[]{}")
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
		if len(out) >= 5 {
			break
		}
	}
	if len(out) == 0 {
		return ""
	}
	title := strings.Join(out, " ")
	if len(title) > 50 {
		title = strings.TrimSpace(title[:50])
	}
	return title
}

// GenerateSessionSummary formats a PR-style summary of conversation turns,
// tool calls, and modified files (OpenCode v2.4.3 agent:summary helper).
func GenerateSessionSummary(branch []sdk.BranchEntry, modifiedFiles []string) string {
	userTurns := 0
	assistantTurns := 0
	toolCalls := 0
	totalInput := 0
	totalOutput := 0
	firstPrompt := ""
	for _, entry := range branch {
		if entry.Type != "message" {
			continue
		}
		switch entry.Role {
		case "user":
			userTurns++
			if firstPrompt == "" && strings.TrimSpace(entry.Content) != "" {
				firstPrompt = truncateSingleLine(strings.TrimSpace(entry.Content), 100)
			}
		case "assistant":
			assistantTurns++
			toolCalls += len(entry.ToolCalls)
			if entry.Usage != nil {
				totalInput += entry.Usage.Input
				totalOutput += entry.Usage.Output
			}
		}
	}
	var b strings.Builder
	b.WriteString("Session Summary\n")
	if firstPrompt != "" {
		fmt.Fprintf(&b, "  Topic:     %s\n", firstPrompt)
	}
	fmt.Fprintf(&b, "  Turns:     %d user, %d assistant\n", userTurns, assistantTurns)
	fmt.Fprintf(&b, "  Tools:     %d call(s)\n", toolCalls)
	if totalInput > 0 || totalOutput > 0 {
		fmt.Fprintf(&b, "  Tokens:    %d in / %d out\n", totalInput, totalOutput)
	}
	fmt.Fprintf(&b, "  Modified:  %d file(s)\n", len(modifiedFiles))
	for _, f := range modifiedFiles {
		fmt.Fprintf(&b, "    - %s\n", f)
	}
	return strings.TrimRight(b.String(), "\n")
}

func safeGetSessionName(ctx sdk.Context) (*string, error) {
	return ctx.GetSessionName()
}

func safeSetSessionName(ctx sdk.Context, name string) error {
	return ctx.SetSessionName(name)
}
