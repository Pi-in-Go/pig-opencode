package pigopencode

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func (s *runtimeState) registerV2Commands(ext *sdk.Extension) {
	ext.Command("btw", "One-shot answer from the session's context without adding to it", s.cmdBtw)
	ext.Command("side", "One-shot answer from the session's context without adding to it", s.cmdBtw)
	ext.Command("cd", "Change working directory", s.cmdCd)
	ext.Command("clear", "Clear session", func(ctx sdk.Context, _ string) error {
		return s.cmdNew(ctx)
	})
	ext.Command("connect", "Connect an integration", s.cmdConnect)
	ext.Command("auth", "Connect an integration", s.cmdConnect)
	ext.Command("login", "Connect an integration", s.cmdConnect)
	ext.Command("editor", "Open editor", s.cmdEditor)
	ext.Command("highlights", "Show release highlights", func(ctx sdk.Context, _ string) error {
		return s.cmdHighlights(ctx)
	})
	ext.Command("rename", "Rename session", s.cmdRename)
	ext.Command("speed", "Switch model speed", s.cmdSpeed)
	ext.Command("fast", "Switch model speed", s.cmdSpeed)
	ext.Command("stats", "Usage statistics", func(ctx sdk.Context, _ string) error {
		return s.cmdStats(ctx)
	})
	ext.Command("timeline", "Jump to message", func(ctx sdk.Context, _ string) error {
		return s.cmdTimeline(ctx)
	})
	ext.Command("usage", "View usage", func(ctx sdk.Context, _ string) error {
		return s.cmdUsage(ctx)
	})
	ext.Command("worktrees", "Manage workspaces", s.cmdWorktrees)
	ext.Command("open", "Open session or project", s.cmdOpen)
	ext.Command("projects", "Open session or project", s.cmdOpen)
	ext.Command("project", "Open session or project", s.cmdOpen)
	ext.Command("plugins", "Plugins", func(ctx sdk.Context, _ string) error {
		return s.cmdPlugins(ctx)
	})
	ext.Command("debug", "View debug info", func(ctx sdk.Context, _ string) error {
		return s.cmdDebug(ctx)
	})
	ext.Command("dropin", "Show or toggle native OpenCode drop-in discovery (status | on | off [--project])", s.cmdDropIn)
	ext.Command("goal", "keep working until an objective is met [pause|resume|clear]", s.cmdGoal)
	ext.Command("fork", "Fork session from message", s.cmdFork)
	ext.Command("reload", "Reload configuration", s.cmdReload)
	ext.Command("background", "Background active tasks", func(ctx sdk.Context, _ string) error {
		bgMgr := s.getBgShells()
		bgMgr.mu.Lock()
		running := 0
		for _, p := range bgMgr.procs {
			if p != nil && !p.Done {
				running++
			}
		}
		bgMgr.mu.Unlock()
		safeNotify(ctx, fmt.Sprintf("Backgrounded active run (%d background shell task(s) tracked).", running), "info")
		return nil
	})
	ext.Command("queue", "Manage queued prompts (list | steer <idx> | drop <idx> | clear)", s.cmdQueue)
	ext.Command("automation", "create an automation, or list, pause, resume and delete this project's automations", s.cmdAutomation)
	ext.Command("pair", "Pair device", s.cmdPair)
	ext.Command("web", "Pair device", s.cmdPair)
	ext.Command("restart", "Restart service", s.cmdRestart)
	ext.Command("update", "Update OpenCode", s.cmdUpdate)
	ext.Command("shell", "Configure global default shell (PatchGlobalShell)", s.cmdShell)
}

func (s *runtimeState) cmdBtw(ctx sdk.Context, args string) error {
	// Upstream packages/tui/src/feature-plugins/prompt/btw.tsx:60-64:
	// `/btw` requires an active session with messages; on Home screen, warn and return.
	branch, _ := safeGetBranch(ctx)
	hasSessionMsg := false
	for _, entry := range branch {
		if entry.Type == "message" && (entry.Role == "user" || entry.Role == "assistant") {
			hasSessionMsg = true
			break
		}
	}
	if !hasSessionMsg && safeHasUI(ctx) {
		safeNotify(ctx, "Open a session first", "warning")
		return nil
	}

	question := strings.TrimSpace(args)
	if question == "" {
		if safeHasUI(ctx) {
			ans, ok, err := ctx.Input("/btw", "Ask anything")
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			question, _ = ans.(string)
			question = strings.TrimSpace(question)
		}
	}
	if question == "" {
		safeNotify(ctx, "Usage: /btw <question>", "info")
		return nil
	}

	var history []map[string]any
	start := 0
	if len(branch) > 12 {
		start = len(branch) - 12
	}
	for _, entry := range branch[start:] {
		if entry.Type != "message" || (entry.Role != "user" && entry.Role != "assistant") {
			continue
		}
		text := strings.TrimSpace(entry.Content)
		if text == "" {
			continue
		}
		if len(text) > 1500 {
			text = text[:1500] + "..."
		}
		history = append(history, map[string]any{
			"role":    entry.Role,
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	}
	history = append(history, map[string]any{
		"role":    "user",
		"content": []map[string]any{{"type": "text", "text": question}},
	})

	providerID := safeModelProvider(ctx)
	modelID := safeModelID(ctx)
	var resolvedModel map[string]any
	if providerID != "" && modelID != "" {
		if m, err := safeFindModel(ctx, providerID, modelID); err == nil && m != nil {
			resolvedModel = m
		}
	}
	if resolvedModel == nil && modelID != "" {
		resolvedModel = map[string]any{"id": modelID, "provider": providerID}
	}
	if resolvedModel == nil {
		safeNotify(ctx, fmt.Sprintf("/btw (%s): no active model available for side-question completion. Connect a provider with /connect or /login first.", truncateSingleLine(question, 60)), "warning")
		return nil
	}

	s.safeSetStatus(ctx, "opencode:btw", "pending|"+question)
	auth, _ := safeGetModelAuth(ctx, resolvedModel)
	req := map[string]any{
		"systemPrompt": "The user is asking a quick side question about the conversation so far. Answer directly and concisely from what you already know. Do not call any tools.",
		"messages":     history,
	}
	raw, err := safeComplete(ctx, resolvedModel, req, auth)
	if err != nil {
		s.safeSetStatus(ctx, "opencode:btw", "")
		safeNotify(ctx, fmt.Sprintf("/btw unavailable (%v). Ask in the main thread or verify authentication with /connect.", err), "warning")
		return nil
	}
	text, _ := extractCompletionResult(raw)
	text = strings.TrimSpace(text)
	if text == "" {
		text = "(empty response)"
	}
	s.safeSetStatus(ctx, "opencode:btw", "answer|"+question+"|"+text)
	safeNotify(ctx, fmt.Sprintf("/btw %s\n\n%s", question, text), "info")
	return nil
}

func (s *runtimeState) cmdCd(ctx sdk.Context, args string) error {
	target := strings.TrimSpace(args)
	if target == "" {
		safeNotify(ctx, "Directory is required", "error")
		return nil
	}
	if _, err := s.setCwd(ctx, target); err != nil {
		safeNotify(ctx, fmt.Sprintf("Failed to change directory: %v", err), "error")
		return nil
	}
	// Upstream packages/tui/src/component/prompt/index.tsx:274-313 updates location silently on success.
	return nil
}

func (s *runtimeState) cmdConnect(ctx sdk.Context, args string) error {
	target := strings.TrimSpace(args)
	avail, err := safeGetAvailableModels(ctx)
	providers := make(map[string]int)
	if err == nil {
		for _, m := range avail {
			prov, _ := m["provider"].(string)
			if prov != "" {
				providers[prov]++
			}
		}
	}
	cfg := s.getConfig()
	for k := range cfg.Provider {
		if _, ok := providers[k]; !ok {
			providers[k] = 0
		}
	}
	for k := range cfg.Providers {
		if _, ok := providers[k]; !ok {
			providers[k] = 0
		}
	}

	names := make([]string, 0, len(providers))
	for p := range providers {
		if cfg != nil && len(cfg.ManagedPolicies) > 0 {
			if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "integration.connect", p); eff == "deny" {
				continue
			}
		}
		names = append(names, p)
	}
	sort.Strings(names)

	if target == "" && safeHasUI(ctx) && len(names) > 0 {
		opts := make([]string, 0, len(names))
		for _, p := range names {
			opts = append(opts, fmt.Sprintf("%s (%d model(s))", p, providers[p]))
		}
		choice, ok, selErr := ctx.Select("Configured / Available Providers (use /login <provider> to authenticate)", opts)
		if selErr != nil || !ok {
			return selErr
		}
		if str, ok := choice.(string); ok {
			fields := strings.Fields(str)
			if len(fields) > 0 {
				target = fields[0]
			}
		}
	}

	if target != "" {
		if cfg != nil && len(cfg.ManagedPolicies) > 0 {
			if eff, msg := EvaluateManagedPolicy(cfg.ManagedPolicies, "integration.connect", target); eff == "deny" {
				safeNotify(ctx, fmt.Sprintf("%s (integration %q)", msg, target), "warning")
				return nil
			}
		}
		safeNotify(ctx, fmt.Sprintf("Provider %q: run `/login %s` to authenticate or update credentials, or configure `providers.%s` in opencode.json.", target, target, target), "info")
		return nil
	}

	var b strings.Builder
	b.WriteString("Provider Authentication\n")
	if len(names) == 0 {
		b.WriteString("  No authenticated providers detected.\n")
	} else {
		for _, p := range names {
			fmt.Fprintf(&b, "  - %s: %d available model(s)\n", p, providers[p])
		}
	}
	b.WriteString("Use `/login <provider>` to authenticate a provider.")
	safeNotify(ctx, b.String(), "info")
	return nil
}

func (s *runtimeState) cmdEditor(ctx sdk.Context, _ string) error {
	if !safeHasUI(ctx) {
		safeNotify(ctx, "/editor requires an interactive terminal UI.", "warning")
		return nil
	}
	currentText, _ := ctx.GetEditorText()

	// Use PiG's host-managed multi-line Editor dialog (fused-safe: never touches
	// process-global os.Stdin/os.Stdout/os.Stderr, and preserves full TUI state).
	edited, ok, err := ctx.Editor("Edit prompt", currentText)
	if err != nil {
		safeNotify(ctx, fmt.Sprintf("Failed to open prompt editor: %v", err), "warning")
		return nil
	}
	if !ok {
		return nil
	}
	text, _ := edited.(string)
	ctx.SetEditorText(strings.TrimRight(text, "\r\n"))
	safeNotify(ctx, fmt.Sprintf("Loaded edited prompt (%d chars).", len(text)), "info")
	return nil
}

func (s *runtimeState) cmdHighlights(ctx sdk.Context) error {
	text := strings.Join([]string{
		"OpenCode v2.7.0 / pig-opencode v0.2.0 Highlights:",
		"  • Searchable /themes Swatch Picker: Type-to-filter across all 47 themes with 5-color ANSI swatch previews (respecting NO_COLOR).",
		"  • Command Palette Session Jump: Paste a session ID (`ses_...`, UUID, prefix, or `opencode://session/<id>`) into Ctrl+P to jump straight to `/resume <id>`.",
		"  • Built-In Worktree Tools: Manage isolated git worktrees via /worktrees or Code Mode (`tools.opencode.worktree_list`, `worktree_create`, `worktree_remove`).",
		"  • Live Code Mode Bridge: `execute` scripts call real Go-backed `tools.opencode.*` (`models`, `cd`, `session_read`, `session_search`, `session_rename`, `session_move`, `session_interrupt`, `worktree_*`, `list_mcp_resources`).",
		"  • Ephemeral /btw Side-Questions: Ask quick questions against current conversation context without polluting the session transcript (alias: /side).",
		"  • Code Mode fetch(): HTTP requests and curated `opencode:///api/...` routes under webfetch/opencode_api permissions; `explore` enables `execute` by default.",
		"  • Exact 11 Default Wire Tools & 47 Themes: Native Go binary on PiG 1.0.0 with alphabetical `/` command autocomplete, head+tail output truncation, and Ctrl+Shift+P / Super+K palette shortcuts.",
	}, "\n")
	safeNotify(ctx, text, "info")
	return nil
}

func (s *runtimeState) cmdRename(ctx sdk.Context, args string) error {
	title := strings.TrimSpace(args)
	if title == "" {
		if safeHasUI(ctx) {
			ans, ok, err := ctx.Input("Rename session", "Enter a short session title")
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			title, _ = ans.(string)
			title = strings.TrimSpace(title)
		}
	}
	if title == "" {
		safeNotify(ctx, "Usage: /rename <title>", "info")
		return nil
	}
	if err := safeSetSessionName(ctx, title); err != nil {
		safeNotify(ctx, fmt.Sprintf("Failed to rename session: %v", err), "warning")
		return nil
	}
	// Upstream routes/session/index.tsx:1178-1186 updates session title silently on success.
	return nil
}

func (s *runtimeState) cmdSpeed(ctx sdk.Context, args string) error {
	if cfg := s.getConfig(); cfg != nil && !cfg.FeatureEnabled("model_speeds") {
		// Still allow explicit speed toggle when user explicitly passes an argument or flag is on;
		// if explicitly disabled via experimental.model_speeds: false, report it.
		if v, exists := cfg.Experimental["model_speeds"]; exists {
			if b, ok := v.(bool); ok && !b {
				safeNotify(ctx, "Model speed switching is disabled (experimental.model_speeds=false).", "warning")
				return nil
			}
		}
	}
	target := strings.ToLower(strings.TrimSpace(args))
	if target == "" {
		if s.getSpeed() == "fast" {
			target = "standard"
		} else {
			target = "fast"
		}
	}
	// Upstream models-dev.ts TIERS: standby, flex, priority (aliased to fast), fast, ultrafast, plus standard.
	switch target {
	case "standard", "standby", "flex", "priority", "fast", "ultrafast":
	default:
		safeNotify(ctx, fmt.Sprintf("Unknown speed tier %q. Valid options: standard, standby, flex, priority, fast, ultrafast", target), "warning")
		return nil
	}
	s.setSpeed(ctx, target)
	safeNotify(ctx, fmt.Sprintf("Model speed tier set to %s", target), "info")
	return nil
}

func (s *runtimeState) cmdStats(ctx sdk.Context) error {
	branch, _ := safeGetBranch(ctx)
	modified := s.getModifiedFiles()
	summary := GenerateSessionSummary(branch, modified)

	var b strings.Builder
	b.WriteString(summary)

	if usage, err := safeGetContextUsage(ctx); err == nil && usage != nil {
		b.WriteString("\n")
		tokensStr := "unknown"
		if usage.Tokens != nil {
			tokensStr = fmt.Sprintf("%d", *usage.Tokens)
		}
		pctStr := ""
		if usage.Percent != nil {
			pctStr = fmt.Sprintf(" (%.1f%%)", *usage.Percent)
		}
		fmt.Fprintf(&b, "  Context:   %s / %d tokens%s", tokensStr, usage.ContextWindow, pctStr)
	}

	if info, err := safeGetModelInfo(ctx); err == nil && info != nil {
		var inTok, outTok int
		for _, e := range branch {
			if e.Usage != nil {
				inTok += e.Usage.Input
				outTok += e.Usage.Output
			}
		}
		if (inTok > 0 || outTok > 0) && (info.InputCostPer1M > 0 || info.OutputCostPer1M > 0) {
			cost := (float64(inTok)/1_000_000.0)*info.InputCostPer1M + (float64(outTok)/1_000_000.0)*info.OutputCostPer1M
			fmt.Fprintf(&b, "\n  Est. Cost: $%.4f", cost)
		}
	}

	if sessFilePtr, err := safeGetSessionFile(ctx); err == nil && sessFilePtr != nil && *sessFilePtr != "" {
		sessDir := filepath.Dir(*sessFilePtr)
		if entries, readErr := os.ReadDir(sessDir); readErr == nil {
			count := 0
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".jsonl") {
					count++
				}
			}
			fmt.Fprintf(&b, "\n  Saved:     %d session file(s) in %s", count, sessDir)
		}
	}

	safeNotify(ctx, b.String(), "info")
	return nil
}

func (s *runtimeState) cmdTimeline(ctx sdk.Context) error {
	branch, err := safeGetBranch(ctx)
	if err != nil {
		safeNotify(ctx, fmt.Sprintf("Failed to read session timeline: %v", err), "warning")
		return nil
	}
	type turnEntry struct {
		id    string
		label string
	}
	var turns []turnEntry
	idx := 0
	for _, entry := range branch {
		if entry.Type != "message" || (entry.Role != "user" && entry.Role != "assistant") {
			continue
		}
		idx++
		snippet := truncateSingleLine(strings.TrimSpace(entry.Content), 80)
		if snippet == "" && len(entry.ToolCalls) > 0 {
			snippet = fmt.Sprintf("[%d tool call(s)]", len(entry.ToolCalls))
		}
		label := fmt.Sprintf("#%d [%s] %s", idx, entry.Role, snippet)
		turns = append(turns, turnEntry{id: entry.ID, label: label})
	}
	if len(turns) == 0 {
		safeNotify(ctx, "Timeline is empty (no messages in current branch).", "info")
		return nil
	}

	labels := make([]string, len(turns))
	idByLabel := make(map[string]string, len(turns))
	for i, t := range turns {
		labels[i] = t.label
		idByLabel[t.label] = t.id
	}

	if !safeHasUI(ctx) {
		safeNotify(ctx, "Session Timeline:\n  "+strings.Join(labels, "\n  "), "info")
		return nil
	}
	choice, ok, selErr := ctx.Select("Session Timeline", labels)
	if selErr != nil || !ok {
		return selErr
	}
	chosen, _ := choice.(string)
	targetID := idByLabel[chosen]
	if targetID == "" {
		safeNotify(ctx, fmt.Sprintf("Selected %s (entry has no tree ID for navigation).", chosen), "info")
		return nil
	}
	res, navErr := ctx.NavigateTree(targetID, nil)
	if navErr != nil {
		safeNotify(ctx, fmt.Sprintf("Timeline navigation failed: %v", navErr), "warning")
		return nil
	}
	if res.Cancelled {
		safeNotify(ctx, "Timeline navigation cancelled.", "info")
		return nil
	}
	safeNotify(ctx, fmt.Sprintf("Navigated to %s", chosen), "info")
	return nil
}

func (s *runtimeState) cmdUsage(ctx sdk.Context) error {
	modelName := safeModelQualified(ctx)
	if modelName == "" {
		modelName = safeModelID(ctx)
	}
	if modelName == "" {
		modelName = "(none)"
	}
	thinking, _ := safeGetThinkingLevel(ctx)
	if thinking == "" {
		thinking = "off"
	}

	var b strings.Builder
	b.WriteString("Model & Context Usage\n")
	fmt.Fprintf(&b, "  Model:    %s\n", modelName)
	fmt.Fprintf(&b, "  Speed:    %s\n", s.getSpeed())
	fmt.Fprintf(&b, "  Thinking: %s\n", thinking)

	usage, err := safeGetContextUsage(ctx)
	if err == nil && usage != nil {
		tok := "unknown"
		if usage.Tokens != nil {
			tok = fmt.Sprintf("%d", *usage.Tokens)
		}
		pct := ""
		if usage.Percent != nil {
			pct = fmt.Sprintf(" (%.1f%%)", *usage.Percent)
		}
		fmt.Fprintf(&b, "  Context:  %s / %d tokens%s\n", tok, usage.ContextWindow, pct)
	} else {
		b.WriteString("  Context:  unavailable\n")
	}

	if info, mErr := safeGetModelInfo(ctx); mErr == nil && info != nil {
		if info.InputCostPer1M > 0 || info.OutputCostPer1M > 0 {
			fmt.Fprintf(&b, "  Pricing:  $%.2f/1M in, $%.2f/1M out\n", info.InputCostPer1M, info.OutputCostPer1M)
		}
		if branch, bErr := safeGetBranch(ctx); bErr == nil {
			var inTok, outTok int
			for _, e := range branch {
				if e.Usage != nil {
					inTok += e.Usage.Input
					outTok += e.Usage.Output
				}
			}
			if inTok > 0 || outTok > 0 {
				cost := (float64(inTok)/1_000_000.0)*info.InputCostPer1M + (float64(outTok)/1_000_000.0)*info.OutputCostPer1M
				fmt.Fprintf(&b, "  Session:  %d in / %d out ($%.4f)\n", inTok, outTok, cost)
			}
		}
	}
	safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

type gitWorktreeEntry struct {
	Path   string `json:"path"`
	Head   string `json:"head,omitempty"`
	Branch string `json:"branch,omitempty"`
	Bare   bool   `json:"bare,omitempty"`
}

func listGitWorktrees(cwd string) ([]gitWorktreeEntry, error) {
	gitCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "worktree", "list", "--porcelain")
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git worktree list failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return parseGitWorktreePorcelain(string(out)), nil
}

func parseGitWorktreePorcelain(raw string) []gitWorktreeEntry {
	var entries []gitWorktreeEntry
	var cur *gitWorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			entries = append(entries, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			flush()
			cur = &gitWorktreeEntry{Path: strings.TrimSpace(strings.TrimPrefix(line, "worktree "))}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch "):
			br := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			cur.Branch = strings.TrimPrefix(br, "refs/heads/")
		case line == "bare":
			cur.Bare = true
		}
	}
	flush()
	return entries
}

func (s *runtimeState) createGitWorktree(cwd, branch, targetPath, baseRef string) (gitWorktreeEntry, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return gitWorktreeEntry{}, fmt.Errorf("branch or worktree name is required")
	}
	cfg := s.getConfig()
	if cfg != nil && cfg.Worktree.Prefix != "" && !strings.HasPrefix(branch, cfg.Worktree.Prefix) {
		branch = cfg.Worktree.Prefix + branch
	}
	dest := strings.TrimSpace(targetPath)
	if dest == "" {
		safeName := strings.NewReplacer("/", "-", " ", "-", "\\", "-").Replace(branch)
		baseDir := ""
		if cfg != nil && strings.TrimSpace(cfg.Worktree.Directory) != "" {
			baseDir = expandHomePath(strings.TrimSpace(cfg.Worktree.Directory))
			if !filepath.IsAbs(baseDir) && cwd != "" {
				baseDir = filepath.Join(cwd, baseDir)
			}
		} else if cfg != nil && strings.TrimSpace(cfg.Worktree.BaseDir) != "" {
			baseDir = expandHomePath(strings.TrimSpace(cfg.Worktree.BaseDir))
			if !filepath.IsAbs(baseDir) && cwd != "" {
				baseDir = filepath.Join(cwd, baseDir)
			}
		} else {
			root := workspaceRoot(cwd)
			baseDir = filepath.Join(filepath.Dir(root), filepath.Base(root)+"-worktrees")
		}
		dest = filepath.Join(baseDir, safeName)
	} else {
		dest = resolveToolPath(cwd, dest)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return gitWorktreeEntry{}, fmt.Errorf("failed to prepare worktree parent dir: %w", err)
	}

	// Check if branch already exists; if so check it out, otherwise create -b.
	gitCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	checkCmd := exec.CommandContext(gitCtx, "git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	checkCmd.Dir = cwd
	branchExists := checkCmd.Run() == nil

	var gitArgs []string
	if branchExists {
		gitArgs = []string{"worktree", "add", dest, branch}
	} else {
		gitArgs = []string{"worktree", "add", "-b", branch, dest}
		if strings.TrimSpace(baseRef) != "" {
			gitArgs = append(gitArgs, strings.TrimSpace(baseRef))
		}
	}
	cmd := exec.CommandContext(gitCtx, "git", gitArgs...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		return gitWorktreeEntry{}, fmt.Errorf("git worktree add failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	absDest, _ := filepath.Abs(dest)
	if absDest == "" {
		absDest = dest
	}
	return gitWorktreeEntry{Path: absDest, Branch: branch}, nil
}

func removeGitWorktree(cwd, targetPath string, force bool) error {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return fmt.Errorf("worktree path is required")
	}
	absPath := resolveToolPath(cwd, targetPath)
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, absPath)
	gitCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git worktree remove failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func (s *runtimeState) cmdWorktrees(ctx sdk.Context, args string) error {
	cwd := s.effectiveCwd(ctx)
	fields := strings.Fields(strings.TrimSpace(args))
	sub := "list"
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
	}

	switch sub {
	case "list", "ls":
		list, err := listGitWorktrees(cwd)
		if err != nil {
			safeNotify(ctx, err.Error(), "warning")
			return nil
		}
		if len(list) == 0 {
			safeNotify(ctx, "No git worktrees found.", "info")
			return nil
		}
		var b strings.Builder
		b.WriteString("Git Worktrees:\n")
		for _, wt := range list {
			br := wt.Branch
			if br == "" && wt.Bare {
				br = "(bare)"
			} else if br == "" {
				br = "(detached)"
			}
			shortHead := wt.Head
			if len(shortHead) > 8 {
				shortHead = shortHead[:8]
			}
			fmt.Fprintf(&b, "  - %s  [%s] %s\n", wt.Path, br, shortHead)
		}
		safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
		return nil

	case "create", "add":
		if len(fields) < 2 {
			safeNotify(ctx, "Usage: /worktrees create <branch> [path] [base]", "info")
			return nil
		}
		branch := fields[1]
		targetPath := ""
		baseRef := ""
		if len(fields) >= 3 {
			targetPath = fields[2]
		}
		if len(fields) >= 4 {
			baseRef = fields[3]
		}
		entry, err := s.createGitWorktree(cwd, branch, targetPath, baseRef)
		if err != nil {
			safeNotify(ctx, err.Error(), "warning")
			return nil
		}
		safeNotify(ctx, fmt.Sprintf("Created worktree %s [%s]", entry.Path, entry.Branch), "info")
		return nil

	case "remove", "rm", "delete":
		if len(fields) < 2 {
			safeNotify(ctx, "Usage: /worktrees remove <path> [--force]", "info")
			return nil
		}
		force := false
		var target string
		for _, tok := range fields[1:] {
			if tok == "--force" || tok == "-f" {
				force = true
			} else if target == "" {
				target = tok
			}
		}
		if err := removeGitWorktree(cwd, target, force); err != nil {
			safeNotify(ctx, err.Error(), "warning")
			return nil
		}
		safeNotify(ctx, fmt.Sprintf("Removed worktree %s", target), "info")
		return nil

	default:
		safeNotify(ctx, "Usage: /worktrees [list | create <branch> [path] | remove <path> [--force]]", "info")
		return nil
	}
}

func (s *runtimeState) cmdOpen(ctx sdk.Context, args string) error {
	target := strings.TrimSpace(args)
	if target != "" {
		return s.cmdCd(ctx, target)
	}
	cwd := s.effectiveCwd(ctx)
	root := workspaceRoot(cwd)
	isGit := isGitRepo(cwd)
	var b strings.Builder
	b.WriteString("Current Project\n")
	fmt.Fprintf(&b, "  Working Dir: %s\n", cwd)
	fmt.Fprintf(&b, "  Workspace:   %s\n", root)
	fmt.Fprintf(&b, "  Git Repo:    %v\n", isGit)
	if isGit {
		if wts, err := listGitWorktrees(cwd); err == nil && len(wts) > 1 {
			fmt.Fprintf(&b, "  Worktrees:   %d\n", len(wts))
			for _, wt := range wts {
				fmt.Fprintf(&b, "    - %s [%s]\n", wt.Path, wt.Branch)
			}
		}
	}
	b.WriteString("Use `/open <path>` or `/cd <path>` to switch directories.")
	safeNotify(ctx, b.String(), "info")
	return nil
}

func (s *runtimeState) cmdPlugins(ctx sdk.Context) error {
	cfg := s.getConfig()
	var configured []string
	seen := make(map[string]bool)
	for _, p := range append(append([]string(nil), cfg.Plugin...), cfg.Plugins...) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			configured = append(configured, p)
		}
	}
	sort.Strings(configured)

	var b strings.Builder
	b.WriteString("OpenCode Plugins & Fused Components\n")
	b.WriteString("  Fused PiG extensions:\n")
	b.WriteString("    - pig-opencode (OpenCode v2.7.0 tools, agents, commands, Code Mode, permissions)\n")
	b.WriteString("    - pig-mcp-adapter (opencode.json MCP bridge)\n")
	if disabled, src := isHarnessDropInDisabledFor(s.effectiveCwd(ctx), pigAgentDir()); disabled {
		fmt.Fprintf(&b, "  Native OpenCode drop-in discovery: disabled (%s)\n", src)
	} else if len(cfg.DiscoveredPlugins) > 0 {
		fmt.Fprintf(&b, "  Discovered OpenCode plugins (%d):\n", len(cfg.DiscoveredPlugins))
		for _, p := range cfg.DiscoveredPlugins {
			line := fmt.Sprintf("    - %s [%s]", p.Name, p.Kind)
			if len(p.Bridged) > 0 {
				line += " bridged: " + strings.Join(p.Bridged, ", ")
			}
			if p.Notes != "" {
				line += " — " + p.Notes
			}
			if p.SourcePath != "" {
				line += fmt.Sprintf(" (%s)", p.SourcePath)
			}
			b.WriteString(line + "\n")
		}
	} else if len(configured) == 0 {
		b.WriteString("  Configured in opencode.json: none\n")
	} else {
		fmt.Fprintf(&b, "  Configured in opencode.json (%d):\n", len(configured))
		for _, p := range configured {
			fmt.Fprintf(&b, "    - %s\n", p)
		}
	}
	safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

func (s *runtimeState) cmdDropIn(ctx sdk.Context, args string) error {
	cwd := s.effectiveCwd(ctx)
	agentDir := pigAgentDir()
	fields := strings.Fields(strings.TrimSpace(args))

	action := "status"
	projectScope := false
	for _, f := range fields {
		switch strings.ToLower(f) {
		case "--project", "-p":
			projectScope = true
		case "status", "on", "off":
			action = strings.ToLower(f)
		default:
			safeNotify(ctx, "Usage: /dropin [status|on|off] [--project]", "warning")
			return nil
		}
	}

	if action == "on" || action == "off" {
		enabled := action == "on"
		var targetPath string
		var scopeLabel string
		if projectScope {
			if cwd == "" {
				safeNotify(ctx, "Cannot determine project directory for --project settings.", "error")
				return nil
			}
			targetPath = filepath.Join(cwd, ".pig", "settings.json")
			scopeLabel = "project"
		} else {
			if agentDir == "" {
				safeNotify(ctx, "Cannot determine global PiG agent directory.", "error")
				return nil
			}
			targetPath = filepath.Join(agentDir, "settings.json")
			scopeLabel = "global"
		}
		if err := setHarnessDiscoverySetting(targetPath, enabled); err != nil {
			safeNotify(ctx, fmt.Sprintf("Failed to update %s: %v", targetPath, err), "error")
			return nil
		}
		stateWord := "enabled"
		if !enabled {
			stateWord = "disabled"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Native OpenCode drop-in discovery %s in %s settings (%s).\n", stateWord, scopeLabel, targetPath)
		if effDisabled, effSrc := isHarnessDropInDisabledFor(cwd, agentDir); effDisabled != !enabled {
			effWord := "enabled"
			if effDisabled {
				effWord = "disabled"
			}
			fmt.Fprintf(&b, "Note: currently overridden to %s by %s.\n", effWord, effSrc)
		}
		b.WriteString("Run /reload or restart PiG for changes to take effect.")
		safeNotify(ctx, b.String(), "info")
		return nil
	}

	disabled, src := isHarnessDropInDisabledFor(cwd, agentDir)
	stateWord := "enabled"
	if disabled {
		stateWord = "disabled"
	}
	cfg := s.getConfig()
	var b strings.Builder
	b.WriteString("Native OpenCode Drop-In Discovery\n")
	fmt.Fprintf(&b, "  Status:   %s (source: %s)\n", stateWord, src)
	if gDir := globalConfigDir(); gDir != "" {
		fmt.Fprintf(&b, "  Global:   %s\n", gDir)
	}
	if cwd != "" {
		fmt.Fprintf(&b, "  Project:  %s\n", filepath.Join(cwd, ".opencode"))
	}
	fmt.Fprintf(&b, "  Configs:  %d loaded\n", len(cfg.LoadedFiles))
	for _, f := range cfg.LoadedFiles {
		fmt.Fprintf(&b, "    - %s\n", f)
	}
	fmt.Fprintf(&b, "  Discovered: %d MCP, %d provider(s), %d agent(s), %d command(s), %d skill(s), %d plugin(s), %d instruction file(s)\n",
		len(cfg.MCP),
		len(cfg.Provider)+len(cfg.Providers),
		len(cfg.CustomAgents),
		len(cfg.CustomCommands),
		len(cfg.DiscoveredSkills),
		len(cfg.DiscoveredPlugins),
		len(cfg.InstructionFiles),
	)
	safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

func (s *runtimeState) cmdDebug(ctx sdk.Context) error {
	cwd := s.effectiveCwd(ctx)
	cfg := s.getConfig()
	modelID := safeModelID(ctx)
	modelQual := safeModelQualified(ctx)
	if modelQual == "" {
		modelQual = modelID
	}
	activeTools := activeToolListForModel(modelID, cfg)
	thinking, _ := safeGetThinkingLevel(ctx)

	s.mu.RLock()
	regMCP := append([]string(nil), s.registeredMCPs...)
	s.mu.RUnlock()

	var b strings.Builder
	b.WriteString("OpenCode Diagnostics\n")
	fmt.Fprintf(&b, "  Cwd:          %s\n", cwd)
	fmt.Fprintf(&b, "  Agent:        %s\n", s.getAgent())
	fmt.Fprintf(&b, "  Model:        %s\n", modelQual)
	fmt.Fprintf(&b, "  Theme:        %s\n", s.getTheme())
	fmt.Fprintf(&b, "  Speed:        %s\n", s.getSpeed())
	if thinking != "" {
		fmt.Fprintf(&b, "  Thinking:     %s\n", thinking)
	}
	if cfg.Timezone != "" {
		fmt.Fprintf(&b, "  Timezone:     %s\n", cfg.Timezone)
	}
	if cfg.Username != "" {
		fmt.Fprintf(&b, "  Username:     %s\n", cfg.Username)
	}
	fmt.Fprintf(&b, "  Snapshots:    %v\n", cfg.SnapshotsEnabled())
	fmt.Fprintf(&b, "  Active Tools: %s (%d)\n", strings.Join(activeTools, ", "), len(activeTools))
	fmt.Fprintf(&b, "  MCP:          %s\n", formatMCPStatus(cfg, regMCP))
	fmt.Fprintf(&b, "  Formatters:   %d configured\n", len(cfg.Formatter))
	if cfg.LSPDisabled {
		b.WriteString("  LSP Servers:  disabled (lsp=false)\n")
	} else if snaps := s.lsp.statusSnapshots(cfg); len(snaps) > 0 {
		var parts []string
		for _, sn := range snaps {
			if sn.Error != "" {
				parts = append(parts, fmt.Sprintf("%s=%s (%s)", sn.Name, sn.Status, sn.Error))
			} else {
				parts = append(parts, fmt.Sprintf("%s=%s", sn.Name, sn.Status))
			}
		}
		fmt.Fprintf(&b, "  LSP Servers:  %d configured (%s)\n", len(snaps), strings.Join(parts, ", "))
	} else {
		fmt.Fprintf(&b, "  LSP Servers:  %d configured\n", len(cfg.LSP))
	}
	fmt.Fprintf(&b, "  References:   %d configured\n", len(cfg.References))
	fmt.Fprintf(&b, "  Policies:     %d rule(s)\n", len(cfg.PolicyRules))
	fmt.Fprintf(&b, "  Config Files: %d loaded\n", len(cfg.LoadedFiles))
	for _, f := range cfg.LoadedFiles {
		fmt.Fprintf(&b, "    - %s\n", f)
	}
	if len(cfg.Warnings) > 0 {
		fmt.Fprintf(&b, "  Warnings (%d):\n", len(cfg.Warnings))
		for _, w := range cfg.Warnings {
			fmt.Fprintf(&b, "    ! %s\n", w)
		}
	}
	safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

func safeHasUI(ctx sdk.Context) bool {
	return ctx.HasUI()
}

func safeNotify(ctx sdk.Context, msg, level string) {
	ctx.Notify(msg, level)
}

func safeComplete(ctx sdk.Context, model, req, auth map[string]any) ([]byte, error) {
	return ctx.Complete(model, req, auth)
}

func safeGetAvailableModels(ctx sdk.Context) ([]map[string]any, error) {
	return ctx.ModelRegistry().GetAvailable()
}

func safeGetContextUsage(ctx sdk.Context) (*sdk.ContextUsage, error) {
	return ctx.GetContextUsage()
}

func safeGetModelInfo(ctx sdk.Context) (*sdk.ModelInfo, error) {
	return ctx.GetModelInfo()
}

func safeGetSessionFile(ctx sdk.Context) (*string, error) {
	return ctx.GetSessionFile()
}

func safeSetModelNamed(ctx sdk.Context, spec string) (bool, error) {
	return ctx.SetModelNamed(spec)
}
