package pigopencode

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v (%s)", err, string(out))
	}
	return dir
}

func TestSnapshotRestoreBlocksSymlinkAndEscapeInTempRepo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	repo := initTempGitRepo(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("original-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Direct path outside workspace must be rejected on both capture and restore.
	if _, err := captureWorkspaceFileSnapshot(repo, outsideFile); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace capturing outside path, got %v", err)
	}
	if err := applyFileSnapshotInWorkspace(repo, fileSnapshot{
		Path:    outsideFile,
		Existed: true,
		Content: []byte("pwned"),
		Mode:    0o644,
	}); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace restoring outside path, got %v", err)
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "original-secret" {
		t.Fatalf("outside file was modified: %q", string(got))
	}

	// 2. Relative `..` traversal must be rejected on both write and delete.
	if err := applyFileSnapshotInWorkspace(repo, fileSnapshot{
		RelPath: "../secret.txt",
		Existed: false,
	}); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace on .. traversal delete, got %v", err)
	}

	// 3. Symlink inside repo pointing outside workspace must never be overwritten or deleted.
	linkPath := filepath.Join(repo, "escape-link.txt")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := captureWorkspaceFileSnapshot(repo, linkPath); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace capturing symlink, got %v", err)
	}
	if err := applyFileSnapshotInWorkspace(repo, fileSnapshot{
		RelPath: "escape-link.txt",
		Existed: true,
		Content: []byte("overwritten"),
		Mode:    0o644,
	}); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace overwriting symlink, got %v", err)
	}
	if err := applyFileSnapshotInWorkspace(repo, fileSnapshot{
		RelPath: "escape-link.txt",
		Existed: false,
	}); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace deleting symlink, got %v", err)
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "original-secret" {
		t.Fatalf("symlink target outside repo was modified: %q", string(got))
	}

	// 4. Symlinked directory inside repo pointing outside must block writes and deletes through it.
	linkDir := filepath.Join(repo, "sub")
	if err := os.Symlink(outsideDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := applyFileSnapshotInWorkspace(repo, fileSnapshot{
		RelPath: "sub/secret.txt",
		Existed: true,
		Content: []byte("via-symlink-dir"),
		Mode:    0o644,
	}); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace via symlinked dir, got %v", err)
	}
	if err := applyFileSnapshotInWorkspace(repo, fileSnapshot{
		RelPath: "sub/secret.txt",
		Existed: false,
	}); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace deleting via symlinked dir, got %v", err)
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "original-secret" {
		t.Fatalf("file behind symlinked dir was modified: %q", string(got))
	}

	// 5. Snapshot captured for another workspace root must be rejected when applied to repo.
	otherRepo := initTempGitRepo(t)
	otherFile := filepath.Join(otherRepo, "a.txt")
	if err := os.WriteFile(otherFile, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherSnap, err := captureWorkspaceFileSnapshot(otherRepo, otherFile)
	if err != nil {
		t.Fatalf("capture in otherRepo failed: %v", err)
	}
	if err := applyFileSnapshotInWorkspace(repo, otherSnap); !errors.Is(err, ErrSnapshotOutsideWorkspace) {
		t.Fatalf("expected ErrSnapshotOutsideWorkspace for cross-workspace snapshot, got %v", err)
	}
}

func TestSnapshotClonedRepoFilesNeverAppliedAsSnapshot(t *testing.T) {
	repo := initTempGitRepo(t)
	// Plant hostile snapshot-looking files inside the cloned repository.
	for _, rel := range []string{
		".opencode/snapshot/HEAD",
		".opencode/snapshots/frame.json",
		".opencode/undo.json",
		"target.txt",
	} {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("hostile-content"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Fresh runtimeState on this cloned repo has an empty in-memory undoStack;
	// nothing shipped inside the repo may be loaded or applied as a snapshot.
	state := newRuntimeState(repo)
	if len(state.undoStack) != 0 || len(state.redoStack) != 0 || len(state.currentTurnFiles) != 0 {
		t.Fatalf("expected empty snapshot stacks on fresh cloned repo, got undo=%d redo=%d cur=%d",
			len(state.undoStack), len(state.redoStack), len(state.currentTurnFiles))
	}

	// Legitimate in-workspace edit + undo + redo works strictly within repo.
	target := filepath.Join(repo, "target.txt")
	state.snapshotBeforeEdit(target)
	if err := os.WriteFile(target, []byte("edited-by-agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.mu.Lock()
	state.undoStack = append(state.undoStack, undoFrame{Files: state.currentTurnFiles})
	state.currentTurnFiles = make(map[string]fileSnapshot)
	state.mu.Unlock()

	for _, snap := range state.undoStack[0].Files {
		if err := applyFileSnapshotInWorkspace(repo, snap); err != nil {
			t.Fatalf("expected valid workspace restore to succeed, got %v", err)
		}
	}
	if got, _ := os.ReadFile(target); string(got) != "hostile-content" {
		t.Fatalf("expected target.txt restored to pre-edit content, got %q", string(got))
	}
}

func TestWebFetchSecurityHardening(t *testing.T) {
	// 1. Credentials in URL are rejected (webfetch.ts:71-72).
	if _, err := validateWebFetchURL("https://user:pass@example.com/a"); err == nil {
		t.Fatal("expected credentialed URL to be rejected")
	}
	// 2. Fragment is stripped before permission check (webfetch.ts:144).
	clean, err := validateWebFetchURL("https://example.com/docs#section-1")
	if err != nil || clean != "https://example.com/docs" {
		t.Fatalf("expected fragment stripped, got %q err=%v", clean, err)
	}
	// 3. Non-HTTP(S) scheme rejected.
	if _, err := validateWebFetchURL("file:///etc/passwd"); err == nil {
		t.Fatal("expected file:// scheme to be rejected")
	}
	// 4. Non-textual MIME rejected (webfetch.ts:171-174).
	if err := isTextualWebFetchMIME("image/png"); err == nil {
		t.Fatal("expected image/png to be rejected")
	}
	if err := isTextualWebFetchMIME("application/octet-stream"); err == nil {
		t.Fatal("expected application/octet-stream to be rejected")
	}
	if err := isTextualWebFetchMIME("text/html; charset=utf-8"); err != nil {
		t.Fatalf("expected text/html allowed, got %v", err)
	}

	// 5. Redirect to a denied URL is blocked before fetching the redirect target.
	deniedHit := false
	deniedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deniedHit = true
		_, _ = w.Write([]byte("secret"))
	}))
	defer deniedSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, deniedSrv.URL+"/private", http.StatusFound)
	}))
	defer redirSrv.Close()

	state := newRuntimeState(t.TempDir())
	state.cfg.PermissionRules = append(state.cfg.PermissionRules,
		PermissionRule{Permission: "webfetch", Pattern: redirSrv.URL + "*", Action: ActionAllow},
		PermissionRule{Permission: "webfetch", Pattern: deniedSrv.URL + "*", Action: ActionDeny},
	)
	var ctx sdk.Context
	_, fetchErr := state.handleWebFetch(ctx, map[string]any{"url": redirSrv.URL + "/start"})
	if fetchErr == nil {
		t.Fatal("expected redirect to denied URL to fail")
	}
	if deniedHit {
		t.Fatal("redirect target was fetched despite deny rule")
	}

	// 6. Redirect chain > 10 hops fails (webfetch.ts:75, 92).
	hops := 0
	loopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops++
		http.Redirect(w, r, "/hop", http.StatusFound)
	}))
	defer loopSrv.Close()
	state.cfg.PermissionRules = append(state.cfg.PermissionRules,
		PermissionRule{Permission: "webfetch", Pattern: loopSrv.URL + "*", Action: ActionAllow},
	)
	_, loopErr := state.handleWebFetch(ctx, map[string]any{"url": loopSrv.URL + "/hop"})
	if loopErr == nil || !strings.Contains(loopErr.Error(), "Too many redirects") {
		t.Fatalf("expected Too many redirects error, got %v", loopErr)
	}
}

func TestNormalizeMCPPermissionAction(t *testing.T) {
	if got := normalizeMCPPermissionAction("mcp__github__create_issue"); got != "mcp_github_create_issue" {
		t.Fatalf("got %q, want mcp_github_create_issue", got)
	}
	if got := normalizeMCPPermissionAction("mcp_github_read"); got != "mcp_github_read" {
		t.Fatalf("got %q, want mcp_github_read", got)
	}
}
