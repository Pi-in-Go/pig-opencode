package frontend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// maybeInterceptSlashCommandLocked checks whether the user pressed Enter on a slash command
// that should open a native OpenCode modal dialog instead of falling through to a plain toast
// or host selector. Returns handled=true and optional editor clear/send command.
func (s *session) maybeInterceptSlashCommandLocked(rawText string) (handled bool, sendCmd string) {
	trimmed := strings.TrimSpace(rawText)
	if !strings.HasPrefix(trimmed, "/") {
		return false, ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false, ""
	}
	cmd := strings.ToLower(fields[0])
	arg := ""
	if len(fields) > 1 {
		arg = strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
	}
	switch cmd {
	case "/help":
		s.helpOpen = true
		return true, ""
	case "/themes", "/theme":
		if arg == "" {
			s.OpenThemeListDialog(s.ensureDialogsLocked(), nil)
			return true, ""
		}
	case "/agents", "/agent":
		if arg == "" {
			s.openAgentDialogLocked()
			return true, ""
		}
	case "/debug":
		if arg == "" {
			s.openDebugDialogLocked()
			return true, ""
		}
	case "/status":
		if arg == "" {
			s.openStatusDialogLocked()
			return true, ""
		}
	case "/mcps", "/mcp":
		if arg == "" {
			s.openMCPDialogLocked()
			return true, ""
		}
	case "/export":
		if arg == "" {
			s.openExportOptionsDialogLocked()
			return true, ""
		}
	case "/rename":
		if arg == "" {
			s.openSessionRenameDialogLocked()
			return true, ""
		}
	case "/sessions", "/resume", "/continue":
		if arg == "" {
			s.openSessionsDialogLocked()
			return true, ""
		}
	case "/connect", "/auth", "/login":
		if arg == "" {
			s.openIntegrationsDialogLocked("")
			return true, ""
		}
	case "/plugins":
		if arg == "" {
			s.openPluginsDialogLocked()
			return true, ""
		}
	case "/models":
		if arg == "" && !s.hasConnectedModelLocked() {
			s.openFreeModelsDialogLocked()
			return true, ""
		}
	case "/stash":
		s.handleStashCommandLocked(arg)
		return true, ""
	case "/settings":
		if arg == "" {
			s.openSettingsDialogLocked()
			return true, ""
		}
	case "/skills":
		if arg == "" {
			s.openSkillsDialogLocked()
			return true, ""
		}
	case "/open", "/projects", "/project":
		if arg == "" {
			s.openOpenDialogLocked()
			return true, ""
		}
	}
	return false, ""
}

// maybeUpgradeHostSelectorLocked upgrades a PiG host fe.Selector (such as `/models`)
// into the corresponding native OpenCode DialogSelectState pushed onto s.dialogs so it
// renders with upstream sections, search-in-title, footer hints, and actions, while
// still dismissing/choosing the underlying host selector via fe.Action.
func (s *session) maybeUpgradeHostSelectorLocked(selID string, sel fe.Selector) bool {
	title := strings.ToLower(strings.TrimSpace(sel.Title))
	if title != "select model" {
		return false
	}
	dm := s.ensureDialogsLocked()
	if top := dm.Active(); top != nil && top.ID == "dialog-model:"+selID {
		return true
	}
	items, idByKey := parseModelItemsFromSelector(sel)
	curKey := s.currentModelKeyLocked(sel)
	connected := len(items) > 0
	st := buildModelDialogSelectState(items, curKey, connected, selID, idByKey)
	dm.Push(&DialogEntry{
		ID:     "dialog-model:" + selID,
		Kind:   DialogKindSelect,
		Size:   st.Cfg.Size,
		Select: st,
	})
	return true
}
func (s *session) effectiveCwdLocked() string {
	if footer, ok := s.findFooterLocked(); ok && strings.TrimSpace(footer.Cwd) != "" {
		return strings.TrimSpace(footer.Cwd)
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		return cwd
	}
	return ""
}

func (s *session) currentModelKeyLocked(sel fe.Selector) string {
	if footer, ok := s.findFooterLocked(); ok && strings.TrimSpace(footer.Model) != "" {
		m := strings.TrimSpace(footer.Model)
		for _, it := range sel.Items {
			if strings.EqualFold(it.Label, m) || strings.HasSuffix(strings.ToLower(it.Label), "/"+strings.ToLower(m)) {
				return it.Label
			}
		}
	}
	for _, it := range sel.Items {
		if it.ID == sel.Selected {
			return it.Label
		}
	}
	return sel.Selected
}

func parseModelItemsFromSelector(sel fe.Selector) ([]ModelDialogItem, map[string]string) {
	items := make([]ModelDialogItem, 0, len(sel.Items))
	idByKey := make(map[string]string, len(sel.Items))
	for _, it := range sel.Items {
		prov := ""
		modelID := it.Label
		if idx := strings.IndexByte(it.Label, '/'); idx > 0 {
			prov = it.Label[:idx]
			modelID = it.Label[idx+1:]
		}
		provName := humanizeProviderName(prov)
		key := ModelDialogKey(prov, modelID)
		if prov == "" {
			key = modelID
		}
		idByKey[key] = it.ID
		items = append(items, ModelDialogItem{
			ProviderID:   prov,
			ProviderName: provName,
			ModelID:      modelID,
			Name:         modelID,
			Detail:       it.Detail,
		})
	}
	return items, idByKey
}

func humanizeProviderName(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "github-copilot":
		return "GitHub Copilot"
	case "anthropic":
		return "Anthropic"
	case "openai":
		return "OpenAI"
	case "google":
		return "Google"
	case "opencode":
		return "OpenCode"
	case "openrouter":
		return "OpenRouter"
	case "xai":
		return "xAI"
	case "bedrock", "amazon-bedrock":
		return "Amazon Bedrock"
	case "vertex", "google-vertex":
		return "Google Vertex"
	case "":
		return "Models"
	default:
		return id
	}
}

func buildModelDialogSelectState(models []ModelDialogItem, currentKey string, connected bool, selID string, idByKey map[string]string) *DialogSelectState {
	favSet := make(map[string]bool)
	for _, m := range models {
		if m.Favorite {
			favSet[ModelDialogKey(m.ProviderID, m.ModelID)] = true
		}
	}
	var opts []DialogSelectOption
	for _, m := range models {
		if m.Deprecated || m.IsSpeed {
			continue
		}
		key := ModelDialogKey(m.ProviderID, m.ModelID)
		if m.ProviderID == "" {
			key = m.ModelID
		}
		cat := m.ProviderName
		if cat == "" {
			cat = m.ProviderID
		}
		itemID := idByKey[key]
		if itemID == "" {
			itemID = key
		}
		opts = append(opts, DialogSelectOption{
			Value:             key,
			Title:             m.Name,
			Category:          cat,
			SearchDescription: cat,
			SearchText:        m.ProviderID + " " + m.ModelID + " " + cat,
			Detail:            m.Detail,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{
					Handled: true,
					Close:   true,
					Act:     &fe.Action{Node: selID, Kind: fe.Choose, Item: itemID},
				}
			},
		})
	}
	var selState *DialogSelectState
	selState = NewDialogSelect(DialogSelectConfig{
		ID:                "dialog-model",
		Title:             "Select model",
		Size:              DialogSizeMedium,
		SearchInTitle:     true,
		TitlePlaceholder:  "Search models",
		Flat:              true,
		Current:           currentKey,
		PreserveSelection: true,
		SectionNavigation: true,
		Options:           opts,
		OnCancel: func(_ *dialogManager) DialogActionResult {
			return DialogActionResult{
				Handled: true,
				Close:   true,
				Act:     &fe.Action{Node: selID, Kind: fe.Dismiss},
			}
		},
		Actions: []DialogSelectAction{
			{
				Command:  "model.dialog.provider",
				Key:      "ctrl+a",
				MatchKey: "ctrl+a",
				Title:    "connect integration",
				Group:    "secondary",
				OnTrigger: func(_ *DialogSelectOption, _ *dialogManager) DialogActionResult {
					return DialogActionResult{
						Handled: true,
						Close:   true,
						Act:     &fe.Action{Node: selID, Kind: fe.Dismiss},
						SendCmd: "/connect",
					}
				},
			},
			{
				Command:    "model.dialog.favorite",
				Key:        "ctrl+f",
				MatchKey:   "ctrl+f",
				RequireSel: true,
				Group:      "primary",
				TitleFn: func(opt *DialogSelectOption) string {
					if opt != nil && favSet[opt.Value] {
						return "unfavorite"
					}
					return "favorite"
				},
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					if opt == nil || selState == nil {
						return DialogActionResult{Handled: true}
					}
					favSet[opt.Value] = !favSet[opt.Value]
					for i := range selState.Cfg.Options {
						if selState.Cfg.Options[i].Value == opt.Value {
							if favSet[opt.Value] {
								selState.Cfg.Options[i].Footer = "★"
								selState.Cfg.Options[i].SearchFooter = "★"
							} else {
								selState.Cfg.Options[i].Footer = ""
								selState.Cfg.Options[i].SearchFooter = ""
							}
						}
					}
					return DialogActionResult{Handled: true}
				},
			},
		},
	})
	return selState
}

func (s *session) buildIntegrationItemsFromSelectorLocked(sel fe.Selector) []IntegrationItem {
	connectedMap := make(map[string]int)
	for _, it := range sel.Items {
		fields := strings.Fields(it.Label)
		if len(fields) > 0 {
			connectedMap[strings.ToLower(fields[0])] = 1
		}
	}
	return buildDefaultIntegrations(connectedMap)
}

// serviceCatalogEntry is a provider entry from models.dev / opencode:services.
type serviceCatalogEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// loadModelsDevServicesLocked reads the models.dev provider directory from the
// extension-published `opencode:services=[...]` status first, then falls back to
// `$XDG_CACHE_HOME/opencode/models.json` (or `~/.cache/opencode/models.json`).
func (s *session) loadModelsDevServicesLocked() []serviceCatalogEntry {
	// 1. Extension status `opencode:services=[{"id":"...","name":"..."},...]`
	if footer, ok := s.findFooterLocked(); ok {
		for _, raw := range footer.ExtensionStatuses {
			line := strings.TrimSpace(stripANSI(raw))
			if strings.HasPrefix(strings.ToLower(line), "opencode:services=") {
				payload := strings.TrimSpace(line[len("opencode:services="):])
				var entries []serviceCatalogEntry
				if json.Unmarshal([]byte(payload), &entries) == nil && len(entries) > 0 {
					return entries
				}
			}
		}
	}
	// 2. Upstream models.dev cache file: $XDG_CACHE_HOME/opencode/models.json or ~/.cache/opencode/models.json
	cacheBase := ""
	if s.env.Getenv != nil {
		cacheBase = strings.TrimSpace(s.env.Getenv("XDG_CACHE_HOME"))
	}
	if cacheBase == "" {
		home := ""
		if s.env.Getenv != nil {
			home = strings.TrimSpace(s.env.Getenv("HOME"))
		}
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			cacheBase = filepath.Join(home, ".cache")
		}
	}
	if cacheBase != "" {
		raw, err := os.ReadFile(filepath.Join(cacheBase, "opencode", "models.json"))
		if err == nil && len(raw) > 0 {
			var doc map[string]struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &doc) == nil && len(doc) > 0 {
				out := make([]serviceCatalogEntry, 0, len(doc))
				for k, v := range doc {
					id := v.ID
					if id == "" {
						id = k
					}
					if id == "azure-cognitive-services" || id == "google-vertex-anthropic" {
						continue
					}
					name := strings.TrimSpace(v.Name)
					if name == "" {
						name = id
					}
					out = append(out, serviceCatalogEntry{ID: id, Name: name})
				}
				sort.Slice(out, func(i, j int) bool {
					return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
				})
				return out
			}
		}
	}
	return nil
}

func buildDefaultIntegrations(connected map[string]int, extraServices ...serviceCatalogEntry) []IntegrationItem {
	popular := []struct {
		id   string
		name string
		prio int
	}{
		{"opencode", "OpenCode", 1},
		{"openai", "OpenAI", 2},
		{"anthropic", "Anthropic", 3},
		{"claude-agent", "Claude Agent", 4},
		{"github-copilot", "GitHub Copilot", 5},
		{"google", "Google", 6},
	}
	var services []struct {
		id   string
		name string
	}
	if len(extraServices) > 0 {
		services = make([]struct {
			id   string
			name string
		}, 0, len(extraServices))
		for _, e := range extraServices {
			services = append(services, struct {
				id   string
				name string
			}{id: e.ID, name: e.Name})
		}
	} else {
		services = []struct {
			id   string
			name string
		}{
			{"302ai", "302.AI"},
			{"50x", "50X"},
			{"abacus", "Abacus"},
			{"abliteratedllm", "AbliteratedLLM"},
			{"abliteration-ai", "abliteration.ai"},
			{"amazon-bedrock", "Amazon Bedrock"},
			{"azure", "Azure OpenAI"},
			{"cerebras", "Cerebras"},
			{"deepseek", "DeepSeek"},
			{"fireworks", "Fireworks AI"},
			{"google-vertex", "Google Vertex"},
			{"groq", "Groq"},
			{"mistral", "Mistral"},
			{"ollama", "Ollama"},
			{"togetherai", "Together AI"},
		}
	}
	seen := make(map[string]bool)
	var items []IntegrationItem
	for _, p := range popular {
		seen[p.id] = true
		isConn := connected[p.id] > 0
		var accs []IntegrationAccount
		if isConn {
			accs = []IntegrationAccount{{ID: p.id + "-default", Label: p.name + " (default)", Active: true}}
		}
		items = append(items, IntegrationItem{
			ID:        p.id,
			Name:      p.name,
			Priority:  p.prio,
			Connected: isConn,
			Accounts:  accs,
			Methods: []IntegrationMethod{
				{ID: "oauth", Label: "Sign in with browser", Kind: "oauth", Description: "Authenticate via OAuth"},
				{ID: "api_key", Label: "API key", Kind: "api_key", Description: "Enter an API key"},
			},
		})
	}
	for _, sv := range services {
		if seen[sv.id] {
			continue
		}
		seen[sv.id] = true
		isConn := connected[sv.id] > 0
		var accs []IntegrationAccount
		if isConn {
			accs = []IntegrationAccount{{ID: sv.id + "-default", Label: sv.name + " (default)", Active: true}}
		}
		items = append(items, IntegrationItem{
			ID:        sv.id,
			Name:      sv.name,
			Priority:  50,
			Connected: isConn,
			Accounts:  accs,
			Methods: []IntegrationMethod{
				{ID: "api_key", Label: "API key", Kind: "api_key", Description: "Enter an API key"},
			},
		})
	}
	for id := range connected {
		if seen[id] {
			continue
		}
		seen[id] = true
		name := humanizeProviderName(id)
		items = append(items, IntegrationItem{
			ID:        id,
			Name:      name,
			Priority:  20,
			Connected: true,
			Accounts:  []IntegrationAccount{{ID: id + "-default", Label: name + " (default)", Active: true}},
			Methods: []IntegrationMethod{
				{ID: "api_key", Label: "API key", Kind: "api_key", Description: "Enter an API key"},
			},
		})
	}
	return items
}

func buildIntegrationDialogSelectState(integrations []IntegrationItem, dm *dialogManager, selID string) *DialogSelectState {
	tmp := newDialogManager()
	st := OpenIntegrationDialog(tmp, integrations, "", nil, nil, nil)
	if st != nil {
		st.Cfg.ID = selID
		st.Cfg.Title = "Connect an integration"
		st.Cfg.SearchInTitle = false
		st.Cfg.Placeholder = "Search"
	}
	return st
}

func parseSessionItemsFromSelector(sel fe.Selector) []SessionDialogItem {
	items := make([]SessionDialogItem, 0, len(sel.Items))
	for _, it := range sel.Items {
		items = append(items, SessionDialogItem{
			ID:        it.ID,
			Title:     it.Label,
			UpdatedAt: time.Now(),
		})
	}
	return items
}

func buildSessionListDialogSelectState(sessions []SessionDialogItem, currentID, projectName string, allProjects bool, selID string) *DialogSelectState {
	tmp := newDialogManager()
	st := OpenSessionListDialog(tmp, sessions, currentID, projectName, allProjects, nil, nil, nil, nil)
	if st != nil {
		st.Cfg.ID = selID
	}
	return st
}

// openMCPDialogLocked discovers configured MCP servers from opencode.json / status and opens DialogMcp.
func (s *session) openMCPDialogLocked() {
	dm := s.ensureDialogsLocked()
	servers := s.discoverMCPServersLocked()
	OpenMCPDialog(
		dm,
		servers,
		func(name string) DialogActionResult {
			return DialogActionResult{
				Handled: true,
				Toast: &ToastItem{
					Title:   "MCP server",
					Message: "Toggled " + name,
					Variant: ToastInfo,
				},
				SendCmd: "/mcps",
			}
		},
		nil,
	)
}

func (s *session) discoverMCPServersLocked() []MCPServerItem {
	byName := make(map[string]MCPServerItem)
	// 1. Read opencode.json / .opencode/opencode.json from cwd and ~/.config/opencode/opencode.json
	var paths []string
	if cwd := s.effectiveCwdLocked(); cwd != "" {
		paths = append(paths,
			filepath.Join(cwd, "opencode.json"),
			filepath.Join(cwd, ".opencode", "opencode.json"),
		)
	}
	home := ""
	if s.env.Getenv != nil {
		home = strings.TrimSpace(s.env.Getenv("HOME"))
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" {
		xdg := ""
		if s.env.Getenv != nil {
			xdg = strings.TrimSpace(s.env.Getenv("XDG_CONFIG_HOME"))
		}
		if xdg != "" {
			paths = append(paths, filepath.Join(xdg, "opencode", "opencode.json"))
		} else {
			paths = append(paths, filepath.Join(home, ".config", "opencode", "opencode.json"))
		}
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc struct {
			MCP map[string]struct {
				Enabled *bool `json:"enabled"`
			} `json:"mcp"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for name, cfg := range doc.MCP {
			status := "connected"
			if cfg.Enabled != nil && !*cfg.Enabled {
				status = "disabled"
			}
			byName[name] = MCPServerItem{Name: name, Status: status}
		}
	}
	// 2. Also inspect opencode:mcp status line if it lists JSON server names.
	st := s.parseStatusesLocked()
	if strings.HasPrefix(strings.TrimSpace(st.mcp), "[") {
		var names []string
		if json.Unmarshal([]byte(st.mcp), &names) == nil {
			for _, n := range names {
				if _, ok := byName[n]; !ok {
					byName[n] = MCPServerItem{Name: n, Status: "connected"}
				}
			}
		}
	}
	// 3. Apply live failed MCP server errors captured from host startup attention toasts.
	for name, errMsg := range s.mcpFailed {
		byName[name] = MCPServerItem{Name: name, Status: "failed", Error: errMsg}
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]MCPServerItem, 0, len(names))
	for _, n := range names {
		out = append(out, byName[n])
	}
	return out
}

// openSessionsDialogLocked discovers local PiG + upstream OpenCode sessions and opens DialogSessionList.
func (s *session) openSessionsDialogLocked() {
	dm := s.ensureDialogsLocked()
	cwd := s.effectiveCwdLocked()
	proj := filepath.Base(cwd)
	sessions := s.discoverLocalSessionsLocked(cwd, proj)
	// Upstream dialog-session-list.tsx:44: allProjects defaults to config.tabs?.scope !== "cwd" (true when unset).
	OpenSessionListDialog(
		dm,
		sessions,
		"",
		proj,
		true,
		func(sessionID string) DialogActionResult {
			return DialogActionResult{Handled: true, Close: true, SendCmd: "/resume " + sessionID}
		},
		func(sessionID, newTitle string) DialogActionResult {
			return DialogActionResult{
				Handled: true,
				Close:   true,
				SendCmd: "/rename " + newTitle,
				Toast: &ToastItem{
					Message: fmt.Sprintf("Renamed session to %q", newTitle),
					Variant: ToastSuccess,
				},
			}
		},
		func(sessionID string) DialogActionResult {
			return DialogActionResult{
				Handled: true,
				Toast: &ToastItem{
					Message: "Deleted session " + sessionID,
					Variant: ToastInfo,
				},
			}
		},
		nil,
	)
}

func (s *session) discoverLocalSessionsLocked(cwd, projectName string) []SessionDialogItem {
	getenv := os.Getenv
	if s.env.Getenv != nil {
		getenv = s.env.Getenv
	}
	home := strings.TrimSpace(getenv("HOME"))
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	agentDir := strings.TrimSpace(getenv("PIG_CODING_AGENT_DIR"))
	if agentDir == "" {
		agentDir = strings.TrimSpace(getenv("PI_CODING_AGENT_DIR"))
	}
	if agentDir == "" && home != "" {
		agentDir = filepath.Join(home, ".pig", "agent")
	}
	var dirs []string
	if agentDir != "" {
		dirs = append(dirs, filepath.Join(agentDir, "sessions"))
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "opencode", "sessions"))
	}
	type candidate struct {
		id   string
		path string
		mt   time.Time
	}
	var cands []candidate
	seen := make(map[string]bool)
	for _, root := range dirs {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
				return nil
			}
			id := strings.TrimSuffix(d.Name(), ".jsonl")
			if seen[id] {
				return nil
			}
			seen[id] = true
			info, _ := d.Info()
			var mt time.Time
			if info != nil {
				mt = info.ModTime()
			}
			cands = append(cands, candidate{id: id, path: p, mt: mt})
			return nil
		})
	}
	sort.Slice(cands, func(i, j int) bool {
		return cands[i].mt.After(cands[j].mt)
	})
	// Cap metadata reads to the 100 newest sessions so opening /sessions is always instant.
	if len(cands) > 100 {
		cands = cands[:100]
	}
	out := make([]SessionDialogItem, 0, len(cands))
	for _, c := range cands {
		title, sessCwd := readSessionHeaderMeta(c.path, c.id)
		sessProj := projectName
		if sessCwd != "" {
			sessProj = filepath.Base(sessCwd)
		}
		out = append(out, SessionDialogItem{
			ID:        c.id,
			Title:     title,
			Project:   sessProj,
			Directory: sessCwd,
			UpdatedAt: c.mt,
		})
	}
	// Also read upstream OpenCode SQLite session store read-only (`~/.local/share/opencode/opencode.db`)
	// so `/sessions` lists the same sessions as upstream (session_v2 table).
	if home != "" {
		xdgData := strings.TrimSpace(getenv("XDG_DATA_HOME"))
		dbPath := filepath.Join(home, ".local", "share", "opencode", "opencode.db")
		if xdgData != "" {
			dbPath = filepath.Join(xdgData, "opencode", "opencode.db")
		}
		out = append(out, readUpstreamSQLiteSessions(dbPath, seen)...)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

func readSessionHeaderMeta(path, fallbackID string) (title, cwd string) {
	f, err := os.Open(path)
	if err != nil {
		return fallbackID, ""
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	if n <= 0 {
		return fallbackID, ""
	}
	lines := strings.Split(string(buf[:n]), "\n")
	title = fallbackID
	for i, line := range lines {
		if i > 12 {
			break
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) != nil {
			continue
		}
		if c, ok := obj["cwd"].(string); ok && c != "" && cwd == "" {
			cwd = c
		}
		if t, ok := obj["name"].(string); ok && strings.TrimSpace(t) != "" {
			title = strings.TrimSpace(t)
		}
		if t, ok := obj["title"].(string); ok && strings.TrimSpace(t) != "" {
			title = strings.TrimSpace(t)
		}
	}
	return title, cwd
}

// openSessionRenameDialogLocked opens DialogPrompt for renaming the current session.
func (s *session) openSessionRenameDialogLocked() {
	dm := s.ensureDialogsLocked()
	curTitle := ""
	if footer, ok := s.findFooterLocked(); ok && strings.TrimSpace(footer.SessionName) != "" {
		curTitle = strings.TrimSpace(footer.SessionName)
	}
	dm.Push(&DialogEntry{
		ID:   "dialog-session-rename",
		Kind: DialogKindPrompt,
		Size: DialogSizeMedium,
		Prompt: &DialogPromptState{
			Title:       "Rename session",
			Placeholder: "Session title",
			Value:       curTitle,
			Validate: func(v string) string {
				if strings.TrimSpace(v) == "" {
					return "Title cannot be empty"
				}
				return ""
			},
			OnSubmit: func(v string, _ *dialogManager) DialogActionResult {
				trimmed := strings.TrimSpace(v)
				return DialogActionResult{
					Handled: true,
					Close:   true,
					SendCmd: "/rename " + trimmed,
					Toast: &ToastItem{
						Message: fmt.Sprintf("Renamed session to %q", trimmed),
						Variant: ToastSuccess,
					},
				}
			},
		},
	})
}

// openExportOptionsDialogLocked opens DialogExportOptions and chains into DialogExportResult
// on confirm (or copies to clipboard with a toast on `c`).
func (s *session) openExportOptionsDialogLocked() {
	dm := s.ensureDialogsLocked()
	cwd := s.effectiveCwdLocked()
	sessName := "session"
	if footer, ok := s.findFooterLocked(); ok && strings.TrimSpace(footer.SessionName) != "" {
		sessName = strings.TrimSpace(footer.SessionName)
	}
	OpenExportOptionsDialog(dm, func(st *DialogExportOptionsState, copyOnly bool, dm *dialogManager) DialogActionResult {
		if copyOnly {
			return DialogActionResult{
				Handled: true,
				Close:   true,
				SendCmd: "/copy",
				Toast: &ToastItem{
					Message: "Copied transcript to clipboard",
					Variant: ToastSuccess,
				},
			}
		}
		ext := "md"
		if st.Format == "json" {
			ext = "json"
		}
		dir := cwd
		if st.Location == "temp" || dir == "" {
			dir = os.TempDir()
		}
		safeID := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, sessName)
		outPath := filepath.Join(dir, fmt.Sprintf("opencode-session-%s.%s", safeID, ext))
		dm.Replace(&DialogEntry{
			ID:   "dialog-export-result",
			Kind: DialogKindExportResult,
			Size: DialogSizeMedium,
			ExportResult: &DialogExportResultState{
				Path: outPath,
			},
		})
		return DialogActionResult{
			Handled: true,
			SendCmd: "/export --quiet " + outPath,
		}
	})
}

// openIntegrationsDialogLocked opens DialogIntegration with Popular/Services categories,
// multi-account management, rename/delete, and dynamic form engine.
func (s *session) openIntegrationsDialogLocked(autoIntegrationID string) {
	dm := s.ensureDialogsLocked()
	connected := make(map[string]int)
	if footer, ok := s.findFooterLocked(); ok && strings.TrimSpace(footer.Model) != "" {
		if idx := strings.IndexByte(footer.Model, '/'); idx > 0 {
			connected[strings.ToLower(footer.Model[:idx])] = 1
		}
	}
	catalog := s.loadModelsDevServicesLocked()
	integrations := buildDefaultIntegrations(connected, catalog...)
	st := OpenIntegrationDialog(
		dm,
		integrations,
		autoIntegrationID,
		func(integrationID, methodID string, answers map[string]string) DialogActionResult {
			return DialogActionResult{
				Handled: true,
				Close:   true,
				SendCmd: "/login " + integrationID,
				Toast: &ToastItem{
					Title:   "Connected " + humanizeProviderName(integrationID),
					Message: "Authenticated via " + methodID,
					Variant: ToastSuccess,
				},
			}
		},
		nil,
		func(integrationID, accountID string) DialogActionResult {
			s.showConfirmDialogLocked(
				"Disconnect "+humanizeProviderName(integrationID)+"?",
				"Remove saved credentials for "+accountID+".",
				"Disconnect",
				func(_ *dialogManager) DialogActionResult {
					return DialogActionResult{
						Handled: true,
						Close:   true,
						SendCmd: "/logout " + integrationID,
						Toast: &ToastItem{
							Message: "Disconnected " + humanizeProviderName(integrationID),
							Variant: ToastInfo,
						},
					}
				},
			)
			return DialogActionResult{Handled: true}
		},
	)
	if st != nil && autoIntegrationID == "" {
		st.Cfg.Title = "Connect an integration"
		st.Cfg.SearchInTitle = false
		st.Cfg.Placeholder = "Search"
	}
}

// handleStashCommandLocked handles `/stash`, `/stash pop`, `/stash list`, and palette stash actions.
func (s *session) handleStashCommandLocked(arg string) {
	sub := strings.ToLower(strings.TrimSpace(arg))
	ps := s.ensurePromptLocked()
	dm := s.ensureDialogsLocked()
	switch sub {
	case "pop":
		entry, ok := ps.PopStash()
		if !ok {
			dm.PushToast(ToastItem{
				Message: "No stashed prompts",
				Variant: ToastInfo,
			})
			return
		}
		if ed, hasEd := s.findEditorLocked(); hasEd && s.env.Edit != nil {
			text := entry.Text
			if entry.Mode == "shell" && !strings.HasPrefix(text, "!") {
				text = "!" + text
			}
			edLen := utf16Len(ed.Text)
			s.env.Edit(fe.Edit{From: 0, To: edLen, Text: text, Cursor: utf16Len(text), Len: edLen})
		}
		dm.PushToast(ToastItem{
			Message: "Restored stashed prompt",
			Variant: ToastInfo,
		})
	case "list":
		s.openStashDialogLocked()
	default:
		// Push current editor text onto stash (or open list if editor is empty).
		if ed, hasEd := s.findEditorLocked(); hasEd && strings.TrimSpace(ed.Text) != "" && !strings.HasPrefix(strings.TrimSpace(ed.Text), "/stash") {
			mode := "normal"
			text := ed.Text
			if strings.HasPrefix(text, "!") {
				mode = "shell"
				text = text[1:]
			}
			ps.PushStash(text, mode)
			if s.env.Edit != nil {
				edLen := utf16Len(ed.Text)
				s.env.Edit(fe.Edit{From: 0, To: edLen, Text: "", Cursor: 0, Len: edLen})
			}
			dm.PushToast(ToastItem{
				Message: "Prompt stashed",
				Variant: ToastInfo,
			})
			return
		}
		s.openStashDialogLocked()
	}
}

// openStashDialogLocked opens DialogStash with restore-into-editor and two-step Ctrl+D delete.
func (s *session) openStashDialogLocked() {
	dm := s.ensureDialogsLocked()
	ps := s.ensurePromptLocked()
	OpenStashDialog(dm, ps, func(entry StashEntry) DialogActionResult {
		text := entry.Text
		if entry.Mode == "shell" && !strings.HasPrefix(text, "!") {
			text = "!" + text
		}
		var edit *fe.Edit
		if ed, hasEd := s.findEditorLocked(); hasEd {
			edLen := utf16Len(ed.Text)
			edit = &fe.Edit{From: 0, To: edLen, Text: text, Cursor: utf16Len(text), Len: edLen}
		}
		return DialogActionResult{
			Handled: true,
			Close:   true,
			Edit:    edit,
		}
	})
}

// showAlertDialogLocked pushes a DialogAlert modal onto s.dialogs.
func (s *session) showAlertDialogLocked(title, message string) {
	dm := s.ensureDialogsLocked()
	dm.Push(&DialogEntry{
		ID:   "dialog-alert",
		Kind: DialogKindAlert,
		Size: DialogSizeMedium,
		Alert: &DialogAlertState{
			Title:   title,
			Message: message,
			OKLabel: "ok",
		},
	})
}

// showConfirmDialogLocked pushes a DialogConfirm modal onto s.dialogs.
func (s *session) showConfirmDialogLocked(title, message, confirmLabel string, onConfirm func(dm *dialogManager) DialogActionResult) {
	dm := s.ensureDialogsLocked()
	dm.Push(&DialogEntry{
		ID:   "dialog-confirm",
		Kind: DialogKindConfirm,
		Size: DialogSizeMedium,
		Confirm: &DialogConfirmState{
			Title:        title,
			Message:      message,
			CancelLabel:  "Cancel",
			ConfirmLabel: confirmLabel,
			Active:       1,
			OnConfirm:    onConfirm,
		},
	})
}

// enqueueHostToastLocked mirrors non-noise fe.Toast nodes into the floating top-right toast queue
// so upstream's floating toast card (toast.tsx) appears on status/error/warning notifications.
func (s *session) enqueueHostToastLocked(toast fe.Toast) {
	text := strings.TrimSpace(toast.Text)
	if text == "" || s.isPiGStartupNoiseToast(toast) {
		return
	}
	if isComp, _, _ := isCompactionToast(toast); isComp {
		return
	}
	variant := ToastInfo
	switch toast.Level {
	case fe.ToastWarning:
		variant = ToastWarning
	case fe.ToastError:
		variant = ToastError
	}
	// Split first line as title if multi-line and short, otherwise use Message directly.
	title := ""
	msg := text
	if idx := strings.IndexByte(text, '\n'); idx > 0 && idx <= 44 {
		title = strings.TrimSpace(text[:idx])
		msg = strings.TrimSpace(text[idx+1:])
	}
	s.ensureDialogsLocked().PushToast(ToastItem{
		Title:    title,
		Message:  msg,
		Variant:  variant,
		Duration: 5 * time.Second,
	})
}

// openAgentDialogLocked opens upstream DialogAgent ("Select agent") with search-in-title,
// current agent marker, and descriptions.
func (s *session) openAgentDialogLocked() {
	dm := s.ensureDialogsLocked()
	cur := strings.ToLower(strings.TrimSpace(s.parseStatusesLocked().agent))
	if cur == "" {
		cur = "build"
	}
	opts := []DialogSelectOption{
		{
			Value:       "build",
			Title:       "build",
			Description: "The default agent. Executes tools based on configured permissions.",
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/build"}
			},
		},
		{
			Value:       "plan",
			Title:       "plan",
			Description: "Read-only agent for exploring the codebase and planning work before implementation.",
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/plan"}
			},
		},
	}
	dm.PushSelect(DialogSelectConfig{
		ID:               "dialog-agent",
		Title:            "Select agent",
		Size:             DialogSizeMedium,
		SearchInTitle:    true,
		TitlePlaceholder: "Search agents",
		Current:          cur,
		Options:          opts,
	})
}

// openDebugDialogLocked opens upstream DialogDebug ("Debug") with Version, Date, Terminal,
// Session, and Model rows.
func (s *session) openDebugDialogLocked() {
	dm := s.ensureDialogsLocked()
	footer, hasFooter := s.findFooterLocked()
	model := "none"
	sessName := "none"
	if hasFooter {
		if strings.TrimSpace(footer.Model) != "" {
			model = strings.TrimSpace(footer.Model)
		}
		if strings.TrimSpace(footer.SessionName) != "" {
			sessName = strings.TrimSpace(footer.SessionName)
		}
	}
	term := ""
	if s.env.Getenv != nil {
		term = s.env.Getenv("TERM_PROGRAM")
		if term == "" {
			term = s.env.Getenv("TERM")
		}
	}
	if term == "" {
		term = "unknown"
	}
	lines := []string{
		fmt.Sprintf("%-10s %s", "Version", "pig-opencode v0.2.0 (v2.4.4)"),
		fmt.Sprintf("%-10s %s", "Date", time.Now().UTC().Format(time.RFC3339)),
		fmt.Sprintf("%-10s %s", "Terminal", term),
		fmt.Sprintf("%-10s %s", "Session", sessName),
		fmt.Sprintf("%-10s %s", "Model", model),
	}
	dm.Push(&DialogEntry{
		ID:   "dialog-debug",
		Kind: DialogKindAlert,
		Size: DialogSizeLarge,
		Alert: &DialogAlertState{
			Title:   "Debug",
			Message: strings.Join(lines, "\n"),
			OKLabel: "ok",
		},
	})
}

// openStatusDialogLocked opens upstream DialogStatus ("Status") showing MCP server count
// and color-coded status bullets.
func (s *session) openStatusDialogLocked() {
	dm := s.ensureDialogsLocked()
	servers := s.discoverMCPServersLocked()
	noun := "servers"
	if len(servers) == 1 {
		noun = "server"
	}
	var lines []string
	if len(servers) == 0 {
		lines = append(lines, "No MCP servers")
	} else {
		lines = append(lines, fmt.Sprintf("%d MCP %s", len(servers), noun))
		for _, srv := range servers {
			desc := srv.Status
			switch srv.Status {
			case "connected":
				desc = "Connected"
			case "failed":
				if srv.Error != "" {
					desc = srv.Error
				} else {
					desc = "Failed"
				}
			case "needs_auth":
				if srv.Error != "" {
					desc = "Needs authentication: " + srv.Error
				} else {
					desc = "Needs authentication"
				}
			case "disabled":
				desc = "Disabled in configuration"
			}
			lines = append(lines, fmt.Sprintf("• %s %s", srv.Name, desc))
		}
	}
	dm.Push(&DialogEntry{
		ID:   "dialog-status",
		Kind: DialogKindAlert,
		Size: DialogSizeMedium,
		Alert: &DialogAlertState{
			Title:   "Status",
			Message: strings.Join(lines, "\n"),
			OKLabel: "__none__",
		},
	})
}

// hasConnectedModelLocked reports whether PiG currently has a connected provider/model.
// When no provider credentials are configured, footer.Model is empty or "unknown".
func (s *session) hasConnectedModelLocked() bool {
	footer, ok := s.findFooterLocked()
	if !ok {
		return false
	}
	m := strings.TrimSpace(footer.Model)
	return m != "" && !strings.EqualFold(m, "unknown")
}

// freeModelsCatalog lists upstream OpenCode's default free models shown in DialogFreeModels
// when no provider is connected (packages/tui/src/component/dialog-model-free.tsx).
var freeModelsCatalog = []struct {
	ID     string
	Name   string
	Detail string
}{
	{ID: "opencode/big-pickle", Name: "Big Pickle", Detail: "Text · 200K"},
	{ID: "opencode/deepseek-v4.1-flash-free", Name: "DeepSeek V4.1 Flash Free", Detail: "Text · 128K · Reasoning"},
	{ID: "opencode/subq-savant-1.4-free", Name: "SubQ Savant 1.4 Free", Detail: "Text · 128K"},
	{ID: "opencode/tinsel-alpha-free", Name: "Tinsel Alpha Free", Detail: "Text · 128K"},
	{ID: "opencode/seaglass-alpha-free", Name: "Seaglass Alpha Free", Detail: "Text · 128K"},
	{ID: "opencode/tidepool-alpha-free", Name: "Tidepool Alpha Free", Detail: "Text · 128K"},
	{ID: "opencode/hy4-flash-free", Name: "Hy4 flash Free", Detail: "Text · 128K"},
	{ID: "opencode/iceman-free", Name: "Iceman Free", Detail: "Text · 128K"},
	{ID: "opencode/flint-40b-free", Name: "Flint 40B Free", Detail: "Text · 128K"},
	{ID: "opencode/nemotron-3.5-super-vl-free", Name: "Nemotron 3.5 Super VL Free", Detail: "Text, Image · 128K"},
	{ID: "opencode/mimo-v2.6-flash-free", Name: "MiMo-V2.6-Flash Free", Detail: "Text · 128K"},
	{ID: "opencode/nemotron-3.5-lightning-free", Name: "Nemotron 3.5 Lightning Free", Detail: "Text · 128K"},
}

// openFreeModelsDialogLocked opens upstream DialogFreeModels when no provider is connected.
// Matches packages/tui/src/component/dialog-model-free.tsx:
//
//	title="Free models", description="Connect a provider for access to more models",
//	placeholder="Search", Detail footer ("Text · 200K"), actions ctrl+a connect provider & ctrl+f favorite.
func (s *session) openFreeModelsDialogLocked() {
	dm := s.ensureDialogsLocked()
	favSet := make(map[string]bool)
	opts := make([]DialogSelectOption, 0, len(freeModelsCatalog))
	for _, m := range freeModelsCatalog {
		mCopy := m
		opts = append(opts, DialogSelectOption{
			Value:  mCopy.ID,
			Title:  mCopy.Name,
			Detail: mCopy.Detail,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{
					Handled: true,
					Close:   true,
					SendCmd: "/connect",
				}
			},
		})
	}
	var selState *DialogSelectState
	selState = NewDialogSelect(DialogSelectConfig{
		ID:                "dialog-model-free",
		Title:             "Free models",
		Description:       "Connect a provider for access to more models",
		Placeholder:       "Search",
		Size:              DialogSizeMedium,
		SearchInTitle:     false,
		Flat:              true,
		Current:           freeModelsCatalog[0].ID,
		PreserveSelection: true,
		Options:           opts,
		Actions: []DialogSelectAction{
			{
				Command:  "model.dialog.provider",
				Key:      "ctrl+a",
				MatchKey: "ctrl+a",
				Title:    "connect provider",
				Group:    "secondary",
				OnTrigger: func(_ *DialogSelectOption, _ *dialogManager) DialogActionResult {
					s.openIntegrationsDialogLocked("")
					return DialogActionResult{Handled: true}
				},
			},
			{
				Command:    "model.dialog.favorite",
				Key:        "ctrl+f",
				MatchKey:   "ctrl+f",
				RequireSel: true,
				Group:      "primary",
				TitleFn: func(opt *DialogSelectOption) string {
					if opt != nil && favSet[opt.Value] {
						return "unfavorite"
					}
					return "favorite"
				},
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					if opt == nil || selState == nil {
						return DialogActionResult{Handled: true}
					}
					favSet[opt.Value] = !favSet[opt.Value]
					for i := range selState.Cfg.Options {
						if selState.Cfg.Options[i].Value == opt.Value {
							if favSet[opt.Value] {
								selState.Cfg.Options[i].Footer = "*"
							} else {
								selState.Cfg.Options[i].Footer = ""
							}
						}
					}
					return DialogActionResult{Handled: true}
				},
			},
		},
	})
	dm.Push(&DialogEntry{
		ID:     "dialog-model-free",
		Kind:   DialogKindSelect,
		Size:   DialogSizeMedium,
		Select: selState,
	})
}

// openPluginsDialogLocked opens upstream PluginsDialog ("Plugins") showing failed and discovered
// plugins, matching packages/tui/src/feature-plugins/system/plugins.tsx.
func (s *session) openPluginsDialogLocked() {
	dm := s.ensureDialogsLocked()
	st := s.parseStatusesLocked()
	opts := make([]DialogSelectOption, 0, len(st.pluginsFailedPaths)+1)
	for _, p := range st.pluginsFailedPaths {
		pCopy := p
		dispPath := abbreviateHomePath(pCopy)
		opts = append(opts, DialogSelectOption{
			Value:       pCopy,
			Title:       dispPath,
			Category:    "Server",
			Gutter:      "x",
			GutterColor: s.theme.Error,
			Footer:      "failed, local",
			FooterColor: s.theme.Error,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				s.showAlertDialogLocked("Server plugin error", "Source: "+dispPath+"\nStatus: failed\nRuntime: server\nError: Script plugin requires JS/TS runtime; not loadable in Go piglet")
				return DialogActionResult{Handled: true}
			},
		})
	}
	dm.PushSelect(DialogSelectConfig{
		ID:           "dialog-plugins",
		Title:        "Plugins",
		Placeholder:  "Search",
		Size:         DialogSizeLarge,
		EmptyMessage: "No user plugins installed",
		Options:      opts,
		FooterHints: []DialogFooterHint{
			{Title: "view error", Label: "enter", Group: "primary"},
			{Title: "show internal", Label: "ctrl+a", Group: "secondary"},
		},
	})
}

// captureMCPAttentionToastLocked parses PiG's startup "MCP servers need attention:" toast
// into s.mcpFailed so home footer, DialogStatus, and DialogMcp reflect real failed servers
// and emit an upstream-style floating MCP error toast.
func (s *session) captureMCPAttentionToastLocked(toast fe.Toast) {
	text := strings.TrimSpace(toast.Text)
	if text == "" && len(toast.Lines) > 0 {
		text = strings.TrimSpace(stripANSI(strings.Join(toast.Lines, "\n")))
	}
	if !strings.HasPrefix(text, "MCP servers need attention:") {
		return
	}
	if s.mcpFailed == nil {
		s.mcpFailed = make(map[string]string)
	}
	for _, rawLine := range strings.Split(text, "\n")[1:] {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "Run /mcp") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		name := strings.TrimSpace(line[:colon])
		rest := strings.TrimSpace(line[colon+1:])
		rest = strings.TrimPrefix(rest, "failed:")
		rest = strings.TrimSpace(rest)
		if name == "" {
			continue
		}
		s.mcpFailed[name] = rest
		s.ensureDialogsLocked().PushToast(ToastItem{
			Title:       "MCP server failed: " + name,
			Message:     "Run /mcps to view details.",
			Variant:     ToastError,
			Duration:    5 * time.Second,
			ActionLabel: "Open MCP servers",
			ActionCmd:   "/mcps",
		})
		s.scheduleToastTimerLocked()
	}
}

// scheduleToastTimerLocked arms a one-shot timer for the current toast's expiry so
// the screen repaints automatically once the toast auto-dismisses (upstream toast.tsx:150).
func (s *session) scheduleToastTimerLocked() {
	if s.toastTimer != nil {
		s.toastTimer.Stop()
		s.toastTimer = nil
	}
	if s.dialogs == nil || s.closed {
		return
	}
	item, _ := s.dialogs.toasts.Current(time.Now())
	if item == nil || item.Hovered || item.ExpiresAt.IsZero() {
		return
	}
	delay := time.Until(item.ExpiresAt)
	if delay < 20*time.Millisecond {
		delay = 20 * time.Millisecond
	}
	s.toastTimer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || s.suspended {
			return
		}
		if s.dialogs != nil {
			s.dialogs.toasts.Prune(time.Now())
		}
		_ = s.paintLocked()
		s.scheduleToastTimerLocked()
	})
}

// openSettingsDialogLocked opens upstream DialogConfig ("Search settings") matching
// packages/tui/src/component/dialog-config.tsx.
func (s *session) openSettingsDialogLocked() {
	dm := s.ensureDialogsLocked()
	modeLabel := "system"
	if s.theme.Mode == ThemeModeLight {
		modeLabel = "light"
	}
	sidebarLabel := "auto"
	if s.sidebarHidden {
		sidebarLabel = "hide"
	}
	scrollbarLabel := "off"
	if s.showScrollbar {
		scrollbarLabel = "on"
	}
	verbLabel := "low"
	if s.verbosity != "" {
		verbLabel = string(s.verbosity)
	}
	diffLabel := "auto"
	if s.diffViewMode != "" {
		diffLabel = s.diffViewMode
	}
	themeName := s.theme.Name
	if themeName == "" {
		themeName = "opencode"
	}
	opts := []DialogSelectOption{
		{Value: "theme.name", Title: "Theme", Category: "Appearance", Choice: &DialogSelectChoiceSpec{Value: themeName, Open: true}, FooterOverhang: 2, Detail: "Color theme used across the interface", OnSelect: func(dm *dialogManager) DialogActionResult {
			s.OpenThemeListDialog(dm, nil)
			return DialogActionResult{Handled: true}
		}},
		{Value: "theme.mode", Title: "Color mode", Category: "Appearance", Choice: &DialogSelectChoiceSpec{Value: modeLabel}, FooterOverhang: 2, Detail: "Dark or light variant, or follow the system", OnSelect: func(_ *dialogManager) DialogActionResult {
			nextMode := ThemeModeLight
			if s.theme.Mode == ThemeModeLight {
				nextMode = ThemeModeDark
			}
			if pal, ok := LookupThemeMode(s.theme.Name, nextMode); ok {
				s.theme = pal
			}
			return DialogActionResult{Handled: true, Close: true}
		}},
		{Value: "animations", Title: "Animations", Category: "Appearance", Choice: &DialogSelectChoiceSpec{Value: "off"}, FooterOverhang: 2, Detail: "Whether spinners and transitions animate"},
		{Value: "session.sidebar", Title: "Sidebar", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: sidebarLabel}, FooterOverhang: 2, Detail: "Whether the sidebar shows when there is room", OnSelect: func(_ *dialogManager) DialogActionResult {
			s.sidebarHidden = !s.sidebarHidden
			return DialogActionResult{Handled: true, Close: true}
		}},
		{Value: "session.scrollbar", Title: "Scrollbar", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: scrollbarLabel}, FooterOverhang: 2, Detail: "Whether a scrollbar is shown next to the chat", OnSelect: func(_ *dialogManager) DialogActionResult {
			s.showScrollbar = !s.showScrollbar
			return DialogActionResult{Handled: true, Close: true}
		}},
		{Value: "session.submit_scroll", Title: "Scroll on send", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "jump to latest"}, FooterOverhang: 2, Detail: "Whether sending a prompt jumps to the latest message"},
		{Value: "session.thinking", Title: "Thinking", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "hide"}, FooterOverhang: 2, Detail: "Whether model thinking is shown in the chat", OnSelect: func(_ *dialogManager) DialogActionResult {
			return DialogActionResult{Handled: true, Close: true, SendCmd: "/thinking"}
		}},
		{Value: "session.markdown", Title: "Markdown", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "rendered"}, FooterOverhang: 2, Detail: "Whether chat markdown is rendered or shown as source"},
		{Value: "session.grouping", Title: "Tool grouping", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "auto"}, FooterOverhang: 2, Detail: "Whether consecutive reads and searches are grouped"},
		{Value: "session.verbosity", Title: "Verbosity", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: verbLabel}, FooterOverhang: 2, Detail: "How much tool activity is shown in the chat", OnSelect: func(_ *dialogManager) DialogActionResult {
			s.verbosity = nextVerbosity(s.verbosity)
			s.detailsExpanded = s.verbosity == verbosityHigh
			return DialogActionResult{Handled: true, Close: true}
		}},
		{Value: "session.image_preview", Title: "Transcript images", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "off"}, FooterOverhang: 2, Detail: "Whether images are shown in the chat"},
		{Value: "session.tps", Title: "TPS", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "on"}, FooterOverhang: 2, Detail: "Whether tokens per second are shown for responses"},
		{Value: "session.new_location", Title: "New session location", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "launch directory"}, FooterOverhang: 2, Detail: "Directory new sessions start in"},
		{Value: "session.permissions", Title: "Permissions", Category: "Session", Choice: &DialogSelectChoiceSpec{Value: "prompt"}, FooterOverhang: 2, Detail: "Whether permission requests ask you or auto accept"},
		{Value: "tabs.mode", Title: "Mode", Category: "Tabs", Choice: &DialogSelectChoiceSpec{Value: "auto"}, FooterOverhang: 2, Detail: "Whether sessions open in tabs"},
		{Value: "tabs.scope", Title: "Scope", Category: "Tabs", Choice: &DialogSelectChoiceSpec{Value: "current directory"}, FooterOverhang: 2, Detail: "Whether tabs are per directory or shared everywhere"},
		{Value: "tabs.layout", Title: "Layout", Category: "Tabs", Choice: &DialogSelectChoiceSpec{Value: "horizontal"}, FooterOverhang: 2, Detail: "Whether tabs run along the top or down the side"},
		{Value: "tabs.indicators", Title: "Indicators", Category: "Tabs", Choice: &DialogSelectChoiceSpec{Value: "status icons"}, FooterOverhang: 2, Detail: "Whether tabs show status icons or always numbers"},
		{Value: "diffs.view", Title: "Layout", Category: "Diffs", Choice: &DialogSelectChoiceSpec{Value: diffLabel}, FooterOverhang: 2, Detail: "Whether diffs are side by side or in one column", OnSelect: func(_ *dialogManager) DialogActionResult {
			switch s.diffViewMode {
			case "", "auto":
				s.diffViewMode = "split"
			case "split":
				s.diffViewMode = "unified"
			default:
				s.diffViewMode = "auto"
			}
			return DialogActionResult{Handled: true, Close: true}
		}},
		{Value: "diffs.wrap", Title: "Wrapping", Category: "Diffs", Choice: &DialogSelectChoiceSpec{Value: "word"}, FooterOverhang: 2, Detail: "Whether long lines in diffs wrap"},
		{Value: "diffs.tree", Title: "File tree", Category: "Diffs", Choice: &DialogSelectChoiceSpec{Value: "on"}, FooterOverhang: 2, Detail: "Whether a file tree is shown next to diffs", OnSelect: func(_ *dialogManager) DialogActionResult {
			aux := s.auxLocked()
			aux.diffTreeOpen = !aux.diffTreeOpen
			return DialogActionResult{Handled: true, Close: true}
		}},
		{Value: "terminal.title", Title: "Window title", Category: "Terminal", Choice: &DialogSelectChoiceSpec{Value: "on"}, FooterOverhang: 2, Detail: "Whether the window title shows the current session"},
		{Value: "terminal.copy", Title: "Copy behavior", Category: "Terminal", Choice: &DialogSelectChoiceSpec{Value: "select"}, FooterOverhang: 2, Detail: "Whether selecting text copies it"},
		{Value: "debug.devtools", Title: "Developer tools", Category: "Debug", Choice: &DialogSelectChoiceSpec{Value: "off"}, FooterOverhang: 2, Detail: "Whether the developer tools bar is shown"},
	}
	dm.PushSelect(DialogSelectConfig{
		ID:                "dialog-config",
		Title:             "Settings",
		Size:              DialogSizeMedium,
		SearchInTitle:     true,
		TitlePlaceholder:  "Search settings",
		PreserveSelection: true,
		FilterThreshold:   0.7,
		Options:           opts,
	})
}

// openSkillsDialogLocked opens upstream DialogSkill ("Skills") matching
// packages/tui/src/component/dialog-skill.tsx.
func (s *session) openSkillsDialogLocked() {
	dm := s.ensureDialogsLocked()
	skills := s.discoverSkillsLocked()
	maxW := 0
	for _, sk := range skills {
		if len(sk.name) > maxW {
			maxW = len(sk.name)
		}
	}
	opts := make([]DialogSelectOption, 0, len(skills))
	for _, sk := range skills {
		skCopy := sk
		title := skCopy.name
		if len(title) < maxW {
			title += strings.Repeat(" ", maxW-len(title))
		}
		opts = append(opts, DialogSelectOption{
			Value:       skCopy.id,
			Title:       title,
			Description: skCopy.description,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/skill:" + skCopy.id}
			},
		})
	}
	dm.PushSelect(DialogSelectConfig{
		ID:           "dialog-skill",
		Title:        "Skills",
		Placeholder:  "Search",
		Size:         DialogSizeLarge,
		EmptyMessage: "No skills available",
		Options:      opts,
	})
}

type discoveredSkill struct {
	id          string
	name        string
	description string
}

func (s *session) discoverSkillsLocked() []discoveredSkill {
	seen := make(map[string]bool)
	var out []discoveredSkill
	// Built-in skills matching upstream packages/core/src/skill.ts + plugin-browser/src/skill.ts
	builtins := []discoveredSkill{
		{id: "opencode", name: "OpenCode", description: "Use this skill for any question about OpenCode itself, how it works, or how to configure it."},
		{id: "report", name: "Report", description: "Use when the user wants to report an opencode issue or bug."},
		{id: "browser", name: "Browser", description: "Use the in-app browser: open and read pages, click and fill forms, take screenshots, check console and network logs, and profile performance and memory. Load it before your first browser tool call."},
	}
	for _, b := range builtins {
		seen[strings.ToLower(b.id)] = true
		out = append(out, b)
	}
	var roots []string
	if cwd := s.effectiveCwdLocked(); cwd != "" {
		roots = append(roots,
			filepath.Join(cwd, ".opencode", "skills"),
			filepath.Join(cwd, ".agents", "skills"),
			filepath.Join(cwd, ".claude", "skills"),
		)
	}
	home := ""
	if s.env.Getenv != nil {
		home = strings.TrimSpace(s.env.Getenv("HOME"))
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" {
		roots = append(roots,
			filepath.Join(home, ".config", "opencode", "skills"),
			filepath.Join(home, ".agents", "skills"),
			filepath.Join(home, ".claude", "skills"),
			filepath.Join(home, ".pig", "agent", "skills"),
		)
	}
	var userSkills []discoveredSkill
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			skillFile := filepath.Join(root, ent.Name(), "SKILL.md")
			raw, err := os.ReadFile(skillFile)
			if err != nil {
				continue
			}
			name, desc := parseSkillFrontmatter(string(raw), ent.Name())
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			userSkills = append(userSkills, discoveredSkill{id: ent.Name(), name: name, description: desc})
		}
	}
	// Upstream lists skills in locale/hyphen-aware order where `aws-cdk-blocks` sorts before `aws-cdk`.
	sort.Slice(userSkills, func(i, j int) bool {
		ai := strings.ToLower(strings.ReplaceAll(userSkills[i].name, "-", ""))
		aj := strings.ToLower(strings.ReplaceAll(userSkills[j].name, "-", ""))
		if ai != aj {
			return ai < aj
		}
		return strings.ToLower(userSkills[i].name) < strings.ToLower(userSkills[j].name)
	})
	return append(out, userSkills...)
}

func parseSkillFrontmatter(raw, fallbackName string) (name, desc string) {
	name = fallbackName
	if !strings.HasPrefix(raw, "---") {
		return name, ""
	}
	end := strings.Index(raw[3:], "\n---")
	if end < 0 {
		return name, ""
	}
	fm := raw[3 : 3+end]
	lines := strings.Split(fm, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "name:") {
			v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "name:")), `"'`)
			if v != "" {
				name = v
			}
		} else if strings.HasPrefix(trimmed, "description:") {
			v := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
			if v == ">" || v == ">-" || v == "|" || v == "|-" {
				var parts []string
				for i+1 < len(lines) {
					next := lines[i+1]
					if len(next) > 0 && (next[0] == ' ' || next[0] == '\t') {
						parts = append(parts, strings.TrimSpace(next))
						i++
						continue
					}
					break
				}
				desc = strings.Join(parts, " ")
			} else {
				desc = strings.Trim(v, `"'`)
			}
		}
	}
	return name, desc
}

// openOpenDialogLocked opens upstream DialogOpen ("Open") combining recent sessions and
// current project/worktrees (packages/tui/src/component/dialog-open.tsx).
func (s *session) openOpenDialogLocked() {
	dm := s.ensureDialogsLocked()
	cwd := s.effectiveCwdLocked()
	proj := filepath.Base(cwd)
	sessions := s.discoverLocalSessionsLocked(cwd, proj)
	var opts []DialogSelectOption
	limit := min(len(sessions), 8)
	for i := range limit {
		sess := sessions[i]
		idCopy := sess.ID
		title := sess.Title
		if strings.TrimSpace(title) == "" {
			title = "Untitled session"
		}
		opts = append(opts, DialogSelectOption{
			Value:    "session:" + sess.ID,
			Title:    title,
			Category: "Recent sessions",
			Footer:   sess.Project,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/resume " + idCopy}
			},
		})
	}
	if cwd != "" {
		opts = append(opts, DialogSelectOption{
			Value:       "project:" + cwd,
			Title:       proj,
			Category:    "Projects",
			Description: abbreviateHomePath(cwd),
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/cd " + cwd}
			},
		})
	}
	dm.PushSelect(DialogSelectConfig{
		ID:               "dialog-open",
		Title:            "Open",
		Size:             DialogSizeLarge,
		SearchInTitle:    true,
		TitlePlaceholder: "Search sessions and projects",
		EmptyMessage:     "No sessions or projects found",
		Options:          opts,
	})
}

// readUpstreamSQLiteSessions queries upstream OpenCode's opencode.db read-only via sqlite3
// for top-level non-archived sessions (session_v2) ordered by time_updated DESC.
func readUpstreamSQLiteSessions(dbPath string, seen map[string]bool) []SessionDialogItem {
	if dbPath == "" {
		return nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	query := `SELECT id, COALESCE(title,''), COALESCE(directory,''), time_updated FROM session_v2 WHERE parent_id IS NULL AND time_archived IS NULL ORDER BY time_updated DESC LIMIT 50;`
	cmd := exec.CommandContext(ctx, "sqlite3", "-readonly", "-separator", "\t", dbPath, query)
	raw, err := cmd.Output()
	if err != nil {
		return nil
	}
	var out []SessionDialogItem
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 4 {
			continue
		}
		id := strings.TrimSpace(parts[0])
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		title := strings.TrimSpace(parts[1])
		dir := strings.TrimSpace(parts[2])
		ms, _ := strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
		mt := time.UnixMilli(ms)
		proj := ""
		if dir != "" {
			proj = filepath.Base(dir)
		}
		out = append(out, SessionDialogItem{
			ID:        id,
			Title:     title,
			Project:   proj,
			Directory: dir,
			UpdatedAt: mt,
		})
	}
	return out
}
