package frontend

import (
	"testing"

	fe "github.com/Pi-in-Go/PiG/extensions/sdk/frontend"
)

func TestV270CommandPaletteSecondaryShortcuts(t *testing.T) {
	s, _ := openTestSession(t, 120, 40)

	if !s.HandleInput("\x1b[112;6u") { // kitty Ctrl+Shift+P
		t.Fatal("expected Ctrl+Shift+P handled")
	}
	if !s.paletteOpen {
		t.Fatal("expected Ctrl+Shift+P to open command palette")
	}
	s.HandleInput("\x1b")
	if s.paletteOpen {
		t.Fatal("expected Esc to close palette")
	}

	if !s.HandleInput("\x1b[107;9u") { // kitty Super+K
		t.Fatal("expected Super+K handled")
	}
	if !s.paletteOpen {
		t.Fatal("expected Super+K to open command palette")
	}
}

func TestV270MessageActionsRevertKeepFiles(t *testing.T) {
	var sent []string
	var edited []fe.Edit
	out := &syncBuffer{}
	raw, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 120,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
		Edit:    func(e fe.Edit) { edited = append(edited, e) },
	})
	if err != nil || raw == nil {
		t.Fatalf("Open failed: %v", err)
	}
	s := raw.(*session)
	s.cols, s.rows = 120, 35
	defer func() { _ = s.Close() }()

	s.mu.Lock()
	s.openMessageActionsModalLocked("u1", "First question")
	_ = s.paintLocked()
	s.mu.Unlock()

	// Actions: Jump to, Revert, Revert (keep files), Copy, Fork.
	s.HandleInput("\x1b[B")
	s.HandleInput("\x1b[B")
	if !s.HandleInput("\r") {
		t.Fatal("expected Enter on Revert (keep files) handled")
	}
	if len(sent) == 0 || sent[len(sent)-1] != "/undo --keep-files" {
		t.Fatalf("expected Revert (keep files) to send /undo --keep-files, got %v", sent)
	}
	if len(edited) == 0 || edited[len(edited)-1].Text != "First question" {
		t.Fatalf("expected Revert (keep files) to restore composer draft, got %+v", edited)
	}
}

func TestV270SideAliasIsArgumentSlash(t *testing.T) {
	if !isKeymapArgumentSlash("/side") {
		t.Fatal("/side must be treated as an argument slash command")
	}
	if got := parseSlashCommandName("/side what changed"); got != "/side" {
		t.Fatalf("parseSlashCommandName(/side ...) = %q", got)
	}
}
