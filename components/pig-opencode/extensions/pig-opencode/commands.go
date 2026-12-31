package pigopencode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// OpenCodeThemes lists all 35 upstream OpenCode v2.4.3 built-in themes in alphabetical order
// (matching frontend builtinThemePairs + system) so the themes picker scrolls to the active
// theme (`opencode`) in the exact same position as upstream.
var OpenCodeThemes = []string{
	"aura",
	"ayu",
	"carbonfox",
	"catppuccin",
	"catppuccin-frappe",
	"catppuccin-macchiato",
	"cobalt2",
	"cursor",
	"dracula",
	"everforest",
	"flexoki",
	"github",
	"gruvbox",
	"kanagawa",
	"lucent-orng",
	"material",
	"matrix",
	"mercury",
	"monokai",
	"nightowl",
	"nord",
	"one-dark",
	"opencode",
	"opencode-classic",
	"orng",
	"osaka-jade",
	"palenight",
	"rosepine",
	"solarized",
	"synthwave84",
	"system",
	"tokyonight",
	"vercel",
	"vesper",
	"zenburn",
}

var thinkingLevels = []string{"off", "minimal", "low", "medium", "high"}

func (s *runtimeState) registerShortcuts(ext *sdk.Extension) {
	// Note: ctrl+p (command palette) and ctrl+t (thinking cycle) are handled
	// natively in the D91 frontend (piglets/pig-opencode/frontend/frontend.go)
	// to avoid conflicting with PiG's built-in app.session.togglePath / ctrl+t bindings.
	ext.Shortcut("shift+tab", "Cycle OpenCode primary agent (Build/Plan)", func(ctx sdk.Context) error {
		next := s.cycleAgent(ctx)
		ctx.Notify(fmt.Sprintf("Switched agent to %s", next), "info")
		return nil
	})

	ext.Shortcut("f2", "Cycle recent OpenCode models", func(ctx sdk.Context) error {
		return s.cmdModels(ctx, "--recent")
	})
}

func (s *runtimeState) openCommandPalette(ctx sdk.Context) error {
	if !ctx.HasUI() {
		return s.cmdHelp(ctx)
	}
	items := []string{
		"Switch agent (/agents)",
		"Switch theme (/themes)",
		"Switch model (/models)",
		"Show status (/status)",
		"Show diff (/diff)",
		"Undo turn (/undo)",
		"Redo turn (/redo)",
		"Copy last response (/copy)",
		"Export transcript (/export)",
		"New session (/new)",
		"Compact session (/compact)",
		"Switch session (/sessions)",
		"Cycle thinking (/thinking)",
		"List MCPs (/mcps)",
		"List skills (/skills)",
	}
	choice, ok, err := ctx.Select("Commands", items)
	if err != nil || !ok {
		return err
	}
	sel, _ := choice.(string)
	switch sel {
	case "Switch agent (/agents)":
		return s.cmdAgents(ctx, "")
	case "Switch theme (/themes)":
		return s.cmdThemes(ctx, "")
	case "Switch model (/models)":
		return s.cmdModels(ctx, "")
	case "Show status (/status)":
		return s.cmdStatus(ctx)
	case "Show diff (/diff)":
		return s.cmdDiff(ctx)
	case "Undo turn (/undo)":
		return s.cmdUndo(ctx)
	case "Redo turn (/redo)":
		return s.cmdRedo(ctx)
	case "Copy last response (/copy)":
		return s.cmdCopy(ctx)
	case "Export transcript (/export)":
		return s.cmdExport(ctx, "")
	case "New session (/new)":
		return s.cmdNew(ctx)
	case "Compact session (/compact)":
		return s.cmdCompact(ctx)
	case "Switch session (/sessions)":
		return s.cmdSessions(ctx, "")
	case "Cycle thinking (/thinking)":
		return s.cmdThinking(ctx, "")
	case "List MCPs (/mcps)":
		return s.cmdMCPs(ctx)
	case "List skills (/skills)":
		return s.cmdSkills(ctx)
	}
	return nil
}

func (s *runtimeState) registerCommands(ext *sdk.Extension) {
	ext.Command("agents", "Switch agent", s.cmdAgents)
	ext.Command("agent", "Switch agent", s.cmdAgents)

	ext.Command("build", "Switch to build mode", func(ctx sdk.Context, _ string) error {
		if !s.isKnownAgent("build") {
			ctx.Notify("Agent \"build\" is disabled by configuration.", "warning")
			return nil
		}
		s.setAgent(ctx, "build")
		return nil
	})

	ext.Command("plan", "Switch to plan mode", func(ctx sdk.Context, _ string) error {
		if !s.isKnownAgent("plan") {
			ctx.Notify("Agent \"plan\" is disabled by configuration.", "warning")
			return nil
		}
		s.setAgent(ctx, "plan")
		return nil
	})

	ext.Command("themes", "Switch theme", s.cmdThemes)
	ext.Command("models", "Switch model", s.cmdModels)
	ext.Command("mcps", "MCP servers", func(ctx sdk.Context, _ string) error {
		return s.cmdMCPs(ctx)
	})
	ext.Command("status", "View status", func(ctx sdk.Context, _ string) error {
		return s.cmdStatus(ctx)
	})
	ext.Command("sessions", "Switch session", s.cmdSessions)
	ext.Command("resume", "Switch session", s.cmdSessions)
	ext.Command("continue", "Switch session", s.cmdSessions)
	ext.Command("takeover", "Take over an upstream OpenCode session", s.cmdTakeover)
	ext.Command("new", "New session", func(ctx sdk.Context, _ string) error {
		return s.cmdNew(ctx)
	})
	ext.Command("compact", "Compact session", func(ctx sdk.Context, _ string) error {
		return s.cmdCompact(ctx)
	})
	ext.Command("find", "Find in session", s.cmdFind)
	ext.Command("thinking", "Switch model variant", s.cmdThinking)
	ext.Command("variants", "Switch model variant", s.cmdThinking)
	ext.Command("effort", "Switch model variant", s.cmdThinking)
	ext.Command("undo", "Undo previous message (pass --keep-files to undo messages only)", func(ctx sdk.Context, args string) error {
		return s.cmdUndoWithOptions(ctx, strings.Contains(strings.ToLower(args), "keep-files"))
	})
	ext.Command("redo", "Redo", func(ctx sdk.Context, _ string) error {
		return s.cmdRedo(ctx)
	})
	ext.Command("copy", "Copy last assistant message", func(ctx sdk.Context, _ string) error {
		return s.cmdCopy(ctx)
	})
	ext.Command("export", "Export session transcript", s.cmdExport)
	ext.Command("diff", "Open diff viewer", func(ctx sdk.Context, _ string) error {
		return s.cmdDiff(ctx)
	})
	ext.Command("skills", "Skills", func(ctx sdk.Context, _ string) error {
		return s.cmdSkills(ctx)
	})

	ext.Command("init", "guided AGENTS.md setup", func(ctx sdk.Context, args string) error {
		prompt := strings.ReplaceAll(upstreamPromptInitialize, "${path}", s.effectiveCwd(ctx))
		prompt = strings.ReplaceAll(prompt, "$ARGUMENTS", strings.TrimSpace(args))
		return ctx.SendUserMessage(prompt, "")
	})

	ext.Command("review", "review changes [commit|branch|pr], defaults to uncommitted", func(ctx sdk.Context, args string) error {
		prompt := strings.ReplaceAll(upstreamPromptReview, "${path}", s.effectiveCwd(ctx))
		prompt = strings.ReplaceAll(prompt, "$ARGUMENTS", strings.TrimSpace(args))
		return ctx.SendUserMessage(prompt, "")
	})

	ext.Command("details", "Toggle tool output details", func(ctx sdk.Context, _ string) error {
		expanded, err := ctx.GetToolsExpanded()
		if err != nil {
			ctx.Notify(fmt.Sprintf("Failed to toggle details: %v", err), "warning")
			return nil
		}
		ctx.SetToolsExpanded(!expanded)
		if !expanded {
			ctx.Notify("Tool details expanded", "info")
		} else {
			ctx.Notify("Tool details collapsed", "info")
		}
		return nil
	})

	ext.Command("help", "Help", func(ctx sdk.Context, _ string) error {
		return s.cmdHelp(ctx)
	})

	exitFn := func(ctx sdk.Context, _ string) error {
		ctx.Shutdown()
		return nil
	}
	ext.Command("exit", "Exit the app", exitFn)
	ext.Command("quit", "Exit the app", exitFn)
	ext.Command("q", "Exit the app", exitFn)

	// Internal bridge used by the frontend when the user dismisses slash autocomplete
	// (Esc) and presses Enter on a non-argument, non-server `/word` (upstream
	// prompt/index.tsx:1197-1215, 1394-1438 sends it as a plain user prompt).
	ext.Command("__opencode_literal_prompt", "", func(ctx sdk.Context, args string) error {
		if args == "" {
			return nil
		}
		return ctx.SendUserMessage(args, "")
	})
}

func (s *runtimeState) cmdAgents(ctx sdk.Context, args string) error {
	target := strings.TrimSpace(args)
	primary := s.primaryAgentNames()
	if target == "" {
		if ctx.HasUI() {
			choice, ok, err := ctx.Select("Select OpenCode agent", primary)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			if str, ok := choice.(string); ok {
				target = str
			}
		} else {
			ctx.Notify(fmt.Sprintf("Active agent: %s (available: %s)", s.getAgent(), strings.Join(primary, ", ")), "info")
			return nil
		}
	}
	if target == "" {
		return nil
	}
	if !s.isKnownAgent(target) {
		ctx.Notify(fmt.Sprintf("Unknown agent %q. Available: %s", target, strings.Join(primary, ", ")), "warning")
		return nil
	}
	s.setAgent(ctx, target)
	ctx.Notify(fmt.Sprintf("Switched agent to %s", target), "info")
	return nil
}

// discoverCustomOpenCodeThemeNames scans standard OpenCode config dirs for themes/*.json.
func discoverCustomOpenCodeThemeNames(cwd string) []string {
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
			dirs = append(dirs, filepath.Join(xdg, "opencode"))
		} else {
			dirs = append(dirs, filepath.Join(home, ".config", "opencode"))
		}
		dirs = append(dirs, filepath.Join(home, ".opencode"))
	}
	if cwd != "" {
		dirs = append(dirs, filepath.Join(cwd, ".opencode"))
	}
	seen := make(map[string]struct{})
	var names []string
	for _, d := range dirs {
		entries, err := os.ReadDir(filepath.Join(d, "themes"))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			key := strings.ToLower(name)
			if _, dup := seen[key]; !dup && name != "" {
				seen[key] = struct{}{}
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// lookupOpenCodeTheme resolves a theme name case-insensitively against OpenCodeThemes
// (plus built-in light/classic/system aliases).
func lookupOpenCodeTheme(name string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return "", false
	}
	for _, t := range OpenCodeThemes {
		if strings.EqualFold(t, key) {
			return t, true
		}
	}
	switch key {
	case "opencode-light", "opencode-classic", "system":
		return key, true
	}
	return "", false
}

func (s *runtimeState) cmdThemes(ctx sdk.Context, args string) error {
	customNames := discoverCustomOpenCodeThemeNames(s.effectiveCwd(ctx))
	target := strings.TrimSpace(args)
	if target == "" {
		themes := OpenCodeThemes
		if len(customNames) > 0 {
			seen := make(map[string]struct{}, len(OpenCodeThemes)+len(customNames))
			themes = make([]string, 0, len(OpenCodeThemes)+len(customNames))
			for _, t := range OpenCodeThemes {
				seen[strings.ToLower(t)] = struct{}{}
				themes = append(themes, t)
			}
			for _, c := range customNames {
				if _, ok := seen[strings.ToLower(c)]; !ok {
					seen[strings.ToLower(c)] = struct{}{}
					themes = append(themes, c)
				}
			}
			sort.Strings(themes)
		}
		if ctx.HasUI() {
			choice, ok, err := ctx.Select("Select OpenCode theme", themes)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			if str, ok := choice.(string); ok {
				target = str
			}
		} else {
			ctx.Notify(fmt.Sprintf("Active theme: %s (%d available: %s)", s.getTheme(), len(themes), strings.Join(themes, ", ")), "info")
			return nil
		}
	}
	if target == "" {
		return nil
	}
	canonical, ok := lookupOpenCodeTheme(target)
	if !ok {
		for _, c := range customNames {
			if strings.EqualFold(c, target) {
				canonical, ok = c, true
				break
			}
		}
	}
	if !ok {
		ctx.Notify(fmt.Sprintf("Unknown theme %q — run /themes to pick from %d themes", target, len(OpenCodeThemes)), "error")
		return nil
	}
	s.setTheme(ctx, canonical)
	return nil
}

func (s *runtimeState) cmdModels(ctx sdk.Context, args string) error {
	target := strings.TrimSpace(args)
	if target == "--recent" || target == "-r" {
		recent := s.getRecentModels()
		if len(recent) < 2 {
			if len(recent) == 1 {
				safeNotify(ctx, fmt.Sprintf("Only one recent model recorded (%s).", recent[0]), "info")
			} else {
				safeNotify(ctx, "No recent models recorded yet. Switch models with /models first.", "info")
			}
			return nil
		}
		prev := recent[1]
		if _, setErr := safeSetModelNamed(ctx, prev); setErr != nil {
			safeNotify(ctx, fmt.Sprintf("Failed to switch to previous model %s: %v", prev, setErr), "warning")
			return nil
		}
		s.recordRecentModel(prev)
		s.syncActiveTools(ctx, prev)
		safeNotify(ctx, fmt.Sprintf("Switched to recent model %s", prev), "info")
		return nil
	}
	avail, err := ctx.ModelRegistry().GetAvailable()
	if err != nil {
		ctx.Notify(fmt.Sprintf("Failed to list models: %v", err), "warning")
		return nil
	}
	if len(avail) == 0 {
		ctx.Notify("No available models configured.", "info")
		return nil
	}

	disableFree := envTruthy("OPENCODE_DISABLE_FREE_MODELS")
	byLabel := make(map[string]map[string]any, len(avail))
	labels := make([]string, 0, len(avail))
	for _, m := range avail {
		prov, _ := m["provider"].(string)
		id, _ := m["id"].(string)
		if disableFree && isFreeTierModel(m, id) {
			continue
		}
		label := id
		if prov != "" && id != "" {
			label = prov + "/" + id
		}
		if label == "" {
			continue
		}
		if _, dup := byLabel[label]; !dup {
			byLabel[label] = m
			labels = append(labels, label)
		}
	}
	sort.Strings(labels)

	if target == "" {
		if ctx.HasUI() {
			choice, ok, selErr := ctx.Select("Select model", labels)
			if selErr != nil {
				return selErr
			}
			if !ok {
				return nil
			}
			target, _ = choice.(string)
		} else {
			msg := fmt.Sprintf("Current model: %s\nAvailable (%d):\n  %s", safeModelQualified(ctx), len(labels), strings.Join(labels, "\n  "))
			if sendErr := ctx.SendMessage("opencode-models", msg, true, sdk.SendMessageOptions{}); sendErr != nil {
				ctx.Notify(fmt.Sprintf("Current model: %s (%d available)", safeModelQualified(ctx), len(labels)), "info")
			}
			return nil
		}
	}
	if target == "" {
		return nil
	}

	if m, ok := byLabel[target]; ok {
		if changed, setErr := ctx.SetModel(m); setErr != nil {
			ctx.Notify(fmt.Sprintf("Failed to switch model to %s: %v", target, setErr), "warning")
			return nil
		} else if changed {
			if id, _ := m["id"].(string); id != "" {
				s.syncActiveTools(ctx, id)
			}
		}
		s.recordRecentModel(target)
		ctx.Notify(fmt.Sprintf("Switched model to %s", target), "info")
		return nil
	}

	// Try SetModelNamed for partial/qualified spec.
	if _, setErr := ctx.SetModelNamed(target); setErr != nil {
		ctx.Notify(fmt.Sprintf("Model %q not found or failed to switch: %v", target, setErr), "warning")
		return nil
	}
	s.syncActiveTools(ctx, target)
	s.recordRecentModel(target)
	ctx.Notify(fmt.Sprintf("Switched model to %s", target), "info")
	return nil
}

func (s *runtimeState) cmdMCPs(ctx sdk.Context) error {
	cfg := s.getConfig()
	reg, regErr := safeGetMcpServers(ctx)

	var b strings.Builder
	b.WriteString("MCP Servers:\n")
	if regErr == nil && len(reg) > 0 {
		fmt.Fprintf(&b, "  Registered (%d):\n", len(reg))
		for _, srv := range reg {
			target := srv.Config.URL
			if target == "" {
				target = srv.Config.Command
				if len(srv.Config.Args) > 0 {
					target += " " + strings.Join(srv.Config.Args, " ")
				}
			}
			fmt.Fprintf(&b, "    - %s [%s] %s\n", srv.Name, srv.Config.Type, target)
		}
	}
	if cfg != nil && len(cfg.MCP) > 0 {
		names := make([]string, 0, len(cfg.MCP))
		for k := range cfg.MCP {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Fprintf(&b, "  Configured in opencode.json (%d):\n", len(names))
		for _, name := range names {
			entry := cfg.MCP[name]
			status := "enabled"
			if entry.Enabled != nil && !*entry.Enabled {
				status = "disabled"
			}
			target := entry.URL
			if target == "" {
				target = strings.Join(entry.Command, " ")
			}
			fmt.Fprintf(&b, "    - %s (%s, %s) %s\n", name, entry.Type, status, target)
		}
	}
	if (regErr != nil || len(reg) == 0) && (cfg == nil || len(cfg.MCP) == 0) {
		b.WriteString("  None configured.\n")
	}
	ctx.Notify(strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

func (s *runtimeState) cmdStatus(ctx sdk.Context) error {
	cfg := s.getConfig()
	modified := s.getModifiedFiles()
	todos := s.getTodos()
	thinking, _ := safeGetThinkingLevel(ctx)

	s.mu.RLock()
	regMCP := append([]string(nil), s.registeredMCPs...)
	s.mu.RUnlock()

	var b strings.Builder
	fmt.Fprintf(&b, "OpenCode Status\n")
	fmt.Fprintf(&b, "  Agent:    %s\n", s.getAgent())
	fmt.Fprintf(&b, "  Theme:    %s\n", s.getTheme())
	fmt.Fprintf(&b, "  Model:    %s\n", safeModelQualified(ctx))
	if thinking != "" {
		fmt.Fprintf(&b, "  Thinking: %s\n", thinking)
	}
	fmt.Fprintf(&b, "  Configs:  %d loaded\n", len(cfg.LoadedFiles))
	for _, f := range cfg.LoadedFiles {
		fmt.Fprintf(&b, "    - %s\n", f)
	}
	fmt.Fprintf(&b, "  Skills:   %d discovered\n", len(cfg.DiscoveredSkills))
	fmt.Fprintf(&b, "  MCP:      %s\n", formatMCPStatus(cfg, regMCP))
	if cfg.LSPDisabled {
		fmt.Fprintf(&b, "  LSP:      disabled\n")
	} else if snaps := s.lsp.statusSnapshots(cfg); len(snaps) > 0 {
		var parts []string
		for _, sn := range snaps {
			parts = append(parts, fmt.Sprintf("%s=%s", sn.Name, sn.Status))
		}
		fmt.Fprintf(&b, "  LSP:      %d configured (%s)\n", len(snaps), strings.Join(parts, ", "))
	} else if len(cfg.LSP) > 0 {
		fmt.Fprintf(&b, "  LSP:      %d configured\n", len(cfg.LSP))
	}
	if sp := s.getSpeed(); sp != "" && sp != "standard" {
		fmt.Fprintf(&b, "  Speed:    %s\n", sp)
	}
	fmt.Fprintf(&b, "  Todos:    %d\n", len(todos))
	fmt.Fprintf(&b, "  Modified: %d file(s)\n", len(modified))
	if vcs := DetectVCSInfo(s.effectiveCwd(ctx)); vcs != nil {
		state := "clean"
		if vcs.Dirty {
			state = fmt.Sprintf("%d changed", len(vcs.Changed))
		}
		fmt.Fprintf(&b, "  VCS:      %s (%s, %s)\n", vcs.Kind, vcs.Branch, state)
	}
	if len(cfg.Warnings) > 0 {
		fmt.Fprintf(&b, "  Warnings: %d\n", len(cfg.Warnings))
		for _, w := range cfg.Warnings {
			fmt.Fprintf(&b, "    ! %s\n", w)
		}
	}
	ctx.Notify(strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

func (s *runtimeState) cmdSessions(ctx sdk.Context, args string) error {
	return s.handleSessionCommand(ctx, args, false)
}

func (s *runtimeState) cmdTakeover(ctx sdk.Context, args string) error {
	return s.handleSessionCommand(ctx, args, true)
}

func (s *runtimeState) handleSessionCommand(ctx sdk.Context, args string, upstreamOnly bool) error {
	target := strings.TrimSpace(args)
	if strings.HasPrefix(strings.ToLower(target), "opencode://session/") {
		target = strings.Trim(strings.TrimSpace(target[len("opencode://session/"):]), "/")
	}

	sessFilePtr, err := ctx.GetSessionFile()
	currentPath := ""
	sessDir := ""
	if err == nil && sessFilePtr != nil && *sessFilePtr != "" {
		currentPath = *sessFilePtr
		sessDir = filepath.Dir(currentPath)
	}

	type sessionItem struct {
		id       string
		path     string
		label    string
		modTime  time.Time
		upstream *upstreamSessionInfo
	}
	var list []sessionItem

	if !upstreamOnly && sessDir != "" {
		entries, readErr := os.ReadDir(sessDir)
		if readErr != nil {
			ctx.Notify(fmt.Sprintf("Failed to list session directory %s: %v", sessDir, readErr), "warning")
			return nil
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".jsonl") {
				continue
			}
			full := filepath.Join(sessDir, e.Name())
			info, statErr := e.Info()
			var mt time.Time
			if statErr == nil {
				mt = info.ModTime()
			}
			marker := ""
			if filepath.Clean(full) == filepath.Clean(currentPath) {
				marker = " (current)"
			}
			base := strings.TrimSuffix(e.Name(), ".jsonl")
			label := fmt.Sprintf("%s  [%s]%s", base, mt.Format("2006-01-02 15:04"), marker)
			list = append(list, sessionItem{id: base, path: full, label: label, modTime: mt})
		}
	}

	for _, up := range discoverUpstreamOpenCodeSessions() {
		upCopy := up
		titlePart := ""
		if upCopy.Title != "" {
			titlePart = " — " + truncateSingleLine(upCopy.Title, 40)
		}
		label := fmt.Sprintf("[upstream] %s%s  [%s]", upCopy.ID, titlePart, upCopy.ModTime.Format("2006-01-02 15:04"))
		list = append(list, sessionItem{
			id:       upCopy.ID,
			path:     upCopy.Path,
			label:    label,
			modTime:  upCopy.ModTime,
			upstream: &upCopy,
		})
	}

	if len(list) == 0 {
		if !upstreamOnly && currentPath == "" {
			ctx.Notify(fmt.Sprintf("Current session: %s (ephemeral / in-memory)", ctx.SessionName()), "info")
			return nil
		}
		if upstreamOnly {
			ctx.Notify("No upstream OpenCode sessions found.", "info")
		} else {
			ctx.Notify("No saved sessions found.", "info")
		}
		return nil
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].modTime.After(list[j].modTime)
	})

	activateItem := func(item sessionItem) error {
		if item.upstream != nil {
			targetDir := sessDir
			if targetDir == "" {
				targetDir = filepath.Join(os.TempDir(), "pig-opencode-sessions")
			}
			translatedPath, msgCount, tErr := translateUpstreamOpenCodeSession(*item.upstream, targetDir, s.effectiveCwd(ctx))
			if tErr != nil {
				ctx.Notify(fmt.Sprintf("Failed to translate upstream OpenCode session %s: %v", item.upstream.ID, tErr), "warning")
				return nil
			}
			res, swErr := ctx.SwitchSession(translatedPath, nil)
			if swErr != nil {
				ctx.Notify(fmt.Sprintf("Failed to switch to translated session: %v", swErr), "warning")
				return nil
			}
			if res.Cancelled {
				ctx.Notify("Session takeover cancelled.", "info")
				return nil
			}
			s.resetSessionState(ctx)
			ctx.Notify(fmt.Sprintf("Took over upstream OpenCode session %s (%d messages; original preserved)", item.upstream.ID, msgCount), "info")
			return nil
		}
		if currentPath != "" && filepath.Clean(item.path) == filepath.Clean(currentPath) {
			ctx.Notify(fmt.Sprintf("Already on session %s.", filepath.Base(item.path)), "info")
			return nil
		}
		res, swErr := ctx.SwitchSession(item.path, nil)
		if swErr != nil {
			ctx.Notify(fmt.Sprintf("Failed to switch session: %v", swErr), "warning")
			return nil
		}
		if res.Cancelled {
			ctx.Notify("Session switch cancelled.", "info")
			return nil
		}
		s.resetSessionState(ctx)
		ctx.Notify(fmt.Sprintf("Switched session to %s", filepath.Base(item.path)), "info")
		return nil
	}

	if target != "" {
		needle := strings.ToLower(target)
		var matched *sessionItem
		var prefixMatches []*sessionItem
		for i := range list {
			item := &list[i]
			lowID := strings.ToLower(item.id)
			lowBase := strings.ToLower(strings.TrimSuffix(filepath.Base(item.path), filepath.Ext(item.path)))
			if lowID == needle || lowBase == needle {
				matched = item
				break
			}
			if strings.HasPrefix(lowID, needle) || strings.Contains(lowID, needle) || strings.Contains(lowBase, needle) {
				prefixMatches = append(prefixMatches, item)
			}
		}
		if matched == nil && len(prefixMatches) > 0 {
			matched = prefixMatches[0]
		}
		if matched == nil {
			ctx.Notify(fmt.Sprintf("No saved session matching %q found.", target), "warning")
			return nil
		}
		return activateItem(*matched)
	}

	labels := make([]string, len(list))
	itemByLabel := make(map[string]sessionItem, len(list))
	for i, item := range list {
		labels[i] = item.label
		itemByLabel[item.label] = item
	}

	if !ctx.HasUI() {
		msg := "Sessions:\n  " + strings.Join(labels, "\n  ")
		if sendErr := ctx.SendMessage("opencode-sessions", msg, true, sdk.SendMessageOptions{}); sendErr != nil {
			ctx.Notify(fmt.Sprintf("Found %d session(s); latest: %s", len(labels), labels[0]), "info")
		}
		return nil
	}
	title := "Switch OpenCode session"
	if upstreamOnly {
		title = "Take over upstream OpenCode session"
	}
	choice, ok, selErr := ctx.Select(title, labels)
	if selErr != nil || !ok {
		return selErr
	}
	chosenLabel, _ := choice.(string)
	chosen, ok := itemByLabel[chosenLabel]
	if !ok {
		return nil
	}
	return activateItem(chosen)
}

func (s *runtimeState) cmdNew(ctx sdk.Context) error {
	res, err := ctx.NewSession(nil)
	if err != nil {
		ctx.Notify(fmt.Sprintf("Failed to start new session: %v", err), "warning")
		return nil
	}
	if res.Cancelled {
		ctx.Notify("New session cancelled.", "info")
		return nil
	}
	s.resetSessionState(ctx)
	ctx.Notify("Started new OpenCode session.", "info")
	return nil
}

func (s *runtimeState) cmdCompact(ctx sdk.Context) error {
	ctx.Compact(nil)
	ctx.Notify("Compacting session context...", "info")
	return nil
}

func (s *runtimeState) cmdFind(ctx sdk.Context, args string) error {
	query := strings.TrimSpace(args)
	if query == "" {
		ctx.Notify("Usage: /find <query>", "info")
		return nil
	}
	branch, err := ctx.GetBranch()
	if err != nil {
		ctx.Notify(fmt.Sprintf("Failed to read conversation branch: %v", err), "warning")
		return nil
	}
	qLower := strings.ToLower(query)
	var matches []string
	turn := 0
	for _, entry := range branch {
		if entry.Type != "message" || (entry.Role != "user" && entry.Role != "assistant") {
			continue
		}
		turn++
		if !strings.Contains(strings.ToLower(entry.Content), qLower) {
			continue
		}
		snippet := extractMatchSnippet(entry.Content, query, 120)
		matches = append(matches, fmt.Sprintf("  #%d [%s] %s", turn, entry.Role, snippet))
	}
	if len(matches) == 0 {
		ctx.Notify(fmt.Sprintf("No messages matching %q.", query), "info")
		return nil
	}
	msg := fmt.Sprintf("Found %d match(es) for %q:\n%s", len(matches), query, strings.Join(matches, "\n"))
	if sendErr := ctx.SendMessage("opencode-find", msg, true, sdk.SendMessageOptions{}); sendErr != nil {
		ctx.Notify(fmt.Sprintf("Found %d match(es) for %q", len(matches), query), "info")
	}
	return nil
}

func (s *runtimeState) cmdThinking(ctx sdk.Context, args string) error {
	target := strings.ToLower(strings.TrimSpace(args))
	// Upstream packages/tui/src/app.tsx:1020-1026: when active model has no reasoning variants
	// (neither Reasoning capability nor configured providers.<id>.models.<m>.variants), show
	// "No variants available" toast instead of cycling thinking levels.
	if target == "" {
		hasVariants := true
		if info, err := safeGetModelInfo(ctx); err == nil && info != nil && strings.TrimSpace(info.ID) != "" {
			hasVariants = info.Reasoning
			cfg := s.getConfig()
			if cfg != nil {
				var p *ProviderEntry
				if cfg.Providers != nil && cfg.Providers[info.Provider] != nil {
					p = cfg.Providers[info.Provider]
				} else if cfg.Provider != nil && cfg.Provider[info.Provider] != nil {
					p = cfg.Provider[info.Provider]
				}
				if p != nil {
					if m, ok := p.Models[info.ID]; ok {
						if len(m.Variants) > 0 {
							hasVariants = true
						} else if !m.Reasoning && (m.Capabilities == nil || m.Capabilities.Reasoning == nil || !*m.Capabilities.Reasoning) {
							// Upstream packages/core/src/variant.ts:13-22:
							// custom provider model with no explicit variants and no toggle/effort/budget controls has 0 variants.
							hasVariants = false
						}
					}
				}
			}
		}
		if !hasVariants {
			ctx.Notify("No variants available\nThe current model does not support any variants.", "info")
			return nil
		}
	}
	cur, err := safeGetThinkingLevel(ctx)
	if err != nil {
		cur = "off"
	}
	if target == "" {
		nextIdx := 0
		for i, lvl := range thinkingLevels {
			if lvl == strings.ToLower(cur) {
				nextIdx = (i + 1) % len(thinkingLevels)
				break
			}
		}
		target = thinkingLevels[nextIdx]
	} else {
		valid := false
		for _, lvl := range thinkingLevels {
			if lvl == target {
				valid = true
				break
			}
		}
		if !valid {
			ctx.Notify(fmt.Sprintf("Unknown thinking level %q. Valid levels: %s", target, strings.Join(thinkingLevels, ", ")), "warning")
			return nil
		}
	}
	ctx.SetThinkingLevel(target)
	s.safeSetStatus(ctx, "opencode:thinking", target)
	ctx.Notify(fmt.Sprintf("Thinking level set to %s", target), "info")
	return nil
}

// publishRevertStatus emits `opencode:revert=<json>` when redoStack is non-empty
// so the frontend stays in the session view and renders OpenCode's RevertMessage card
// (`<N> message(s) reverted` + `ctrl+x r or /redo to restore`, routes/session/index.tsx:2432-2513).
func (s *runtimeState) publishRevertStatus(ctx sdk.Context) {
	s.mu.RLock()
	count := len(s.redoStack)
	var files []map[string]any
	if count > 0 {
		seen := make(map[string]bool)
		cwd := s.cwd
		if cwd == "" {
			if c := ctx.Cwd(); c != "" {
				cwd = c
			} else if d, err := os.Getwd(); err == nil {
				cwd = d
			}
		}
		for _, frame := range s.redoStack {
			for absPath, snap := range frame.Files {
				if seen[absPath] {
					continue
				}
				seen[absPath] = true
				rel := absPath
				if cwd != "" {
					if r, err := filepath.Rel(cwd, absPath); err == nil && !strings.HasPrefix(r, "..") {
						rel = filepath.ToSlash(r)
					}
				}
				status := "modified"
				if !snap.Existed {
					status = "deleted"
				}
				files = append(files, map[string]any{
					"file":   rel,
					"status": status,
				})
			}
		}
	}
	s.mu.RUnlock()
	if count == 0 {
		s.safeSetStatus(ctx, "opencode:revert", "")
		return
	}
	payload := map[string]any{"count": count}
	if len(files) > 0 {
		payload["files"] = files
	}
	if b, err := json.Marshal(payload); err == nil {
		s.safeSetStatus(ctx, "opencode:revert", string(b))
	}
}

func (s *runtimeState) cmdUndo(ctx sdk.Context) error {
	return s.cmdUndoWithOptions(ctx, false)
}

// cmdUndoWithOptions implements /undo. With keepFiles true (the TUI's
// "Revert (keep files)" action) it rewinds the conversation branch without
// restoring file snapshots or recording redo file states.
func (s *runtimeState) cmdUndoWithOptions(ctx sdk.Context, keepFiles bool) error {
	// Flush any uncommitted snapshots from the current turn first.
	s.commitCurrentTurnSnapshots(ctx)

	branch, branchErr := safeGetBranch(ctx)
	var currentLeafID string
	var targetParentID string
	var restoredPrompt string
	if branchErr == nil && len(branch) > 0 {
		currentLeafID = branch[len(branch)-1].ID
		// Find the last user message in the branch and navigate to the entry right before it
		// (or to the user message itself if it is the root, which PiG's NavigateTree restores
		// into the editor and clears the turn).
		lastUserIdx := -1
		for i := len(branch) - 1; i >= 0; i-- {
			if branch[i].Type == "message" && branch[i].Role == "user" {
				lastUserIdx = i
				break
			}
		}
		if lastUserIdx >= 0 {
			restoredPrompt = strings.TrimSpace(branch[lastUserIdx].Content)
			if lastUserIdx > 0 {
				targetParentID = branch[lastUserIdx-1].ID
			} else {
				targetParentID = branch[lastUserIdx].ID
			}
		}
	}

	s.mu.Lock()
	var frame undoFrame
	hasFileFrame := len(s.undoStack) > 0
	if hasFileFrame {
		frame = s.undoStack[len(s.undoStack)-1]
		s.undoStack = s.undoStack[:len(s.undoStack)-1]
	}
	s.mu.Unlock()

	if !hasFileFrame && targetParentID == "" {
		ctx.Notify("Nothing to undo", "error")
		return nil
	}

	// Capture pre-undo file states for /redo before reverting files, strictly inside workspace.
	cwd := s.effectiveCwd(ctx)
	redoFiles := make(map[string]fileSnapshot, len(frame.Files))
	if !keepFiles {
		for absPath, snap := range frame.Files {
			if curSnap, err := captureWorkspaceFileSnapshot(cwd, absPath); err == nil {
				redoFiles[absPath] = curSnap
			}
			_ = applyFileSnapshotInWorkspace(cwd, snap)
		}
	}

	// Navigate conversation tree back to before the last user turn if possible.
	if targetParentID != "" {
		_, _ = ctx.NavigateTree(targetParentID, nil)
	}

	// Restore the reverted user message into the composer draft (matching OpenCode
	// packages/tui/src/routes/session/index.tsx:1269-1273).
	if restoredPrompt != "" {
		ctx.SetEditorText(restoredPrompt)
	}

	// Push redo frame so /redo can restore both files and tree leaf.
	redoLeaf := frame.LeafID
	if redoLeaf == "" {
		redoLeaf = currentLeafID
	}
	s.mu.Lock()
	s.redoStack = append(s.redoStack, undoFrame{
		Files:      redoFiles,
		LeafID:     redoLeaf,
		PromptText: restoredPrompt,
	})
	s.mu.Unlock()

	s.publishRevertStatus(ctx)
	return nil
}

func (s *runtimeState) cmdRedo(ctx sdk.Context) error {
	s.mu.Lock()
	if len(s.redoStack) == 0 {
		s.mu.Unlock()
		ctx.Notify("Nothing to redo.", "info")
		return nil
	}
	frame := s.redoStack[len(s.redoStack)-1]
	s.redoStack = s.redoStack[:len(s.redoStack)-1]
	s.mu.Unlock()
	cwd := s.effectiveCwd(ctx)
	undoFiles := make(map[string]fileSnapshot, len(frame.Files))
	for absPath, snap := range frame.Files {
		if curSnap, err := captureWorkspaceFileSnapshot(cwd, absPath); err == nil {
			undoFiles[absPath] = curSnap
		}
		_ = applyFileSnapshotInWorkspace(cwd, snap)
	}
	if frame.LeafID != "" {
		_, _ = ctx.NavigateTree(frame.LeafID, nil)
	}

	s.mu.Lock()
	s.undoStack = append(s.undoStack, undoFrame{
		Files:      undoFiles,
		LeafID:     frame.LeafID,
		PromptText: frame.PromptText,
	})
	s.mu.Unlock()

	s.publishRevertStatus(ctx)
	return nil
}

func (s *runtimeState) cmdCopy(ctx sdk.Context) error {
	branch, err := ctx.GetBranch()
	if err != nil {
		ctx.Notify(fmt.Sprintf("Failed to read session branch: %v", err), "warning")
		return nil
	}
	var lastText string
	for i := len(branch) - 1; i >= 0; i-- {
		if branch[i].Type == "message" && branch[i].Role == "assistant" && strings.TrimSpace(branch[i].Content) != "" {
			lastText = branch[i].Content
			break
		}
	}
	if lastText == "" {
		ctx.Notify("No assistant response to copy.", "info")
		return nil
	}
	if err := ctx.CopyToClipboard(lastText); err != nil {
		ctx.Notify(fmt.Sprintf("Failed to copy to clipboard: %v", err), "warning")
		return nil
	}
	ctx.Notify(fmt.Sprintf("Copied last assistant response (%d chars) to clipboard.", len(lastText)), "info")
	return nil
}

func (s *runtimeState) cmdExport(ctx sdk.Context, args string) error {
	cwd := s.effectiveCwd(ctx)
	quiet := false
	sanitize := false
	asJSON := false
	var pathParts []string
	for _, tok := range strings.Fields(args) {
		switch tok {
		case "--quiet":
			quiet = true
		case "--sanitize":
			sanitize = true
		case "--json":
			asJSON = true
		default:
			pathParts = append(pathParts, tok)
		}
	}
	outPath := strings.TrimSpace(strings.Join(pathParts, " "))
	if strings.HasSuffix(strings.ToLower(outPath), ".json") {
		asJSON = true
	}
	sessionName := ctx.SessionName()
	if sessionName == "" {
		sessionName = time.Now().Format("20060102-150405")
	}
	safeID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, sessionName)
	if outPath == "" {
		ext := "md"
		if asJSON {
			ext = "json"
		}
		outPath = filepath.Join(cwd, fmt.Sprintf("opencode-session-%s.%s", safeID, ext))
	} else {
		outPath = expandHomePath(outPath)
		if !filepath.IsAbs(outPath) && cwd != "" {
			outPath = filepath.Join(cwd, outPath)
		}
	}

	branch, err := safeGetBranch(ctx)
	if err != nil {
		ctx.Notify(fmt.Sprintf("Failed to read session transcript: %v", err), "warning")
		return nil
	}

	modified := s.getModifiedFiles()
	agent := s.getAgent()
	model := safeModelQualified(ctx)

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		ctx.Notify(fmt.Sprintf("Failed to create export directory: %v", err), "warning")
		return nil
	}
	var payload []byte
	if asJSON {
		payload = buildExportJSON(sessionName, cwd, agent, model, branch, modified, sanitize)
	} else {
		payload = buildExportMarkdown(sessionName, cwd, agent, model, branch, modified, sanitize)
	}
	if err := atomicWriteFile(outPath, payload, 0o600); err != nil {
		ctx.Notify(fmt.Sprintf("Failed to write export file %s: %v", outPath, err), "warning")
		return nil
	}
	_ = ctx.CopyToClipboard(outPath)
	if !quiet {
		ctx.Notify(fmt.Sprintf("Exported session transcript to %s", outPath), "info")
	}
	return nil
}

// sanitizeExportInputs redacts sensitive session fields (title, directory,
// modified file paths, message content, and tool call arguments) when sanitize is true.
func sanitizeExportInputs(sessionName, cwd string, branch []sdk.BranchEntry, modified []string, sanitize bool) (string, string, []sdk.BranchEntry, []string) {
	if !sanitize {
		return sessionName, cwd, branch, modified
	}
	title := "[redacted:session-title]"
	dir := "/[redacted:session-directory]"
	modOut := make([]string, len(modified))
	for i := range modified {
		modOut[i] = fmt.Sprintf("[redacted:file:%d]", i)
	}
	branchOut := make([]sdk.BranchEntry, len(branch))
	for i, entry := range branch {
		cp := entry
		if cp.Type == "message" {
			if strings.TrimSpace(cp.Content) != "" {
				cp.Content = fmt.Sprintf("[redacted:%s:%d]", cp.Role, i)
			}
			if len(cp.ToolCalls) > 0 {
				calls := make([]sdk.ToolCallInfo, len(cp.ToolCalls))
				for j, tc := range cp.ToolCalls {
					if tc.Args != "" {
						tc.Args = fmt.Sprintf("[redacted:tool-args:%d:%d]", i, j)
					}
					calls[j] = tc
				}
				cp.ToolCalls = calls
			}
		}
		branchOut[i] = cp
	}
	return title, dir, branchOut, modOut
}

// buildExportMarkdown formats a session transcript as Markdown, applying redaction
// when sanitize is true.
func buildExportMarkdown(sessionName, cwd, agent, model string, branch []sdk.BranchEntry, modified []string, sanitize bool) []byte {
	title, dir, branchOut, modOut := sanitizeExportInputs(sessionName, cwd, branch, modified, sanitize)
	var b strings.Builder
	fmt.Fprintf(&b, "# OpenCode Session Export\n\n")
	fmt.Fprintf(&b, "- **Session**: %s\n", title)
	fmt.Fprintf(&b, "- **Exported**: %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Agent**: %s\n", agent)
	if model != "" {
		fmt.Fprintf(&b, "- **Model**: %s\n", model)
	}
	fmt.Fprintf(&b, "- **Working Directory**: %s\n", dir)
	if len(modOut) > 0 {
		b.WriteString("\n## Modified Files\n\n")
		for _, f := range modOut {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
	}
	if len(branchOut) > 0 || len(modOut) > 0 {
		b.WriteString("\n## Summary\n\n```\n")
		b.WriteString(GenerateSessionSummary(branchOut, modOut))
		b.WriteString("\n```\n")
	}
	b.WriteString("\n## Transcript\n\n")
	for _, entry := range branchOut {
		if entry.Type != "message" {
			continue
		}
		switch entry.Role {
		case "user":
			fmt.Fprintf(&b, "### User\n\n%s\n\n", strings.TrimSpace(entry.Content))
		case "assistant":
			fmt.Fprintf(&b, "### Assistant\n\n")
			if strings.TrimSpace(entry.Content) != "" {
				fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(entry.Content))
			}
			if len(entry.ToolCalls) > 0 {
				for _, tc := range entry.ToolCalls {
					fmt.Fprintf(&b, "- Tool call: `%s`\n", tc.Name)
				}
				b.WriteString("\n")
			}
		case "toolResult":
			status := "ok"
			if entry.IsError {
				status = "error"
			}
			fmt.Fprintf(&b, "#### Tool Result (`%s`, %s)\n\n```\n%s\n```\n\n", entry.ToolName, status, truncateSingleLine(entry.Content, 400))
		}
	}
	return []byte(b.String())
}

// buildExportJSON formats a session transcript as JSON, optionally redacting sensitive
// content (title, directory, message text, tool arguments and outputs) matching upstream
// packages/core/src/session/transfer.ts:219-362 when sanitize is true.
func buildExportJSON(sessionName, cwd, agent, model string, branch []sdk.BranchEntry, modified []string, sanitize bool) []byte {
	title, dir, branchOut, modOut := sanitizeExportInputs(sessionName, cwd, branch, modified, sanitize)
	msgs := make([]map[string]any, 0, len(branchOut))
	for _, entry := range branchOut {
		if entry.Type != "message" {
			continue
		}
		m := map[string]any{
			"role":    entry.Role,
			"content": entry.Content,
		}
		if entry.ToolName != "" {
			m["toolName"] = entry.ToolName
		}
		if len(entry.ToolCalls) > 0 {
			calls := make([]map[string]any, 0, len(entry.ToolCalls))
			for _, tc := range entry.ToolCalls {
				calls = append(calls, map[string]any{"name": tc.Name, "args": tc.Args})
			}
			m["toolCalls"] = calls
		}
		msgs = append(msgs, m)
	}
	doc := map[string]any{
		"info": map[string]any{
			"title":     title,
			"exported":  time.Now().Format(time.RFC3339),
			"agent":     agent,
			"model":     model,
			"directory": dir,
		},
		"modified": modOut,
		"messages": msgs,
	}
	encoded, _ := json.MarshalIndent(doc, "", "  ")
	return append(encoded, '\n')
}

func (s *runtimeState) cmdDiff(ctx sdk.Context) error {
	cwd := s.effectiveCwd(ctx)
	gitCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if vcs := DetectVCSInfo(cwd); vcs != nil && vcs.Kind == "hg" {
		hgCmd := exec.CommandContext(gitCtx, "hg", "-R", vcs.Root, "diff")
		hgOut, hgErr := hgCmd.CombinedOutput()
		if hgErr != nil {
			ctx.Notify(fmt.Sprintf("hg diff failed: %v", hgErr), "warning")
			return nil
		}
		diffText := strings.TrimSpace(string(hgOut))
		if diffText == "" {
			ctx.Notify("No uncommitted changes.", "info")
			return nil
		}
		const maxDiffDisplay = 16 * 1024
		if len(diffText) > maxDiffDisplay {
			diffText = diffText[:maxDiffDisplay] + "\n... (diff truncated)"
		}
		ctx.Notify(diffText, "info")
		return nil
	}
	checkCmd := exec.CommandContext(gitCtx, "git", "--no-optional-locks", "rev-parse", "--is-inside-work-tree")
	checkCmd.Dir = cwd
	if checkOut, checkErr := checkCmd.CombinedOutput(); checkErr != nil || strings.TrimSpace(string(checkOut)) != "true" {
		ctx.Notify("Not a git or hg repository.", "info")
		return nil
	}
	statCmd := exec.CommandContext(gitCtx, "git", "--no-optional-locks", "diff", "--stat")
	statCmd.Dir = cwd
	statOut, statErr := statCmd.CombinedOutput()
	if statErr != nil {
		ctx.Notify(fmt.Sprintf("git diff failed: %v", statErr), "warning")
		return nil
	}
	diffCmd := exec.CommandContext(gitCtx, "git", "--no-optional-locks", "diff")
	diffCmd.Dir = cwd
	diffOut, _ := diffCmd.CombinedOutput()
	statText := strings.TrimSpace(string(statOut))
	diffText := strings.TrimSpace(string(diffOut))
	if statText == "" && diffText == "" {
		ctx.Notify("No uncommitted changes.", "info")
		return nil
	}
	combined := statText
	if diffText != "" {
		if combined != "" {
			combined += "\n\n"
		}
		const maxDiffDisplay = 16 * 1024
		if len(diffText) > maxDiffDisplay {
			diffText = diffText[:maxDiffDisplay] + "\n... (diff truncated)"
		}
		combined += diffText
	}
	ctx.Notify(combined, "info")
	return nil
}

func (s *runtimeState) cmdSkills(ctx sdk.Context) error {
	cfg := s.getConfig()
	if len(cfg.DiscoveredSkills) == 0 {
		ctx.Notify("No skills discovered.", "info")
		return nil
	}
	names := make([]string, 0, len(cfg.DiscoveredSkills))
	for k := range cfg.DiscoveredSkills {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("Discovered skills:\n")
	for _, name := range names {
		sk := cfg.DiscoveredSkills[name]
		if sk.Description != "" {
			fmt.Fprintf(&b, "  - %s: %s\n", sk.Name, sk.Description)
		} else {
			fmt.Fprintf(&b, "  - %s\n", sk.Name)
		}
	}
	ctx.Notify(strings.TrimRight(b.String(), "\n"), "info")
	return nil
}

func (s *runtimeState) cmdHelp(ctx sdk.Context) error {
	help := strings.Join([]string{
		"OpenCode v2.7.0 commands:",
		"  /agents [name]     Switch agent (build, plan, custom) [alias: /agent]",
		"  /btw <question>    Ask an ephemeral side question from current context (alias: /side)",
		"  /build             Switch to build mode",
		"  /cd <dir>          Change working directory and reload OpenCode config",
		"  /clear             Start a new session (alias for /new)",
		"  /compact           Compact session context",
		"  /connect [prov]    Inspect or configure provider auth [alias: /auth]",
		"  /copy              Copy last assistant response to clipboard",
		"  /debug             Show OpenCode diagnostics (cwd, tools, config, MCP, LSP)",
		"  /details           Toggle tool output expansion",
		"  /diff              Show git diff & --stat",
		"  /editor            Edit prompt in external $VISUAL / $EDITOR",
		"  /exit /quit /q     Exit OpenCode",
		"  /export [path]     Export session transcript to Markdown",
		"  /find <query>      Search messages in current session",
		"  /highlights        Show OpenCode v2.7.0 release highlights",
		"  /init              Generate AGENTS.md for this repository",
		"  /mcps              List registered & configured MCP servers",
		"  /models [spec]     List or switch models (--recent cycles previous)",
		"  /new               Start a new session",
		"  /open [path]       Show current project info or switch directory",
		"  /plan              Switch to plan mode (read-only)",
		"  /plugins           List configured plugins and fused components",
		"  /redo              Restore last undone turn's file edits & branch",
		"  /rename <title>    Rename the current session",
		"  /resume <id>       Jump to a saved session by ID or prefix",
		"  /review [ref]      Review recent changes",
		"  /sessions [id]     List or switch saved sessions",
		"  /skills            List discovered skills",
		"  /speed [tier]      Toggle or set model speed tier (standard|fast)",
		"  /stats             Show session statistics (turns, tools, tokens, cost)",
		"  /status            Show agent, model, config, skills, MCP, modified files",
		"  /themes [name]     Switch OpenCode theme (47 themes)",
		"  /thinking [level]  Cycle or set thinking level [alias: /variants]",
		"  /timeline          Browse conversation branch timeline and jump",
		"  /undo              Revert last turn's file edits & conversation branch",
		"  /usage             Show model context window utilization and pricing",
		"  /worktrees [cmd]   Manage git worktrees (list|create|remove)",
		"Shortcuts: Shift+Tab (cycle agent), Ctrl+T (cycle thinking), F2 (recent model), Ctrl+P (command palette), !<cmd> (shell)",
	}, "\n")
	ctx.Notify(help, "info")
	return nil
}

func (s *runtimeState) registerCustomCommands(ext *sdk.Extension, cfg *OpenCodeConfig) {
	if cfg == nil || len(cfg.CustomCommands) == 0 {
		return
	}
	names := make([]string, 0, len(cfg.CustomCommands))
	for k := range cfg.CustomCommands {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		cmdDef := cfg.CustomCommands[name]
		desc := cmdDef.Description
		if desc == "" {
			desc = fmt.Sprintf("Custom command from %s", cmdDef.SourcePath)
		}
		ext.Command(cmdDef.Name, desc, func(ctx sdk.Context, args string) error {
			rendered := expandCommandTemplate(cmdDef.Template, args)
			if cmdDef.Subagent || cmdDef.Subtask {
				agentName := cmdDef.Agent
				if agentName == "" {
					agentName = "general"
				}
				params := map[string]any{
					"agent":       agentName,
					"description": fmt.Sprintf("/%s", cmdDef.Name),
					"prompt":      rendered,
				}
				if cmdDef.Model != "" {
					params["model"] = cmdDef.Model
				}
				res, err := s.handleSubagent(ctx, params)
				if err != nil {
					safeNotify(ctx, fmt.Sprintf("/%s subagent failed: %v", cmdDef.Name, err), "warning")
					return nil
				}
				if tr, ok := res.(sdk.ToolResult); ok && strings.TrimSpace(tr.Content) != "" {
					if sendErr := ctx.SendMessage("opencode-command", tr.Content, true, sdk.SendMessageOptions{}); sendErr != nil {
						safeNotify(ctx, tr.Content, "info")
					}
				}
				return nil
			}
			if cmdDef.Agent != "" && s.isKnownAgent(cmdDef.Agent) {
				s.setAgent(ctx, cmdDef.Agent)
			}
			if cmdDef.Model != "" {
				ms := ParseModelSelectionString(cmdDef.Model)
				spec := ms.Model
				if ms.ProviderID != "" && ms.Model != "" {
					spec = ms.ProviderID + "/" + ms.Model
				}
				if spec != "" {
					_, _ = safeSetModelNamed(ctx, spec)
				}
				if ms.Variant != "" {
					ctx.SetThinkingLevel(ms.Variant)
				}
			}
			return ctx.SendUserMessage(rendered, "")
		})
	}
}

func expandCommandTemplate(tmpl, args string) string {
	out := strings.ReplaceAll(tmpl, "$ARGUMENTS", args)
	fields := strings.Fields(args)
	for i, f := range fields {
		out = strings.ReplaceAll(out, fmt.Sprintf("$%d", i+1), f)
	}
	return out
}

func captureCurrentFileSnapshot(absPath string) fileSnapshot {
	// Kept for internal tests; delegates to workspace-safe capture using parent dir when no root given.
	snap, err := captureWorkspaceFileSnapshot(filepath.Dir(absPath), absPath)
	if err == nil {
		return snap
	}
	return fileSnapshot{Path: absPath, Existed: false, Mode: 0o644}
}

func applyFileSnapshot(snap fileSnapshot) error {
	root := snap.WorkspaceRoot
	if root == "" {
		return fmt.Errorf("%w: missing workspace root", ErrSnapshotOutsideWorkspace)
	}
	return applyFileSnapshotInWorkspace(root, snap)
}

func extractMatchSnippet(text, query string, maxLen int) string {
	flat := strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " ")
	idx := strings.Index(strings.ToLower(flat), strings.ToLower(query))
	if idx < 0 {
		return truncateSingleLine(flat, maxLen)
	}
	start := idx - 30
	if start < 0 {
		start = 0
	}
	end := start + maxLen
	if end > len(flat) {
		end = len(flat)
	}
	snippet := flat[start:end]
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(flat) {
		snippet = snippet + "…"
	}
	return snippet
}

func safeGetBranch(ctx sdk.Context) ([]sdk.BranchEntry, error) {
	return ctx.GetBranch()
}

func safeGetThinkingLevel(ctx sdk.Context) (string, error) {
	return ctx.GetThinkingLevel()
}

func safeGetMcpServers(ctx sdk.Context) ([]sdk.RegisteredMcpServer, error) {
	return ctx.GetMcpServers()
}
