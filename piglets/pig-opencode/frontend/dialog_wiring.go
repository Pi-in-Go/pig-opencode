package frontend

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	case "/sessions", "/resume":
		if arg == "" {
			s.openSessionsDialogLocked()
			return true, ""
		}
	case "/connect", "/auth", "/login":
		if arg == "" {
			s.openIntegrationsDialogLocked("")
			return true, ""
		}
	case "/stash":
		s.handleStashCommandLocked(arg)
		return true, ""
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
				Title:    "connect provider",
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
	OpenSessionListDialog(
		dm,
		sessions,
		"",
		proj,
		false,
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
	home := ""
	if s.env.Getenv != nil {
		home = strings.TrimSpace(s.env.Getenv("HOME"))
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".pig", "agent", "sessions"),
			filepath.Join(home, ".local", "share", "opencode", "sessions"),
		)
	}
	var out []SessionDialogItem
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
			title, sessCwd := readSessionHeaderMeta(p, id)
			sessProj := projectName
			if sessCwd != "" {
				sessProj = filepath.Base(sessCwd)
			}
			out = append(out, SessionDialogItem{
				ID:        id,
				Title:     title,
				Project:   sessProj,
				Directory: sessCwd,
				UpdatedAt: mt,
			})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

func readSessionHeaderMeta(path, fallbackID string) (title, cwd string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fallbackID, ""
	}
	lines := strings.Split(string(raw), "\n")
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
			Description: "Default agent with full tool access",
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/build"}
			},
		},
		{
			Value:       "plan",
			Title:       "plan",
			Description: "Read-only planning and analysis agent",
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
	opts := make([]DialogSelectOption, 0, len(servers))
	for _, srv := range servers {
		color := s.theme.TextMuted
		switch srv.Status {
		case "connected":
			color = s.theme.Success
		case "failed":
			color = s.theme.Error
		case "needs_auth":
			color = s.theme.Warning
		}
		opts = append(opts, DialogSelectOption{
			Value:       srv.Name,
			Title:       srv.Name,
			Gutter:      "●",
			GutterColor: color,
			Footer:      srv.Status,
			FooterColor: color,
			Detail:      srv.Error,
		})
	}
	dm.PushSelect(DialogSelectConfig{
		ID:           "dialog-status",
		Title:        "Status",
		Description:  fmt.Sprintf("%d MCP Servers", len(servers)),
		Size:         DialogSizeMedium,
		RenderFilter: new(false),
		EmptyMessage: "No MCP servers configured",
		Options:      opts,
	})
}
