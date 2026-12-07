package pigopencode

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

type pinnedShellCase struct {
	Cmd       string   `json:"cmd"`
	Resources []string `json:"resources"`
	Dirs      []string `json:"dirs"`
	Opaque    bool     `json:"opaque"`
	Reason    string   `json:"reason,omitempty"`
	V1        string   `json:"v1"`
	V2        string   `json:"v2"`
	V3        string   `json:"v3"`
}

// TestShellOracle218Cases pins 218 POSIX shell commands against OpenCode v2.4.3's
// ShellParse.scan + PermissionPolicy (packages/core/src/shell/{scan,parse,permissions}.ts)
// across three rule sets, checking parsed resources, directories, opacity, and verdicts.
func TestShellOracle218Cases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "shell_oracle_218.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []pinnedShellCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 200 {
		t.Fatalf("expected >= 200 pinned cases, got %d", len(cases))
	}

	home, _ := os.UserHomeDir()
	expandHome := func(s string) string {
		if s == "$HOME" {
			return home
		}
		if strings.HasPrefix(s, "$HOME/") {
			return filepath.Join(home, s[len("$HOME/"):])
		}
		return s
	}

	pe1 := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAsk},
		{Permission: "shell", Pattern: "git status*", Action: ActionAllow},
		{Permission: "shell", Pattern: "git diff*", Action: ActionAllow},
		{Permission: "shell", Pattern: "echo *", Action: ActionAllow},
		{Permission: "shell", Pattern: "ls *", Action: ActionAllow},
		{Permission: "shell", Pattern: "rm *", Action: ActionDeny},
	}}
	pe2 := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAllow},
		{Permission: "shell", Pattern: "rm *", Action: ActionDeny},
	}}
	pe3 := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAsk},
		{Permission: "shell", Pattern: "git status*", Action: ActionAllow},
		{Permission: "shell", Pattern: "echo *", Action: ActionAllow},
		{Permission: "shell", Pattern: "ls *", Action: ActionAllow},
	}}

	for i, tc := range cases {
		scan := ScanShellCommandForShell(tc.Cmd, "/bin/sh", "/project")
		if scan.Opaque != tc.Opaque {
			t.Errorf("#%d %q: opaque=%v (%s), want %v (%s)", i, tc.Cmd, scan.Opaque, scan.Reason, tc.Opaque, tc.Reason)
		}
		gotRes := scan.Commands
		if gotRes == nil {
			gotRes = []string{}
		}
		wantRes := tc.Resources
		if wantRes == nil {
			wantRes = []string{}
		}
		if !reflect.DeepEqual(gotRes, wantRes) {
			t.Errorf("#%d %q:\n  got  resources=%#v\n  want resources=%#v", i, tc.Cmd, gotRes, wantRes)
		}
		gotDirs := scan.Directories
		if gotDirs == nil {
			gotDirs = []string{}
		}
		wantDirs := make([]string, len(tc.Dirs))
		for j, d := range tc.Dirs {
			wantDirs[j] = expandHome(d)
		}
		if !reflect.DeepEqual(gotDirs, wantDirs) {
			t.Errorf("#%d %q:\n  got  dirs=%#v\n  want dirs=%#v", i, tc.Cmd, gotDirs, wantDirs)
		}
		if v1, _ := pe1.EvaluateShellCommandForShell(tc.Cmd, "/bin/sh", "/project"); string(v1) != tc.V1 {
			t.Errorf("#%d %q [r1]: verdict=%q, want %q", i, tc.Cmd, v1, tc.V1)
		}
		if v2, _ := pe2.EvaluateShellCommandForShell(tc.Cmd, "/bin/sh", "/project"); string(v2) != tc.V2 {
			t.Errorf("#%d %q [r2]: verdict=%q, want %q", i, tc.Cmd, v2, tc.V2)
		}
		if v3, _ := pe3.EvaluateShellCommandForShell(tc.Cmd, "/bin/sh", "/project"); string(v3) != tc.V3 {
			t.Errorf("#%d %q [r3]: verdict=%q, want %q", i, tc.Cmd, v3, tc.V3)
		}
	}
}

// TestShellSavePatterns10Cases pins 10 shell commands' `save` patterns against
// OpenCode v2.4.3's ShellParse.scan (packages/core/src/shell/parse.ts:29-168, 239-259, 648-654).
func TestShellSavePatterns10Cases(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{"git status --short", []string{"git status *"}},
		{"git stash pop", []string{"git stash pop *"}},
		{"docker compose up -d", []string{"docker compose up *"}},
		{"npm run build", []string{"npm run build *"}},
		{"rm -rf /tmp/foo", []string{"rm *"}},
		{"kubectl rollout restart deploy/web", []string{"kubectl rollout restart *"}},
		{"aws s3 cp a b", []string{"aws s3 cp *"}},
		{"git status && npm run test && echo done", []string{"git status *", "npm run test *", "echo *"}},
		{"> out.txt", []string{"> *"}},
		{"python -m pytest tests/", []string{"python -m *"}},
	}
	for _, tc := range cases {
		got := ComputeShellSavePatterns(tc.cmd, "/bin/sh", "/project")
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("save(%q) = %#v, want %#v", tc.cmd, got, tc.want)
		}
	}
	// Opaque command must not produce any save pattern (shell/permissions.ts:38-41).
	if got := ComputeShellSavePatterns("echo 'unterminated", "/bin/sh", "/project"); len(got) != 0 {
		t.Errorf("opaque save = %#v, want empty", got)
	}
}

// TestPowerShellOracle10Cases pins 10 PowerShell commands against OpenCode v2.4.3's
// ShellScan.scanPowerShell + ShellParse.scan (packages/core/src/shell/scan.ts:1838-2585).
func TestPowerShellOracle10Cases(t *testing.T) {
	pe := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAsk},
		{Permission: "shell", Pattern: "Write-Host *", Action: ActionAllow},
		{Permission: "shell", Pattern: "Get-ChildItem*", Action: ActionAllow},
		{Permission: "shell", Pattern: "git status*", Action: ActionAllow},
		{Permission: "shell", Pattern: "Remove-Item *", Action: ActionDeny},
	}}

	cases := []struct {
		cmd       string
		resources []string
		save      []string
		dirs      []string
		verdict   PermissionAction
	}{
		{
			cmd:       "Get-ChildItem | Remove-Item -Recurse -Force",
			resources: []string{"Get-ChildItem", "Remove-Item -Recurse -Force"},
			save:      []string{"Get-ChildItem *", "Remove-Item *"},
			dirs:      []string{},
			verdict:   ActionDeny,
		},
		{
			cmd:       `Write-Host "$(Remove-Item x)"`,
			resources: []string{`Write-Host "$(Remove-Item x)"`, "Remove-Item x"},
			save:      []string{"Write-Host *", "Remove-Item *"},
			dirs:      []string{},
			verdict:   ActionDeny,
		},
		{
			cmd:       `Write-Host '$(Remove-Item x)'`,
			resources: []string{`Write-Host '$(Remove-Item x)'`},
			save:      []string{"Write-Host *"},
			dirs:      []string{},
			verdict:   ActionAllow,
		},
		{
			cmd:       "& { Remove-Item x }",
			resources: []string{"& { Remove-Item x }", "Remove-Item x"},
			save:      []string{"& { Remove-Item x } *", "Remove-Item *"},
			dirs:      []string{},
			verdict:   ActionDeny,
		},
		{
			cmd:       ". ./script.ps1; Remove-Item x",
			resources: []string{". ./script.ps1", "Remove-Item x"},
			save:      []string{". ./script.ps1 *", "Remove-Item *"},
			dirs:      []string{},
			verdict:   ActionDeny,
		},
		{
			cmd:       `Set-Location C:\Windows; Get-ChildItem`,
			resources: []string{"Get-ChildItem"},
			save:      []string{"Get-ChildItem *"},
			dirs:      []string{`C:\Windows`},
			verdict:   ActionAllow,
		},
		{
			cmd:       "git status # && Remove-Item x",
			resources: []string{"git status"},
			save:      []string{"git status *"},
			dirs:      []string{},
			verdict:   ActionAllow,
		},
		{
			cmd:       "git status <# comment #> ; Remove-Item x",
			resources: []string{"git status", "Remove-Item x"},
			save:      []string{"git status *", "Remove-Item *"},
			dirs:      []string{},
			verdict:   ActionDeny,
		},
		{
			cmd:       "Write-Host @\"\n$(Remove-Item x)\n\"@",
			resources: []string{"Write-Host @\"\n$(Remove-Item x)\n\"@", "Remove-Item x"},
			save:      []string{"Write-Host *", "Remove-Item *"},
			dirs:      []string{},
			verdict:   ActionDeny,
		},
		{
			cmd:       `[System.IO.File]::Delete("x")`,
			resources: []string{`[System.IO.File]::Delete("x")`},
			save:      []string{`[System.IO.File]::Delete(*`},
			dirs:      []string{},
			verdict:   ActionAsk,
		},
	}

	for i, tc := range cases {
		scan := ScanShellCommandForShell(tc.cmd, "powershell.exe", `C:\project`)
		if scan.Opaque {
			t.Errorf("#%d %q: unexpected opaque (%s)", i, tc.cmd, scan.Reason)
		}
		gotRes := scan.Commands
		if gotRes == nil {
			gotRes = []string{}
		}
		if !reflect.DeepEqual(gotRes, tc.resources) {
			t.Errorf("#%d %q: resources=%#v, want %#v", i, tc.cmd, gotRes, tc.resources)
		}
		gotSave := scan.Save
		if gotSave == nil {
			gotSave = []string{}
		}
		if !reflect.DeepEqual(gotSave, tc.save) {
			t.Errorf("#%d %q: save=%#v, want %#v", i, tc.cmd, gotSave, tc.save)
		}
		gotDirs := scan.Directories
		if gotDirs == nil {
			gotDirs = []string{}
		}
		if !reflect.DeepEqual(gotDirs, tc.dirs) {
			t.Errorf("#%d %q: dirs=%#v, want %#v", i, tc.cmd, gotDirs, tc.dirs)
		}
		gotV, _ := pe.EvaluateShellCommandForShell(tc.cmd, "powershell.exe", `C:\project`)
		if gotV != tc.verdict {
			t.Errorf("#%d %q: verdict=%q, want %q", i, tc.cmd, gotV, tc.verdict)
		}
	}
}

// TestOpaqueShellHandling verifies OpenCode packages/core/src/shell/permissions.ts:32-41:
//   - With a shell deny rule: Check returns *ShellUnverifiableError.
//   - Without a shell deny rule: Check requests external_directory: * and evaluates raw shell command.
func TestOpaqueShellHandling(t *testing.T) {
	opaqueCmd := "echo 'unterminated"

	peWithDeny := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAllow},
		{Permission: "shell", Pattern: "rm *", Action: ActionDeny},
	}}
	err := peWithDeny.Check(sdk.Context{}, "shell", opaqueCmd, "build")
	var unv *ShellUnverifiableError
	if !errors.As(err, &unv) {
		t.Fatalf("expected *ShellUnverifiableError when deny rule exists, got %T: %v", err, err)
	}
	if unv.Reason != "unterminated-quote" {
		t.Fatalf("expected reason unterminated-quote, got %q", unv.Reason)
	}

	// Without a shell deny rule, external_directory: * is checked first.
	peNoDenyExtDenied := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAllow},
		{Permission: "external_directory", Pattern: "*", Action: ActionDeny},
	}}
	err = peNoDenyExtDenied.Check(sdk.Context{}, "shell", opaqueCmd, "build")
	if err == nil || !strings.Contains(err.Error(), "external_directory") {
		t.Fatalf("expected external_directory denial on opaque command without shell deny, got %v", err)
	}

	// Without a shell deny rule and with external_directory: * allowed, raw command is allowed if shell * allows.
	peNoDenyAllAllow := &PermissionEngine{rules: []PermissionRule{
		{Permission: "shell", Pattern: "*", Action: ActionAllow},
		{Permission: "external_directory", Pattern: "*", Action: ActionAllow},
	}}
	if err := peNoDenyAllAllow.Check(sdk.Context{}, "shell", opaqueCmd, "build"); err != nil {
		t.Fatalf("expected allow when no shell deny and external_directory:* allowed, got %v", err)
	}
}
