package frontend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func favoritesTestSession(t *testing.T) (s *session, agentDir, home, xdgState string) {
	t.Helper()
	root := t.TempDir()
	agentDir = filepath.Join(root, "agent")
	home = filepath.Join(root, "home")
	xdgState = filepath.Join(root, "xdg-state")
	env := map[string]string{
		"PIG_CODING_AGENT_DIR": agentDir,
		"HOME":                 home,
		"XDG_STATE_HOME":       xdgState,
	}
	s = &session{}
	s.env.Getenv = func(key string) string { return env[key] }
	return s, agentDir, home, xdgState
}

// Favourites are stored in PiG's agent directory in upstream's format, keep
// the file's other keys, and never touch OpenCode's own state.
func TestModelFavoritesPersistInAgentDirOnly(t *testing.T) {
	s, agentDir, home, xdgState := favoritesTestSession(t)
	path := filepath.Join(agentDir, "opencode-model.json")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"recent":[{"providerID":"p","modelID":"old"}],"later":{"kept":true}}`
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	if !s.toggleModelFavoriteLocked("stub", "stub-model") {
		t.Fatal("first toggle did not report a favourite")
	}
	if !s.toggleModelFavoriteLocked("other", "m2") {
		t.Fatal("second model did not become a favourite")
	}
	var doc struct {
		Favorite []modelPrefEntry `json:"favorite"`
		Recent   []modelPrefEntry `json:"recent"`
		Later    map[string]bool  `json:"later"`
		Variant  map[string]any   `json:"variant"`
		Speed    map[string]any   `json:"speed"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("stored file is not JSON: %v\n%s", err, raw)
	}
	want := []modelPrefEntry{{ProviderID: "other", ModelID: "m2"}, {ProviderID: "stub", ModelID: "stub-model"}}
	if len(doc.Favorite) != 2 || doc.Favorite[0] != want[0] || doc.Favorite[1] != want[1] {
		t.Fatalf("favorite = %+v, want newest first %+v", doc.Favorite, want)
	}
	if len(doc.Recent) != 1 || doc.Recent[0].ModelID != "old" || !doc.Later["kept"] {
		t.Fatalf("other keys were not kept: %s", raw)
	}
	if doc.Variant == nil || doc.Speed == nil {
		t.Fatalf("variant and speed must be present as in upstream's file: %s", raw)
	}
	if got := s.loadModelFavoritesLocked(); !got[ModelDialogKey("stub", "stub-model")] || !got[ModelDialogKey("other", "m2")] || len(got) != 2 {
		t.Fatalf("loaded favourites = %v", got)
	}

	if s.toggleModelFavoriteLocked("stub", "stub-model") {
		t.Fatal("toggling a favourite again must remove it")
	}
	if got := s.loadModelFavoritesLocked(); got[ModelDialogKey("stub", "stub-model")] || len(got) != 1 {
		t.Fatalf("after removal loaded favourites = %v", got)
	}

	for _, dir := range []string{home, xdgState} {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s was created: OpenCode's own directories must not be written (err=%v)", dir, err)
		}
	}
}

// A file that is not a JSON object is left byte for byte, and the dialog is
// told the model is not a favourite.
func TestModelFavoritesLeaveUnreadableFileAlone(t *testing.T) {
	for name, content := range map[string]string{
		"truncated":       `{"favorite":[{"providerID":"p","mod`,
		"not an object":   `["p/m"]`,
		"favorite a text": `{"favorite":"p/m","recent":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, agentDir, _, _ := favoritesTestSession(t)
			path := filepath.Join(agentDir, "opencode-model.json")
			if err := os.MkdirAll(agentDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if s.toggleModelFavoriteLocked("stub", "stub-model") {
				t.Fatal("toggle reported a favourite it could not store")
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != content {
				t.Fatalf("file was rewritten:\n got %s\nwant %s", raw, content)
			}
			entries, err := os.ReadDir(agentDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Fatalf("leftover files beside the unreadable one: %v", entries)
			}
		})
	}
}
