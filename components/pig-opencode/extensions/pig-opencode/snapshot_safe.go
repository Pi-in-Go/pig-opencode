package pigopencode

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrSnapshotOutsideWorkspace is returned when a snapshot restore or capture
// targets a path outside the workspace root or traversing a symbolic link.
var ErrSnapshotOutsideWorkspace = errors.New("snapshot path escapes workspace")

// snapshotRootDir resolves the canonical workspace root directory for snapshot
// containment. Returns an error if workspaceRoot is empty or cannot be resolved.
func snapshotRootDir(workspaceRoot string) (string, error) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "", fmt.Errorf("%w: empty workspace root", ErrSnapshotOutsideWorkspace)
	}
	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrSnapshotOutsideWorkspace, err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrSnapshotOutsideWorkspace, err)
	}
	return filepath.Clean(realRoot), nil
}

// resolveSnapshotRelPath validates that targetPath lies inside realRoot without
// traversing any symbolic link (including the final path component itself).
// It returns a clean workspace-relative path suitable for os.Root operations.
func resolveSnapshotRelPath(realRoot, targetPath string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		return "", fmt.Errorf("%w: empty path", ErrSnapshotOutsideWorkspace)
	}
	var absTarget string
	if filepath.IsAbs(targetPath) {
		absTarget = filepath.Clean(targetPath)
	} else {
		absTarget = filepath.Clean(filepath.Join(realRoot, targetPath))
	}

	// First check lexically against both the raw absTarget and after resolving the
	// nearest existing ancestor. This handles both existing and not-yet-created files.
	rel, err := filepath.Rel(realRoot, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		// Also try if realRoot itself had a symlinked alias in absTarget (e.g. /var -> /private/var on macOS).
		if resolved, rErr := resolveExistingPrefix(absTarget); rErr == nil {
			rel, err = filepath.Rel(realRoot, resolved)
		}
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("%w: %s", ErrSnapshotOutsideWorkspace, targetPath)
		}
	}

	// Walk every path segment under realRoot with Lstat so a symbolic link at ANY
	// directory component or at the leaf itself is rejected (never followed on read,
	// write, or delete).
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := realRoot
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("%w: invalid segment %q", ErrSnapshotOutsideWorkspace, part)
		}
		cur = filepath.Join(cur, part)
		info, lErr := os.Lstat(cur)
		if lErr != nil {
			if errors.Is(lErr, fs.ErrNotExist) {
				// Remaining segments do not exist yet; safe to stop Lstat walk.
				break
			}
			return "", fmt.Errorf("%w: %v", ErrSnapshotOutsideWorkspace, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: symlink %s", ErrSnapshotOutsideWorkspace, rel)
		}
	}

	return filepath.FromSlash(strings.Join(parts, "/")), nil
}

// resolveExistingPrefix resolves symlinks on the longest existing prefix of p
// and re-appends the non-existing suffix.
func resolveExistingPrefix(p string) (string, error) {
	clean := filepath.Clean(p)
	var suffix []string
	cur := clean
	for {
		realCur, err := filepath.EvalSymlinks(cur)
		if err == nil {
			parts := append([]string{realCur}, suffix...)
			return filepath.Join(parts...), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}

// captureWorkspaceFileSnapshot reads a file inside workspaceRoot via os.Root,
// refusing paths outside the workspace or traversing symbolic links.
func captureWorkspaceFileSnapshot(workspaceRoot, targetPath string) (fileSnapshot, error) {
	realRoot, err := snapshotRootDir(workspaceRoot)
	if err != nil {
		return fileSnapshot{}, err
	}
	rel, err := resolveSnapshotRelPath(realRoot, targetPath)
	if err != nil {
		return fileSnapshot{}, err
	}
	absClean := filepath.Join(realRoot, rel)

	root, err := os.OpenRoot(realRoot)
	if err != nil {
		return fileSnapshot{}, err
	}
	defer root.Close()

	info, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fileSnapshot{
				Path:          absClean,
				RelPath:       filepath.ToSlash(rel),
				WorkspaceRoot: realRoot,
				Existed:       false,
				Mode:          0o644,
			}, nil
		}
		return fileSnapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fileSnapshot{}, fmt.Errorf("%w: symlink %s", ErrSnapshotOutsideWorkspace, rel)
	}
	if info.IsDir() {
		return fileSnapshot{}, fmt.Errorf("cannot snapshot directory %s", rel)
	}
	data, err := root.ReadFile(rel)
	if err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{
		Path:          absClean,
		RelPath:       filepath.ToSlash(rel),
		WorkspaceRoot: realRoot,
		Existed:       true,
		Content:       data,
		Mode:          info.Mode().Perm(),
	}, nil
}

// applyFileSnapshotInWorkspace restores snap strictly within workspaceRoot using
// os.Root so symbolic links, `..` traversal, or mismatched workspace roots can
// never write or delete files outside the workspace.
func applyFileSnapshotInWorkspace(workspaceRoot string, snap fileSnapshot) error {
	realRoot, err := snapshotRootDir(workspaceRoot)
	if err != nil {
		return err
	}
	if snap.WorkspaceRoot != "" && filepath.Clean(snap.WorkspaceRoot) != realRoot {
		return fmt.Errorf("%w: snapshot root %q does not match workspace %q", ErrSnapshotOutsideWorkspace, snap.WorkspaceRoot, realRoot)
	}
	target := snap.RelPath
	if target == "" {
		target = snap.Path
	}
	rel, err := resolveSnapshotRelPath(realRoot, target)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(realRoot)
	if err != nil {
		return err
	}
	defer root.Close()

	if !snap.Existed {
		if info, lErr := root.Lstat(rel); lErr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: refusing to delete symlink %s", ErrSnapshotOutsideWorkspace, rel)
			}
		} else if errors.Is(lErr, fs.ErrNotExist) {
			return nil
		} else {
			return lErr
		}
		if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}

	// Ensure parent directories exist inside the root without following symlinks.
	dir := filepath.Dir(rel)
	if dir != "." && dir != "" {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if info, lErr := root.Lstat(rel); lErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: refusing to overwrite symlink %s", ErrSnapshotOutsideWorkspace, rel)
	}
	mode := snap.Mode
	if mode == 0 {
		mode = 0o644
	}
	return root.WriteFile(rel, snap.Content, mode)
}
