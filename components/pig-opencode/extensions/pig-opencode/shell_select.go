package pigopencode

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Faithful port of OpenCode v2.4.3 packages/core/src/shell/select.ts.

type shellMeta struct {
	deny  bool
	login bool
	ps    bool
}

// shellSelectMeta mirrors packages/core/src/shell/select.ts:14-24.
var shellSelectMeta = map[string]shellMeta{
	"bash":       {login: true},
	"dash":       {login: true},
	"fish":       {deny: true, login: true},
	"ksh":        {login: true},
	"nu":         {deny: true},
	"powershell": {ps: true},
	"pwsh":       {ps: true},
	"sh":         {login: true},
	"zsh":        {login: true},
}

// ShellSelectOptions mirrors packages/core/src/shell/select.ts:32-35.
type ShellSelectOptions struct {
	GitBash string
	// Env hooks for deterministic testing across OSes and environments.
	GOOS       string
	EnvShell   string
	EnvComspec string
	HasEnv     bool
	LookPath   func(string) (string, error)
	StatFile   func(string) bool
}

func (o *ShellSelectOptions) goos() string {
	if o != nil && o.GOOS != "" {
		return o.GOOS
	}
	return runtime.GOOS
}

func (o *ShellSelectOptions) envShell() string {
	if o != nil && o.HasEnv {
		return o.EnvShell
	}
	return os.Getenv("SHELL")
}

func (o *ShellSelectOptions) envComspec() string {
	if o != nil && o.HasEnv {
		return o.EnvComspec
	}
	return os.Getenv("COMSPEC")
}

func (o *ShellSelectOptions) findExecutable(name string) string {
	if name == "" {
		return ""
	}
	if o != nil && o.LookPath != nil {
		if p, err := o.LookPath(name); err == nil {
			return p
		}
		return ""
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func (o *ShellSelectOptions) isFile(p string) bool {
	if p == "" {
		return false
	}
	if o != nil && o.StatFile != nil {
		return o.StatFile(p)
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ShellSelectCompatible mirrors packages/core/src/shell/select.ts:84-86.
func ShellSelectCompatible(file string) bool {
	return !shellSelectMeta[ShellSelectName(file)].deny
}

// ShellSelectArgs mirrors packages/core/src/shell/select.ts:173-180.
func ShellSelectArgs(file, command string) []string {
	n := ShellSelectName(file)
	if n == "cmd" {
		return []string{"/c", command}
	}
	if ShellSelectIsPS(file) {
		return []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command}
	}
	// zsh aborts the whole line on an unmatched glob; pass it through literally as bash does.
	if n == "zsh" {
		return []string{"+o", "nomatch", "-c", command}
	}
	return []string{"-c", command}
}

func shellSelectWindowsPath(file string) string {
	return strings.ReplaceAll(file, "/", "\\")
}

func shellSelectIsRooted(file string, isWin bool) bool {
	if isWin {
		w := shellSelectWindowsPath(file)
		return strings.HasPrefix(w, `\\`) || (len(w) >= 3 && ((w[0] >= 'A' && w[0] <= 'Z') || (w[0] >= 'a' && w[0] <= 'z')) && w[1] == ':' && w[2] == '\\') || strings.HasPrefix(file, "/")
	}
	return strings.HasPrefix(file, "/")
}

func shellSelectGitBash(opts *ShellSelectOptions) string {
	if opts.goos() != "windows" {
		return ""
	}
	if opts != nil && opts.GitBash != "" {
		return opts.GitBash
	}
	git := opts.findExecutable("git")
	if git == "" {
		return ""
	}
	// packages/core/src/shell/select.ts:137: path.join(git, "..", "..", "bin", "bash.exe")
	norm := strings.ReplaceAll(git, "\\", "/")
	cand := filepath.Clean(filepath.Join(norm, "..", "..", "bin", "bash.exe"))
	if opts.isFile(cand) {
		return cand
	}
	return ""
}

func shellSelectFull(file string, opts *ShellSelectOptions) string {
	if opts.goos() != "windows" {
		return file
	}
	shell := shellSelectWindowsPath(file)
	dir := shell
	if idx := strings.LastIndexByte(shell, '\\'); idx >= 0 {
		dir = shell[:idx]
	} else {
		dir = "."
	}
	if dir != "." {
		if strings.HasPrefix(file, "/") && ShellSelectName(file) == "bash" {
			if gb := shellSelectGitBash(opts); gb != "" {
				return gb
			}
		}
		return shell
	}
	if ShellSelectName(shell) == "bash" {
		if gb := shellSelectGitBash(opts); gb != "" {
			return gb
		}
		if p := opts.findExecutable(shell); p != "" {
			return p
		}
		return shell
	}
	if p := opts.findExecutable(shell); p != "" {
		return p
	}
	return shell
}

func shellSelectExecutable(file string, opts *ShellSelectOptions) string {
	shell := shellSelectFull(file, opts)
	isWin := opts.goos() == "windows"
	if shellSelectIsRooted(shell, isWin) {
		if opts.isFile(shell) {
			return shell
		}
		return ""
	}
	return opts.findExecutable(shell)
}

func shellSelectWin(opts *ShellSelectOptions) []string {
	comspec := opts.envComspec()
	if comspec == "" {
		comspec = "cmd.exe"
	}
	raw := []string{
		opts.findExecutable("pwsh"),
		opts.findExecutable("powershell"),
		shellSelectGitBash(opts),
		comspec,
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, item := range raw {
		if item == "" {
			continue
		}
		f := shellSelectFull(item, opts)
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func shellSelectFallback(opts *ShellSelectOptions) string {
	if opts.goos() == "darwin" {
		return "/bin/zsh"
	}
	if bash := opts.findExecutable("bash"); bash != "" {
		return bash
	}
	return "/bin/sh"
}

func shellSelectPick(file string, compatibleOnly bool, opts *ShellSelectOptions) string {
	if file != "" && (!compatibleOnly || ShellSelectCompatible(file)) {
		if sh := shellSelectExecutable(file, opts); sh != "" {
			return sh
		}
	}
	if opts.goos() == "windows" {
		if list := shellSelectWin(opts); len(list) > 0 {
			return list[0]
		}
		return "cmd.exe"
	}
	return shellSelectFallback(opts)
}

// ShellSelectResolve mirrors packages/core/src/shell/select.ts:190-200.
// priority is "compat" (refuses fish/nu, used by ShellTool) or "config".
func ShellSelectResolve(priority, configShell string, opts *ShellSelectOptions) string {
	compatOnly := priority == "compat"
	if strings.TrimSpace(configShell) != "" {
		return shellSelectPick(strings.TrimSpace(configShell), compatOnly, opts)
	}
	if opts != nil && opts.GitBash != "" {
		return shellSelectPick(opts.envShell(), compatOnly, opts)
	}
	return shellSelectPick(opts.envShell(), compatOnly, opts)
}

func resolveShellForConfig(cfg *OpenCodeConfig) string {
	configShell := ""
	if cfg != nil {
		configShell = strings.TrimSpace(cfg.Shell)
	}
	opts := &ShellSelectOptions{
		GitBash: os.Getenv("OPENCODE_GIT_BASH_PATH"),
	}
	return ShellSelectResolve("compat", configShell, opts)
}
