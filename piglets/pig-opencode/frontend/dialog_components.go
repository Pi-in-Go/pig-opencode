package frontend

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// ModelDialogItem represents a model entry for DialogModel.
type ModelDialogItem struct {
	ProviderID   string
	ProviderName string
	ModelID      string
	Name         string
	ReleaseDate  string
	Free         bool
	Deprecated   bool
	IsSpeed      bool
	Favorite     bool
	Recent       bool
	Detail       string
}

// ModelDialogKey returns the canonical preference key "providerID/modelID".
func ModelDialogKey(providerID, modelID string) string {
	return providerID + "/" + modelID
}

// OpenModelDialog pushes upstream DialogModel onto dm with Favorites / Recent / Provider / Free
// sections, favorite toggle (`ctrl+f`), connect-integration action (`ctrl+a`), and fuzzy search.
func OpenModelDialog(
	dm *dialogManager,
	models []ModelDialogItem,
	currentKey string,
	connected bool,
	onToggleFavorite func(providerID, modelID string) bool,
	onSelect func(providerID, modelID string) DialogActionResult,
	onConnect func(dm *dialogManager) DialogActionResult,
) *DialogSelectState {
	// Snapshot favorites at open so toggling does not reorder until reopened (upstream behavior).
	favSet := make(map[string]bool)
	for _, m := range models {
		if m.Favorite {
			favSet[ModelDialogKey(m.ProviderID, m.ModelID)] = true
		}
	}

	buildOptions := func() []DialogSelectOption {
		var filtered []ModelDialogItem
		for _, m := range models {
			if m.Deprecated || m.IsSpeed {
				continue
			}
			filtered = append(filtered, m)
		}
		sort.SliceStable(filtered, func(i, j int) bool {
			if filtered[i].ReleaseDate != filtered[j].ReleaseDate {
				return filtered[i].ReleaseDate > filtered[j].ReleaseDate
			}
			return strings.ToLower(filtered[i].Name) < strings.ToLower(filtered[j].Name)
		})

		makeOpt := func(m ModelDialogItem, category string) DialogSelectOption {
			key := ModelDialogKey(m.ProviderID, m.ModelID)
			isFav := favSet[key]
			footer := ""
			if isFav {
				footer = "★"
			} else if !connected && m.Free {
				footer = "Free"
			}
			prov := m.ProviderName
			if prov == "" {
				prov = m.ProviderID
			}
			mCopy := m
			return DialogSelectOption{
				Value:             key,
				Title:             m.Name,
				Description:       "",
				Category:          category,
				Footer:            footer,
				SearchDescription: prov,
				SearchFooter:      footer,
				SearchText:        m.ProviderID + " " + m.ModelID + " " + prov,
				Detail:            m.Detail,
				OnSelect: func(dm *dialogManager) DialogActionResult {
					if onSelect != nil {
						return onSelect(mCopy.ProviderID, mCopy.ModelID)
					}
					return DialogActionResult{Handled: true, Close: true, SendCmd: "/model " + key}
				},
			}
		}

		if !connected {
			// Unconnected: flat list with favorites prioritized.
			var favs, rest []DialogSelectOption
			for _, m := range filtered {
				opt := makeOpt(m, "")
				if favSet[ModelDialogKey(m.ProviderID, m.ModelID)] {
					favs = append(favs, opt)
				} else {
					rest = append(rest, opt)
				}
			}
			return append(favs, rest...)
		}

		var favOpts, recentOpts, providerOpts, freeOpts []DialogSelectOption
		inFavOrRecent := make(map[string]bool)
		for _, m := range filtered {
			key := ModelDialogKey(m.ProviderID, m.ModelID)
			if favSet[key] {
				opt := makeOpt(m, "Favorites")
				opt.Description = m.ProviderName
				favOpts = append(favOpts, opt)
				inFavOrRecent[key] = true
			}
		}
		for _, m := range filtered {
			key := ModelDialogKey(m.ProviderID, m.ModelID)
			if m.Recent && !inFavOrRecent[key] {
				opt := makeOpt(m, "Recent")
				opt.Description = m.ProviderName
				recentOpts = append(recentOpts, opt)
				inFavOrRecent[key] = true
			}
		}
		for _, m := range filtered {
			key := ModelDialogKey(m.ProviderID, m.ModelID)
			if inFavOrRecent[key] {
				continue
			}
			if m.ProviderID == "opencode" && m.Free {
				freeOpts = append(freeOpts, makeOpt(m, "Free"))
			} else {
				cat := m.ProviderName
				if cat == "" {
					cat = m.ProviderID
				}
				providerOpts = append(providerOpts, makeOpt(m, cat))
			}
		}
		out := make([]DialogSelectOption, 0, len(favOpts)+len(recentOpts)+len(providerOpts)+len(freeOpts))
		out = append(out, favOpts...)
		out = append(out, recentOpts...)
		out = append(out, providerOpts...)
		out = append(out, freeOpts...)
		return out
	}

	connectTitle := "connect integration"
	if !connected {
		connectTitle = "view all integrations"
	}

	var selState *DialogSelectState
	cfg := DialogSelectConfig{
		ID:                "dialog-model",
		Title:             "Select model",
		Size:              DialogSizeMedium,
		SearchInTitle:     true,
		TitlePlaceholder:  "Search models",
		Flat:              true,
		Current:           currentKey,
		PreserveSelection: true,
		SectionNavigation: true,
		Options:           buildOptions(),
		Actions: []DialogSelectAction{
			{
				Command:  "model.dialog.provider",
				Key:      "ctrl+a",
				MatchKey: "ctrl+a",
				Title:    connectTitle,
				Group:    "secondary",
				OnTrigger: func(_ *DialogSelectOption, dm *dialogManager) DialogActionResult {
					if onConnect != nil {
						return onConnect(dm)
					}
					return DialogActionResult{Handled: true, Close: true, SendCmd: "/connect"}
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
					if opt == nil {
						return DialogActionResult{Handled: true}
					}
					parts := strings.SplitN(opt.Value, "/", 2)
					if len(parts) == 2 {
						newState := !favSet[opt.Value]
						if onToggleFavorite != nil {
							newState = onToggleFavorite(parts[0], parts[1])
						}
						if newState {
							favSet[opt.Value] = true
						} else {
							delete(favSet, opt.Value)
						}
						// Update footer markers in-place without reordering until dialog reopens.
						if selState != nil {
							for i := range selState.Cfg.Options {
								if selState.Cfg.Options[i].Value == opt.Value {
									if newState {
										selState.Cfg.Options[i].Footer = "★"
										selState.Cfg.Options[i].SearchFooter = "★"
									} else {
										selState.Cfg.Options[i].Footer = ""
										selState.Cfg.Options[i].SearchFooter = ""
									}
								}
							}
						}
					}
					return DialogActionResult{Handled: true}
				},
			},
		},
	}
	selState = dm.PushSelect(cfg)
	return selState
}

// SessionDialogItem represents a session row for DialogSessionList.
type SessionDialogItem struct {
	ID        string
	Title     string
	Project   string
	Directory string
	UpdatedAt time.Time
	Pinned    bool
	Running   bool
	Attention string // "permission" | "question" | ""
	Archived  bool
	ParentID  string
}

// OpenSessionListDialog pushes upstream DialogSessionList (large modal, Pinned / Today / Date
// grouping, Ctrl+A current-dir vs all-projects toggle, pin/unpin, rename prompt, two-step delete).
func OpenSessionListDialog(
	dm *dialogManager,
	sessions []SessionDialogItem,
	currentID string,
	projectName string,
	allProjectsInitial bool,
	onOpen func(sessionID string) DialogActionResult,
	onRename func(sessionID, newTitle string) DialogActionResult,
	onDelete func(sessionID string) DialogActionResult,
	onTogglePin func(sessionID string) bool,
) *DialogSelectState {
	allProjects := allProjectsInitial
	toDeleteID := ""
	pinnedSet := make(map[string]bool)
	for _, s := range sessions {
		if s.Pinned {
			pinnedSet[s.ID] = true
		}
	}

	var selState *DialogSelectState
	rebuild := func() []DialogSelectOption {
		today := time.Now().Format("Mon Jan 02 2006")
		var pinnedOpts, restOpts []DialogSelectOption
		for _, sess := range sessions {
			if sess.Archived || sess.ParentID != "" {
				continue
			}
			if !allProjects && projectName != "" && sess.Project != "" && sess.Project != projectName {
				continue
			}
			deleting := toDeleteID == sess.ID
			title := sess.Title
			if strings.TrimSpace(title) == "" {
				title = "Untitled session"
			}
			if deleting {
				title = "Press ctrl+d again to confirm"
			}
			gutter := ""
			gutterColor := ""
			if sess.Attention == "permission" {
				gutter = "!"
				gutterColor = "#f5a742"
			} else if sess.Attention == "question" {
				gutter = "?"
				gutterColor = "#f5a742"
			} else if sess.Running {
				gutter = "⠋"
			}
			cat := sess.UpdatedAt.Format("Mon Jan 02 2006")
			if cat == today || sess.UpdatedAt.IsZero() {
				cat = "Today"
			}
			if pinnedSet[sess.ID] {
				cat = "Pinned"
			}
			idCopy := sess.ID
			opt := DialogSelectOption{
				Value:       sess.ID,
				Title:       title,
				Category:    cat,
				Gutter:      gutter,
				GutterColor: gutterColor,
				OnSelect: func(_ *dialogManager) DialogActionResult {
					if onOpen != nil {
						return onOpen(idCopy)
					}
					return DialogActionResult{Handled: true, Close: true, SendCmd: "/resume " + idCopy}
				},
			}
			if deleting {
				opt.Bg = "#7a2020"
				opt.Fg = "#ffffff"
			}
			if cat == "Pinned" {
				pinnedOpts = append(pinnedOpts, opt)
			} else {
				restOpts = append(restOpts, opt)
			}
		}
		return append(pinnedOpts, restOpts...)
	}

	placeholder := "Search sessions"
	titleSuffix := ""
	if !allProjects && projectName != "" {
		placeholder = "Search sessions in " + projectName
		titleSuffix = " for " + projectName
	}

	focusCur := false
	cfg := DialogSelectConfig{
		ID:                "dialog-session-list",
		Title:             "Sessions",
		TitleSuffix:       titleSuffix,
		Size:              DialogSizeLarge,
		SearchInTitle:     true,
		TitlePlaceholder:  placeholder,
		Current:           currentID,
		FocusCurrent:      &focusCur,
		PreserveSelection: true,
		EmptyMessage:      "No sessions available",
		NoMatchMessage:    "No sessions found",
		Options:           rebuild(),
		OnMove: func(_ DialogSelectOption) {
			if toDeleteID != "" {
				toDeleteID = ""
				if selState != nil {
					selState.SetOptions(rebuild())
				}
			}
		},
		Actions: []DialogSelectAction{
			{
				Command:  "session.list.scope",
				Key:      "ctrl+a",
				MatchKey: "ctrl+a",
				Group:    "secondary",
				TitleFn: func(_ *DialogSelectOption) string {
					if allProjects {
						return "current directory"
					}
					return "all projects"
				},
				OnTrigger: func(_ *DialogSelectOption, _ *dialogManager) DialogActionResult {
					allProjects = !allProjects
					toDeleteID = ""
					if selState != nil {
						if !allProjects && projectName != "" {
							selState.Cfg.TitlePlaceholder = "Search sessions in " + projectName
							selState.Cfg.TitleSuffix = " for " + projectName
						} else {
							selState.Cfg.TitlePlaceholder = "Search sessions"
							selState.Cfg.TitleSuffix = ""
						}
						selState.SetOptions(rebuild())
					}
					return DialogActionResult{Handled: true}
				},
			},
			{
				Command:    "session.delete",
				Key:        "ctrl+d",
				MatchKey:   "ctrl+d",
				RequireSel: true,
				Group:      "primary",
				Title:      "delete",
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					if opt == nil {
						return DialogActionResult{Handled: true}
					}
					if toDeleteID != opt.Value {
						toDeleteID = opt.Value
						if selState != nil {
							selState.SetOptions(rebuild())
						}
						return DialogActionResult{Handled: true}
					}
					id := opt.Value
					toDeleteID = ""
					next := make([]SessionDialogItem, 0, len(sessions))
					for _, s := range sessions {
						if s.ID != id {
							next = append(next, s)
						}
					}
					sessions = next
					delete(pinnedSet, id)
					if selState != nil {
						selState.SetOptions(rebuild())
					}
					if onDelete != nil {
						return onDelete(id)
					}
					return DialogActionResult{Handled: true}
				},
			},
			{
				Command:    "session.rename",
				Key:        "ctrl+r",
				MatchKey:   "ctrl+r",
				RequireSel: true,
				Group:      "primary",
				Title:      "rename",
				OnTrigger: func(opt *DialogSelectOption, dm *dialogManager) DialogActionResult {
					if opt == nil {
						return DialogActionResult{Handled: true}
					}
					id := opt.Value
					initial := opt.Title
					dm.Push(&DialogEntry{
						ID:   "dialog-session-rename",
						Kind: DialogKindPrompt,
						Size: DialogSizeMedium,
						Prompt: &DialogPromptState{
							Title:       "Rename session",
							Placeholder: "Session title",
							Value:       initial,
							Validate: func(v string) string {
								if strings.TrimSpace(v) == "" {
									return "Title cannot be empty"
								}
								return ""
							},
							OnSubmit: func(v string, _ *dialogManager) DialogActionResult {
								trimmed := strings.TrimSpace(v)
								for i := range sessions {
									if sessions[i].ID == id {
										sessions[i].Title = trimmed
									}
								}
								if selState != nil {
									selState.SetOptions(rebuild())
								}
								if onRename != nil {
									return onRename(id, trimmed)
								}
								return DialogActionResult{Handled: true, Close: true, SendCmd: "/rename " + trimmed}
							},
						},
					})
					return DialogActionResult{Handled: true}
				},
			},
		},
	}
	selState = dm.PushSelect(cfg)
	return selState
}

// MCPServerItem represents an MCP server entry for DialogMcp.
type MCPServerItem struct {
	Name   string
	Status string // "connected" | "failed" | "needs_auth" | "disabled" | "connecting"
	Error  string
}

// OpenMCPDialog pushes upstream DialogMcp with status coloring, space toggle, and Enter error/auth action.
func OpenMCPDialog(
	dm *dialogManager,
	servers []MCPServerItem,
	onToggle func(name string) DialogActionResult,
	onInspect func(item MCPServerItem, dm *dialogManager) DialogActionResult,
) *DialogSelectState {
	buildOpts := func() []DialogSelectOption {
		out := make([]DialogSelectOption, 0, len(servers))
		for _, srv := range servers {
			sCopy := srv
			footer := srv.Status
			footerColor := ""
			switch srv.Status {
			case "connected":
				footer = "Connected ✓"
				footerColor = "#7fd88f"
			case "failed":
				footer = "Failed !"
				footerColor = "#e06c75"
			case "needs_auth":
				footer = "Sign in required →"
				footerColor = "#f5a742"
			case "disabled":
				footer = "Disabled ○"
			case "connecting":
				footer = "Connecting …"
			}
			out = append(out, DialogSelectOption{
				Value:       srv.Name,
				Title:       srv.Name,
				Footer:      footer,
				FooterColor: footerColor,
				OnSelect: func(dm *dialogManager) DialogActionResult {
					if onInspect != nil {
						return onInspect(sCopy, dm)
					}
					if sCopy.Error != "" {
						dm.Push(&DialogEntry{
							ID:   "dialog-mcp-error",
							Kind: DialogKindAlert,
							Size: DialogSizeMedium,
							Alert: &DialogAlertState{
								Title:   sCopy.Name + " error",
								Message: sCopy.Error,
								OKLabel: "ok",
							},
						})
						return DialogActionResult{Handled: true}
					}
					return DialogActionResult{Handled: true, Close: true, SendCmd: "/mcp " + sCopy.Name}
				},
			})
		}
		return out
	}
	hasErr := false
	for _, srv := range servers {
		if srv.Error != "" {
			hasErr = true
			break
		}
	}
	var footerHints []DialogFooterHint
	if hasErr {
		footerHints = append(footerHints, DialogFooterHint{Title: "view error", Label: "enter", Group: "primary"})
	}
	return dm.PushSelect(DialogSelectConfig{
		ID:               "dialog-mcp",
		Title:            "MCP servers",
		Size:             DialogSizeMedium,
		SearchInTitle:    true,
		TitlePlaceholder: "Search MCP servers",
		EmptyMessage:     "No MCP servers configured",
		Options:          buildOpts(),
		FooterHints:      footerHints,
		Actions: []DialogSelectAction{
			{
				Command:    "mcp.toggle",
				Key:        "space",
				MatchKey:   "space",
				RequireSel: true,
				TitleFn: func(opt *DialogSelectOption) string {
					if opt == nil {
						return "connect"
					}
					if strings.HasPrefix(opt.Footer, "Connected") {
						return "disconnect"
					}
					if strings.HasPrefix(opt.Footer, "Failed") {
						return "retry"
					}
					if strings.HasPrefix(opt.Footer, "Sign in") {
						return "sign in"
					}
					return "connect"
				},
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					if opt != nil && onToggle != nil {
						return onToggle(opt.Value)
					}
					if opt != nil {
						return DialogActionResult{Handled: true, SendCmd: "/mcp toggle " + opt.Value}
					}
					return DialogActionResult{Handled: true}
				},
			},
		},
	})
}

// OpenThemeListDialog pushes upstream DialogThemeList with live preview on move/filter and revert on cancel.
func (s *session) OpenThemeListDialog(dm *dialogManager, onConfirm func(themeName string) DialogActionResult) *DialogSelectState {
	initial := s.theme.Name
	confirmed := false
	names := ListAllThemeNames()
	opts := make([]DialogSelectOption, len(names))
	for i, n := range names {
		opts[i] = DialogSelectOption{
			Value: n,
			Title: n,
		}
	}
	sel := dm.PushSelect(DialogSelectConfig{
		ID:               "dialog-theme-list",
		Title:            "Themes",
		Size:             DialogSizeMedium,
		SearchInTitle:    true,
		TitlePlaceholder: "Search themes",
		Current:          initial,
		Options:          opts,
		OnMove: func(opt DialogSelectOption) {
			if pal, ok := LookupThemeMode(opt.Value, s.theme.Mode); ok {
				s.theme = pal
			}
		},
		OnFilter: func(query string, filtered []DialogSelectOption) {
			if query == "" {
				if pal, ok := LookupThemeMode(initial, s.theme.Mode); ok {
					s.theme = pal
				}
				return
			}
			if len(filtered) > 0 {
				if pal, ok := LookupThemeMode(filtered[0].Value, s.theme.Mode); ok {
					s.theme = pal
				}
			}
		},
		OnSelect: func(opt DialogSelectOption, _ *dialogManager) DialogActionResult {
			confirmed = true
			if pal, ok := LookupThemeMode(opt.Value, s.theme.Mode); ok {
				s.theme = pal
			}
			if onConfirm != nil {
				return onConfirm(opt.Value)
			}
			return DialogActionResult{Handled: true, Close: true, SendCmd: "/themes " + opt.Value}
		},
		OnCancel: func(_ *dialogManager) DialogActionResult {
			if !confirmed {
				if pal, ok := LookupThemeMode(initial, s.theme.Mode); ok {
					s.theme = pal
				}
			}
			return DialogActionResult{Handled: true, Close: true}
		},
	})
	if top := dm.Active(); top != nil {
		top.OnClose = func() {
			if !confirmed {
				if pal, ok := LookupThemeMode(initial, s.theme.Mode); ok {
					s.theme = pal
				}
			}
		}
	}
	return sel
}

// OpenExportOptionsDialog pushes upstream DialogExportOptions.
func OpenExportOptionsDialog(
	dm *dialogManager,
	onExport func(st *DialogExportOptionsState, copyOnly bool, dm *dialogManager) DialogActionResult,
) {
	dm.Push(&DialogEntry{
		ID:   "dialog-export-options",
		Kind: DialogKindExportOptions,
		Size: DialogSizeMedium,
		ExportOptions: &DialogExportOptionsState{
			Format:          "markdown",
			Location:        "project",
			IncludeThinking: true,
			IncludeTools:    true,
			Sanitize:        false,
			OnExport:        onExport,
		},
	})
}

// OpenExportResultDialog pushes upstream DialogExportResult.
func OpenExportResultDialog(dm *dialogManager, exportedPath string) {
	dm.Push(&DialogEntry{
		ID:   "dialog-export-result",
		Kind: DialogKindExportResult,
		Size: DialogSizeMedium,
		ExportResult: &DialogExportResultState{
			Path: exportedPath,
		},
	})
}

// openCommandPaletteLocked opens the Command Palette using the generic DialogSelect engine,
// combining Suggested items, category groups, fuzzy search (threshold 0.7), and session deep-link jump.
func (s *session) openCommandPaletteLocked() *DialogSelectState {
	dm := s.ensureDialogsLocked()
	buildOpts := func(query string) []DialogSelectOption {
		raw := strings.TrimSpace(query)
		var out []DialogSelectOption
		if raw != "" {
			if sessID, ok := extractSessionJumpID(raw); ok {
				out = append(out, DialogSelectOption{
					Value:       "jump:" + sessID,
					Title:       "Jump to session " + sessID,
					Category:    "Session",
					Description: "Jump to session " + sessID,
					OnSelect: func(_ *dialogManager) DialogActionResult {
						return DialogActionResult{Handled: true, Close: true, SendCmd: "/resume " + sessID}
					},
				})
			}
		}
		for _, it := range defaultPaletteItems {
			itCopy := it
			searchFooter := it.Category
			if it.Shortcut != "" {
				if searchFooter != "" {
					searchFooter += " · " + it.Shortcut
				} else {
					searchFooter = it.Shortcut
				}
			}
			opt := DialogSelectOption{
				Value:        it.Command,
				Title:        it.Title,
				Category:     it.Category,
				Description:  it.Description,
				Footer:       it.Shortcut,
				SearchFooter: searchFooter,
				SearchText:   it.Command + " " + it.Description,
				OnSelect: func(_ *dialogManager) DialogActionResult {
					if itCopy.Command == "/help" {
						s.helpOpen = true
						return DialogActionResult{Handled: true, Close: true}
					}
					if itCopy.Command == "/export" {
						OpenExportOptionsDialog(dm, nil)
						return DialogActionResult{Handled: true}
					}
					return DialogActionResult{Handled: true, Close: true, SendCmd: itCopy.Command}
				},
			}
			out = append(out, opt)
		}
		return out
	}

	baseOpts := buildOpts("")
	return dm.PushSelect(DialogSelectConfig{
		ID:                "command-palette",
		Title:             "Commands",
		Size:              DialogSizeMedium,
		SearchInTitle:     true,
		TitlePlaceholder:  "Search commands",
		Flat:              true,
		FilterThreshold:   0.7,
		SectionNavigation: true,
		Options:           baseOpts,
		SearchFn: func(query string) []DialogSelectOption {
			if strings.TrimSpace(query) == "" {
				return baseOpts
			}
			candidates := buildOpts(query)
			tmp := NewDialogSelect(DialogSelectConfig{
				Options:         candidates,
				FilterThreshold: 0.7,
			})
			tmp.Filter = query
			return tmp.Filtered()
		},
	})
}

// IntegrationItem represents a provider/service integration for DialogIntegration.
type IntegrationItem struct {
	ID          string
	Name        string
	Priority    int // lower = higher priority; <= 10 goes to "Popular"
	IsMCP       bool
	Connected   bool
	Accounts    []IntegrationAccount
	Methods     []IntegrationMethod
	Description string
}

// IntegrationAccount represents a connected credential/account for an integration.
type IntegrationAccount struct {
	ID     string
	Label  string
	Active bool
}

// IntegrationMethod represents an auth/connect method ("oauth" | "api_key" | "external" | "command").
type IntegrationMethod struct {
	ID          string
	Label       string
	Kind        string // "oauth" | "api_key" | "external" | "command"
	Description string
	Fields      []IntegrationFormField
}

// IntegrationFormField defines a dynamic step in DialogIntegration's sequential form engine.
type IntegrationFormField struct {
	Key       string
	Label     string
	Kind      string // "text" | "number" | "integer" | "boolean" | "select" | "multiselect" | "hidden" | "external_link"
	Required  bool
	Default   string
	Options   []string
	MaxItems  int
	WhenKey   string
	WhenOp    string // "eq" | "neq"
	WhenValue string
}

// EvaluateIntegrationFormFields filters fields by `when` (`eq`/`neq`) conditions and auto-fills `hidden` fields.
func EvaluateIntegrationFormFields(fields []IntegrationFormField, answers map[string]string) []IntegrationFormField {
	var active []IntegrationFormField
	for _, f := range fields {
		if f.WhenKey != "" {
			got := answers[f.WhenKey]
			if f.WhenOp == "eq" && got != f.WhenValue {
				continue
			}
			if f.WhenOp == "neq" && got == f.WhenValue {
				continue
			}
		}
		if f.Kind == "hidden" {
			answers[f.Key] = f.Default
			continue
		}
		active = append(active, f)
	}
	return active
}

// OpenIntegrationDialog pushes upstream DialogIntegration (Popular vs Services categories,
// MCP exclusion, multi-account manager with rename + two-step delete, and method picker).
func OpenIntegrationDialog(
	dm *dialogManager,
	integrations []IntegrationItem,
	autoIntegrationID string,
	onConnect func(integrationID, methodID string, answers map[string]string) DialogActionResult,
	onRenameAccount func(integrationID, accountID, newLabel string) DialogActionResult,
	onDeleteAccount func(integrationID, accountID string) DialogActionResult,
) *DialogSelectState {
	if autoIntegrationID != "" {
		for _, it := range integrations {
			if it.ID == autoIntegrationID {
				return openIntegrationEntry(dm, it, onConnect, onRenameAccount, onDeleteAccount)
			}
		}
	}

	var list []IntegrationItem
	for _, it := range integrations {
		if it.IsMCP {
			continue
		}
		list = append(list, it)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Priority != list[j].Priority {
			return list[i].Priority < list[j].Priority
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})

	opts := make([]DialogSelectOption, 0, len(list))
	for _, it := range list {
		itCopy := it
		cat := "Services"
		if it.Priority > 0 && it.Priority <= 10 {
			cat = "Popular"
		}
		footer := ""
		if it.Connected {
			if len(it.Accounts) > 1 {
				footer = fmt.Sprintf("%d accounts", len(it.Accounts))
			} else {
				footer = "Connected"
			}
		}
		opts = append(opts, DialogSelectOption{
			Value:       it.ID,
			Title:       it.Name,
			Category:    cat,
			Description: it.Description,
			Footer:      footer,
			OnSelect: func(dm *dialogManager) DialogActionResult {
				openIntegrationEntry(dm, itCopy, onConnect, onRenameAccount, onDeleteAccount)
				return DialogActionResult{Handled: true}
			},
		})
	}
	return dm.PushSelect(DialogSelectConfig{
		ID:                "dialog-integration",
		Title:             "Connect",
		Size:              DialogSizeMedium,
		SearchInTitle:     true,
		TitlePlaceholder:  "Search integrations",
		SectionNavigation: true,
		Options:           opts,
	})
}

func openIntegrationEntry(
	dm *dialogManager,
	it IntegrationItem,
	onConnect func(integrationID, methodID string, answers map[string]string) DialogActionResult,
	onRenameAccount func(integrationID, accountID, newLabel string) DialogActionResult,
	onDeleteAccount func(integrationID, accountID string) DialogActionResult,
) *DialogSelectState {
	if len(it.Accounts) > 0 {
		return openIntegrationManageConnections(dm, it, onConnect, onRenameAccount, onDeleteAccount)
	}
	return openIntegrationMethods(dm, it, onConnect)
}

func openIntegrationManageConnections(
	dm *dialogManager,
	it IntegrationItem,
	onConnect func(integrationID, methodID string, answers map[string]string) DialogActionResult,
	onRenameAccount func(integrationID, accountID, newLabel string) DialogActionResult,
	onDeleteAccount func(integrationID, accountID string) DialogActionResult,
) *DialogSelectState {
	accounts := append([]IntegrationAccount(nil), it.Accounts...)
	toDeleteID := ""
	var selState *DialogSelectState
	rebuild := func() []DialogSelectOption {
		opts := []DialogSelectOption{
			{
				Value: "__add__",
				Title: "Add account",
				OnSelect: func(dm *dialogManager) DialogActionResult {
					openIntegrationMethods(dm, it, onConnect)
					return DialogActionResult{Handled: true}
				},
			},
		}
		for _, acc := range accounts {
			deleting := toDeleteID == acc.ID
			title := acc.Label
			if deleting {
				title = "Press ctrl+d again to confirm"
			}
			opt := DialogSelectOption{
				Value:    acc.ID,
				Title:    title,
				Category: "Connected accounts",
				Footer:   "",
			}
			if acc.Active {
				opt.Footer = "Active"
			}
			if deleting {
				opt.Bg = "#7a2020"
				opt.Fg = "#ffffff"
			}
			opts = append(opts, opt)
		}
		return opts
	}
	selState = dm.ReplaceSelect(DialogSelectConfig{
		ID:                "dialog-integration-manage",
		Title:             it.Name,
		Size:              DialogSizeMedium,
		PreserveSelection: true,
		Options:           rebuild(),
		Actions: []DialogSelectAction{
			{
				Command:    "dialog.integration.rename",
				Key:        "ctrl+r",
				MatchKey:   "ctrl+r",
				RequireSel: true,
				Title:      "rename",
				DisabledFn: func(opt *DialogSelectOption) bool {
					return opt == nil || opt.Value == "__add__"
				},
				OnTrigger: func(opt *DialogSelectOption, dm *dialogManager) DialogActionResult {
					if opt == nil || opt.Value == "__add__" {
						return DialogActionResult{Handled: true}
					}
					accID := opt.Value
					dm.Push(&DialogEntry{
						ID:   "dialog-integration-rename",
						Kind: DialogKindPrompt,
						Size: DialogSizeMedium,
						Prompt: &DialogPromptState{
							Title: "Rename account",
							Value: opt.Title,
							OnSubmit: func(v string, _ *dialogManager) DialogActionResult {
								for i := range accounts {
									if accounts[i].ID == accID {
										accounts[i].Label = strings.TrimSpace(v)
									}
								}
								if selState != nil {
									selState.SetOptions(rebuild())
								}
								if onRenameAccount != nil {
									return onRenameAccount(it.ID, accID, strings.TrimSpace(v))
								}
								return DialogActionResult{Handled: true, Close: true}
							},
						},
					})
					return DialogActionResult{Handled: true}
				},
			},
			{
				Command:    "dialog.integration.delete",
				Key:        "ctrl+d",
				MatchKey:   "ctrl+d",
				RequireSel: true,
				Title:      "disconnect",
				DisabledFn: func(opt *DialogSelectOption) bool {
					return opt == nil || opt.Value == "__add__"
				},
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					if opt == nil || opt.Value == "__add__" {
						return DialogActionResult{Handled: true}
					}
					if toDeleteID != opt.Value {
						toDeleteID = opt.Value
						if selState != nil {
							selState.SetOptions(rebuild())
						}
						return DialogActionResult{Handled: true}
					}
					accID := opt.Value
					toDeleteID = ""
					next := make([]IntegrationAccount, 0, len(accounts))
					for _, a := range accounts {
						if a.ID != accID {
							next = append(next, a)
						}
					}
					accounts = next
					if selState != nil {
						selState.SetOptions(rebuild())
					}
					if onDeleteAccount != nil {
						return onDeleteAccount(it.ID, accID)
					}
					if len(accounts) == 0 {
						return DialogActionResult{
							Handled: true,
							Close:   true,
							Toast: &ToastItem{
								Message: "Disconnected " + it.Name,
								Variant: ToastInfo,
							},
						}
					}
					return DialogActionResult{Handled: true}
				},
			},
		},
	})
	return selState
}

func openIntegrationMethods(
	dm *dialogManager,
	it IntegrationItem,
	onConnect func(integrationID, methodID string, answers map[string]string) DialogActionResult,
) *DialogSelectState {
	runMethod := func(m IntegrationMethod, dm *dialogManager) DialogActionResult {
		finish := func(answers map[string]string, dm *dialogManager) DialogActionResult {
			if onConnect != nil {
				return onConnect(it.ID, m.ID, answers)
			}
			res := CompleteIntegrationConnect(dm, it.ID, it.Name, nil)
			res.SendCmd = "/connect " + it.ID
			return res
		}
		if len(m.Fields) > 0 {
			eng := &IntegrationFormEngine{
				DM:         dm,
				Title:      "Connect " + it.Name,
				Fields:     m.Fields,
				OnComplete: finish,
			}
			return eng.Start()
		}
		return finish(map[string]string{}, dm)
	}

	if len(it.Methods) == 1 {
		runMethod(it.Methods[0], dm)
		if top := dm.Active(); top != nil {
			return top.Select
		}
		return nil
	}

	opts := make([]DialogSelectOption, 0, len(it.Methods))
	for _, m := range it.Methods {
		mCopy := m
		opts = append(opts, DialogSelectOption{
			Value:       m.ID,
			Title:       m.Label,
			Description: m.Description,
			OnSelect: func(dm *dialogManager) DialogActionResult {
				return runMethod(mCopy, dm)
			},
		})
	}
	return dm.ReplaceSelect(DialogSelectConfig{
		ID:      "dialog-integration-methods",
		Title:   "Connect " + it.Name,
		Size:    DialogSizeMedium,
		Options: opts,
	})
}
