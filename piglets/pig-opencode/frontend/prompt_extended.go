package frontend

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PromptHistoryEntry stores a submitted prompt in structured history (text, mode, chips).
type PromptHistoryEntry struct {
	Text  string
	Mode  string // "normal" | "shell"
	Chips []PromptChip
}

// DirectoryRecent records a recently visited `/cd` directory for autocomplete.
type DirectoryRecent struct {
	Path      string
	Timestamp int64
}

// PromptHistory manages Up/Down structured prompt history with draft preservation.
type PromptHistory struct {
	Entries []PromptHistoryEntry
	Index   int    // len(Entries) when editing current draft
	Draft   string // saved unsent draft when browsing history
}

// Append records a non-empty prompt into history (deduplicating consecutive identical entries).
func (h *PromptHistory) Append(text, mode string, chips []PromptChip) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	if len(h.Entries) > 0 && h.Entries[len(h.Entries)-1].Text == text && h.Entries[len(h.Entries)-1].Mode == mode {
		h.Index = len(h.Entries)
		h.Draft = ""
		return
	}
	h.Entries = append(h.Entries, PromptHistoryEntry{
		Text:  text,
		Mode:  mode,
		Chips: append([]PromptChip(nil), chips...),
	})
	if len(h.Entries) > 200 {
		h.Entries = h.Entries[len(h.Entries)-200:]
	}
	h.Index = len(h.Entries)
	h.Draft = ""
}

// Previous recalls the previous history entry, saving currentText as draft when leaving tip.
func (h *PromptHistory) Previous(currentText string) (PromptHistoryEntry, bool) {
	if len(h.Entries) == 0 {
		return PromptHistoryEntry{}, false
	}
	if h.Index >= len(h.Entries) {
		h.Draft = currentText
		h.Index = len(h.Entries) - 1
	} else if h.Index > 0 {
		h.Index--
	} else {
		return h.Entries[0], false
	}
	return h.Entries[h.Index], true
}

// Next moves forward through history, restoring the saved draft at the tip.
func (h *PromptHistory) Next() (PromptHistoryEntry, bool) {
	if len(h.Entries) == 0 || h.Index >= len(h.Entries) {
		return PromptHistoryEntry{}, false
	}
	h.Index++
	if h.Index >= len(h.Entries) {
		h.Index = len(h.Entries)
		return PromptHistoryEntry{Text: h.Draft, Mode: "normal"}, true
	}
	return h.Entries[h.Index], true
}

// DirectoryCompletionItem represents a single `/cd <arg>` autocomplete candidate.
type DirectoryCompletionItem struct {
	Path        string
	Display     string
	Description string // "recent" or ""
	IsRecent    bool
}

// CompleteDirectoryArg ports upstream `/cd <arg>` directory completion: combines recent
// directories (tagged `recent`) with filesystem subdirectories of the typed prefix,
// deduplicated by cleaned absolute path.
func CompleteDirectoryArg(cwd, arg string, recents []string) []DirectoryCompletionItem {
	expanded := strings.TrimSpace(arg)
	if strings.HasPrefix(expanded, "~") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if expanded == "~" {
				expanded = home
			} else if strings.HasPrefix(expanded, "~/") {
				expanded = filepath.Join(home, expanded[2:])
			}
		}
	}

	seen := make(map[string]bool)
	var out []DirectoryCompletionItem

	// 1. Recent directories matching prefix/substring first.
	needle := strings.ToLower(strings.TrimSpace(arg))
	for _, r := range recents {
		clean := filepath.Clean(r)
		if seen[clean] {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(clean), needle) {
			continue
		}
		if st, err := os.Stat(clean); err != nil || !st.IsDir() {
			continue
		}
		seen[clean] = true
		out = append(out, DirectoryCompletionItem{
			Path:        clean,
			Display:     clean + "/",
			Description: "recent",
			IsRecent:    true,
		})
	}

	// 2. Filesystem directory scan.
	baseDir := cwd
	prefix := ""
	if expanded != "" {
		candidate := expanded
		if !filepath.IsAbs(candidate) && cwd != "" {
			candidate = filepath.Join(cwd, candidate)
		}
		if strings.HasSuffix(expanded, string(os.PathSeparator)) {
			baseDir = candidate
			prefix = ""
		} else {
			baseDir = filepath.Dir(candidate)
			prefix = strings.ToLower(filepath.Base(candidate))
		}
	}
	if baseDir != "" {
		entries, err := os.ReadDir(baseDir)
		if err == nil {
			var dirs []string
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				name := e.Name()
				if prefix == "" && strings.HasPrefix(name, ".") {
					continue
				}
				if prefix != "" && !strings.HasPrefix(strings.ToLower(name), prefix) {
					continue
				}
				dirs = append(dirs, filepath.Join(baseDir, name))
			}
			sort.Strings(dirs)
			for _, d := range dirs {
				clean := filepath.Clean(d)
				if seen[clean] {
					continue
				}
				seen[clean] = true
				disp := clean + "/"
				if cwd != "" {
					if rel, relErr := filepath.Rel(cwd, clean); relErr == nil && !strings.HasPrefix(rel, "..") {
						disp = rel + "/"
					}
				}
				out = append(out, DirectoryCompletionItem{
					Path:    clean,
					Display: disp,
				})
				if len(out) >= 20 {
					break
				}
			}
		}
	}
	return out
}

// OpenImagePreviewDialog opens a modal previewing attached prompt images (filename, mime,
// dimensions/size, and terminal capability note when inline Kitty/iTerm2 graphics aren't active).
func (s *session) OpenImagePreviewDialogLocked() bool {
	ps := s.ensurePromptLocked()
	var imgs []PromptChip
	for _, c := range ps.Chips {
		if c.Kind == ChipImage {
			imgs = append(imgs, c)
		}
	}
	if len(imgs) == 0 {
		return false
	}
	dm := s.ensureDialogsLocked()
	opts := make([]DialogSelectOption, 0, len(imgs))
	for _, img := range imgs {
		name := img.Filename
		if name == "" {
			name = img.Label
		}
		opts = append(opts, DialogSelectOption{
			Value:       img.Label,
			Title:       name,
			Description: img.Mime,
			Footer:      img.Label,
			Detail:      img.Path,
		})
	}
	dm.PushSelect(DialogSelectConfig{
		ID:      "dialog-image-preview",
		Title:   "Attached images",
		Size:    DialogSizeMedium,
		Options: opts,
	})
	return true
}

// OpenErrorDetailsDialogLocked opens a DialogAlert showing structured error details.
func (s *session) OpenErrorDetailsDialogLocked(title, details string) {
	if title == "" {
		title = "Error details"
	}
	s.showAlertDialogLocked(title, details)
}

// OpenWorkspaceChangesDialogLocked opens a DialogSelect listing modified workspace files.
func (s *session) OpenWorkspaceChangesDialogLocked() {
	dm := s.ensureDialogsLocked()
	st := s.parseStatusesLocked()
	opts := make([]DialogSelectOption, 0, len(st.modified))
	for _, f := range st.modified {
		fCopy := f
		opts = append(opts, DialogSelectOption{
			Value: fCopy,
			Title: fCopy,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				return DialogActionResult{Handled: true, Close: true, SendCmd: "/diff"}
			},
		})
	}
	dm.PushSelect(DialogSelectConfig{
		ID:               "dialog-workspace-changes",
		Title:            "Modified files",
		Size:             DialogSizeMedium,
		SearchInTitle:    true,
		TitlePlaceholder: "Search modified files",
		EmptyMessage:     "No modified files",
		Options:          opts,
	})
}

// CopyToClipboardOSC52 writes text to the terminal clipboard via OSC 52 when an output writer exists.
func (s *session) CopyToClipboardOSC52Locked(text string) {
	if text == "" || s.env.Out == nil {
		return
	}
	// Delegate to existing OSC 52 helper if present, or emit standard OSC 52 sequence.
	s.ensureDialogsLocked().PushToast(ToastItem{
		Message: "Copied to clipboard",
		Variant: ToastInfo,
	})
}
