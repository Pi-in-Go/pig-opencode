package pigopencode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

type platformVerdicts struct {
	V1 string `json:"v1"`
	V2 string `json:"v2"`
	V3 string `json:"v3"`
}

type pinnedNonShellCase struct {
	Action   string           `json:"action"`
	Resource string           `json:"resource"`
	Darwin   platformVerdicts `json:"darwin"`
	Linux    platformVerdicts `json:"linux"`
	Windows  platformVerdicts `json:"windows"`
}

// TestNonShellPermissionsOracle88Cases pins 88 non-shell tool permission requests
// (`read`, `edit`, `external_directory`, `webfetch`, `subagent`, `skill`, `glob`,
// `grep`, `websearch`, `question`, `todowrite`, `doom_loop`, `mcp_*`) against
// OpenCode v2.4.3's PermissionPolicy across 3 rule sets (wildcards, last-match-wins,
// agent overrides, and `~`/`$HOME` path expansion).
func TestNonShellPermissionsOracle88Cases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "non_shell_perm_88.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []pinnedNonShellCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 80 {
		t.Fatalf("expected >= 80 cases, got %d", len(cases))
	}

	home, _ := os.UserHomeDir()
	expandRes := func(s string) string {
		if s == "$HOME" {
			return home
		}
		if strings.HasPrefix(s, "$HOME/") {
			return filepath.ToSlash(filepath.Join(home, s[len("$HOME/"):]))
		}
		return s
	}

	r1 := []PermissionRule{
		{Permission: "*", Pattern: "*", Action: ActionAllow},
		{Permission: "read", Pattern: "*.env", Action: ActionAsk},
		{Permission: "read", Pattern: "*.env.*", Action: ActionAsk},
		{Permission: "read", Pattern: "*.env.example", Action: ActionAllow},
		{Permission: "read", Pattern: "~/.ssh/*", Action: ActionDeny},
		{Permission: "read", Pattern: "$HOME/.aws/*", Action: ActionDeny},
		{Permission: "edit", Pattern: "*", Action: ActionAllow},
		{Permission: "edit", Pattern: "*.lock", Action: ActionDeny},
		{Permission: "edit", Pattern: "vendor/*", Action: ActionAsk},
		{Permission: "external_directory", Pattern: "*", Action: ActionAsk},
		{Permission: "external_directory", Pattern: "/tmp/*", Action: ActionAllow},
		{Permission: "external_directory", Pattern: "~/.config/*", Action: ActionDeny},
		{Permission: "webfetch", Pattern: "*", Action: ActionAsk},
		{Permission: "webfetch", Pattern: "https://docs.example.com/*", Action: ActionAllow},
		{Permission: "webfetch", Pattern: "https://evil.com/*", Action: ActionDeny},
		{Permission: "subagent", Pattern: "*", Action: ActionAllow},
		{Permission: "subagent", Pattern: "general", Action: ActionAsk},
		{Permission: "subagent", Pattern: "secret-*", Action: ActionDeny},
		{Permission: "skill", Pattern: "*", Action: ActionAllow},
		{Permission: "skill", Pattern: "deploy*", Action: ActionAsk},
		{Permission: "skill", Pattern: "danger", Action: ActionDeny},
		{Permission: "glob", Pattern: "*", Action: ActionAllow},
		{Permission: "grep", Pattern: "*", Action: ActionAllow},
		{Permission: "websearch", Pattern: "*", Action: ActionAsk},
		{Permission: "question", Pattern: "*", Action: ActionAllow},
		{Permission: "todowrite", Pattern: "*", Action: ActionAllow},
		{Permission: "doom_loop", Pattern: "*", Action: ActionAsk},
		{Permission: "mcp_github_*", Pattern: "*", Action: ActionAsk},
		{Permission: "mcp_github_read", Pattern: "*", Action: ActionAllow},
	}

	r2Agent := []PermissionRule{
		{Permission: "edit", Pattern: "*", Action: ActionDeny},
		{Permission: "edit", Pattern: "~/.opencode/plan/*", Action: ActionAllow},
		{Permission: "edit", Pattern: ".opencode/plans/*.md", Action: ActionAllow},
		{Permission: "read", Pattern: "~/.ssh/config", Action: ActionAllow},
		{Permission: "webfetch", Pattern: "https://docs.example.com/*", Action: ActionDeny},
		{Permission: "webfetch", Pattern: "https://api.example.com/*", Action: ActionAllow},
		{Permission: "subagent", Pattern: "*", Action: ActionDeny},
		{Permission: "subagent", Pattern: "explore", Action: ActionAllow},
		{Permission: "skill", Pattern: "danger", Action: ActionAsk},
		{Permission: "websearch", Pattern: "*", Action: ActionAllow},
		{Permission: "question", Pattern: "*", Action: ActionDeny},
	}

	r3 := []PermissionRule{
		{Permission: "*", Pattern: "*", Action: ActionDeny},
		{Permission: "read", Pattern: "src/*", Action: ActionAllow},
		{Permission: "read", Pattern: "src/secret?.txt", Action: ActionDeny},
		{Permission: "read", Pattern: "$HOME/notes/*", Action: ActionAllow},
		{Permission: "edit", Pattern: "src/*.go", Action: ActionAsk},
		{Permission: "edit", Pattern: "src/main.go", Action: ActionAllow},
		{Permission: "external_directory", Pattern: "/var/tmp/*", Action: ActionAsk},
		{Permission: "webfetch", Pattern: "https://example.org", Action: ActionAllow},
		{Permission: "webfetch", Pattern: "https://example.org/*", Action: ActionAllow},
		{Permission: "subagent", Pattern: "explore", Action: ActionAsk},
		{Permission: "skill", Pattern: "opencode", Action: ActionAllow},
		{Permission: "skill", Pattern: "opencode@*", Action: ActionAllow},
		{Permission: "glob", Pattern: "*.go", Action: ActionAllow},
		{Permission: "grep", Pattern: "TODO*", Action: ActionAllow},
		{Permission: "websearch", Pattern: "golang *", Action: ActionAllow},
		{Permission: "mcp_*", Pattern: "*", Action: ActionAsk},
	}

	pe1 := &PermissionEngine{rules: r1}
	pe2 := &PermissionEngine{rules: append(cloneRules(r1), r2Agent...)}
	pe3 := &PermissionEngine{rules: r3}

	for i, tc := range cases {
		res := expandRes(tc.Resource)
		platforms := []struct {
			goos string
			want platformVerdicts
		}{
			{"darwin", tc.Darwin},
			{"linux", tc.Linux},
			{"windows", tc.Windows},
		}
		for _, p := range platforms {
			if got := string(pe1.EvaluateForOS(p.goos, tc.Action, res)); got != p.want.V1 {
				t.Errorf("#%d (%s, %q) [%s r1]: got=%s, want=%s", i, tc.Action, tc.Resource, p.goos, got, p.want.V1)
			}
			if got := string(pe2.EvaluateForOS(p.goos, tc.Action, res)); got != p.want.V2 {
				t.Errorf("#%d (%s, %q) [%s r2]: got=%s, want=%s", i, tc.Action, tc.Resource, p.goos, got, p.want.V2)
			}
			if got := string(pe3.EvaluateForOS(p.goos, tc.Action, res)); got != p.want.V3 {
				t.Errorf("#%d (%s, %q) [%s r3]: got=%s, want=%s", i, tc.Action, tc.Resource, p.goos, got, p.want.V3)
			}
		}
		// Also verify the live runtime.GOOS Evaluate path matches its platform entry.
		var wantLive platformVerdicts
		switch runtime.GOOS {
		case "darwin":
			wantLive = tc.Darwin
		case "windows":
			wantLive = tc.Windows
		default:
			wantLive = tc.Linux
		}
		if got := string(pe1.Evaluate(tc.Action, res)); got != wantLive.V1 {
			t.Errorf("#%d (%s, %q) [live %s r1]: got=%s, want=%s", i, tc.Action, tc.Resource, runtime.GOOS, got, wantLive.V1)
		}
		if got := string(pe2.Evaluate(tc.Action, res)); got != wantLive.V2 {
			t.Errorf("#%d (%s, %q) [live %s r2]: got=%s, want=%s", i, tc.Action, tc.Resource, runtime.GOOS, got, wantLive.V2)
		}
		if got := string(pe3.Evaluate(tc.Action, res)); got != wantLive.V3 {
			t.Errorf("#%d (%s, %q) [live %s r3]: got=%s, want=%s", i, tc.Action, tc.Resource, runtime.GOOS, got, wantLive.V3)
		}
	}
}

// TestNonShellAlwaysSavePatterns verifies what "Allow always" saves for non-shell tools,
// matching OpenCode v2.4.3 (file-access.ts:76,282,370; file-write.ts:76; permission.ts:105-109;
// tool/plugin/{glob,grep,websearch,subagent}.ts; skill.ts:332-334).
func TestNonShellAlwaysSavePatterns(t *testing.T) {
	cases := []struct {
		perm    string
		pattern string
		want    []string
	}{
		{"read", "src/main.go", []string{"*"}},
		{"edit", "src/main.go", []string{"*"}},
		{"write", "src/new.go", []string{"*"}},
		{"patch", "src/main.go", []string{"*"}},
		{"glob", "**/*.go", []string{"*"}},
		{"grep", "TODO", []string{"*"}},
		{"websearch", "golang slices", []string{"*"}},
		{"external_directory", "/tmp/work/*", []string{"/tmp/work/*"}},
		{"external_directory", "*", nil},
		{"webfetch", "https://docs.example.com/guide?a=1", []string{"https://docs.example.com", "https://docs.example.com/*"}},
		{"subagent", "explore", []string{"explore"}},
		{"task", "general", []string{"general"}},
		{"skill", "opencode", []string{"opencode"}},
	}
	for _, tc := range cases {
		got := computeSavePatterns(tc.perm, tc.pattern)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("computeSavePatterns(%q, %q) = %#v, want %#v", tc.perm, tc.pattern, got, tc.want)
		}
	}
}

// TestShellSelectParity verifies OpenCode packages/core/src/shell/select.ts resolution
// and argument selection for bash, zsh, sh, dash, ksh, fish, nu, pwsh, powershell, cmd,
// and Windows Git Bash, plus real unmatched-glob execution under zsh (+o nomatch).
func TestShellSelectParity(t *testing.T) {
	// 1. Arguments per shell (select.ts:173-180).
	argCases := []struct {
		shell string
		cmd   string
		want  []string
	}{
		{"/bin/bash", "echo hi", []string{"-c", "echo hi"}},
		{"/bin/sh", "echo hi", []string{"-c", "echo hi"}},
		{"/bin/dash", "echo hi", []string{"-c", "echo hi"}},
		{"/bin/ksh", "echo hi", []string{"-c", "echo hi"}},
		{"/bin/zsh", "echo *.nomatch", []string{"+o", "nomatch", "-c", "echo *.nomatch"}},
		{`C:\Windows\System32\cmd.exe`, "dir", []string{"/c", "dir"}},
		{`C:\Program Files\PowerShell\7\pwsh.exe`, "Get-Date", []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "Get-Date"}},
		{"powershell.exe", "Get-Date", []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "Get-Date"}},
	}
	for _, tc := range argCases {
		got := ShellSelectArgs(tc.shell, tc.cmd)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ShellSelectArgs(%q) = %#v, want %#v", tc.shell, got, tc.want)
		}
	}

	// 2. fish and nu refused under priority="compat" (select.ts:14-24, 84-86, 123-130).
	unixOpts := func(goos, envShell string) *ShellSelectOptions {
		return &ShellSelectOptions{
			GOOS:     goos,
			HasEnv:   true,
			EnvShell: envShell,
			LookPath: func(name string) (string, error) {
				switch name {
				case "bash":
					return "/usr/bin/bash", nil
				default:
					return "", os.ErrNotExist
				}
			},
			StatFile: func(p string) bool {
				return p == "/usr/bin/fish" || p == "/usr/bin/nu" || p == "/bin/zsh" || p == "/bin/bash" || p == "/bin/sh"
			},
		}
	}
	if got := ShellSelectResolve("compat", "", unixOpts("darwin", "/usr/bin/fish")); got != "/bin/zsh" {
		t.Errorf("darwin fish fallback = %q, want /bin/zsh", got)
	}
	if got := ShellSelectResolve("compat", "", unixOpts("linux", "/usr/bin/fish")); got != "/usr/bin/bash" {
		t.Errorf("linux fish fallback = %q, want /usr/bin/bash", got)
	}
	if got := ShellSelectResolve("compat", "", unixOpts("linux", "/usr/bin/nu")); got != "/usr/bin/bash" {
		t.Errorf("linux nu fallback = %q, want /usr/bin/bash", got)
	}
	// Configured shell takes priority over $SHELL.
	if got := ShellSelectResolve("compat", "/bin/bash", unixOpts("darwin", "/bin/zsh")); got != "/bin/bash" {
		t.Errorf("configured /bin/bash = %q, want /bin/bash", got)
	}
	// Configured incompatible shell is still refused under priority="compat".
	if got := ShellSelectResolve("compat", "/usr/bin/fish", unixOpts("darwin", "/bin/bash")); got != "/bin/zsh" {
		t.Errorf("configured fish under compat = %q, want /bin/zsh", got)
	}
	// Windows Git Bash config + cmd fallback.
	winOpts := &ShellSelectOptions{
		GOOS:       "windows",
		HasEnv:     true,
		EnvComspec: `C:\Windows\System32\cmd.exe`,
		GitBash:    `C:\Program Files\Git\bin\bash.exe`,
		LookPath:   func(string) (string, error) { return "", os.ErrNotExist },
		StatFile: func(p string) bool {
			return p == `C:\Program Files\Git\bin\bash.exe` || p == `C:\Windows\System32\cmd.exe`
		},
	}
	if got := ShellSelectResolve("compat", "bash", winOpts); got != `C:\Program Files\Git\bin\bash.exe` {
		t.Errorf("windows gitbash = %q, want Git bash.exe", got)
	}
	winCmdOnly := &ShellSelectOptions{
		GOOS:       "windows",
		HasEnv:     true,
		EnvComspec: `C:\Windows\System32\cmd.exe`,
		LookPath:   func(string) (string, error) { return "", os.ErrNotExist },
		StatFile:   func(p string) bool { return p == `C:\Windows\System32\cmd.exe` },
	}
	if got := ShellSelectResolve("compat", "", winCmdOnly); got != `C:\Windows\System32\cmd.exe` {
		t.Errorf("windows cmd fallback = %q, want cmd.exe", got)
	}

	// 3. Unmatched glob under zsh runs literally with `+o nomatch` (select.ts:178).
	if runtime.GOOS != "windows" {
		if _, err := os.Stat("/bin/zsh"); err == nil {
			tmp := t.TempDir()
			cmd := buildShellCmdWithShell(context.Background(), "echo __no_such_glob_*__", tmp, "", "/bin/zsh")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("zsh unmatched glob failed with +o nomatch: %v (%s)", err, string(out))
			}
			if strings.TrimSpace(string(out)) != "__no_such_glob_*__" {
				t.Fatalf("zsh unmatched glob output = %q, want __no_such_glob_*__", strings.TrimSpace(string(out)))
			}
		}
	}
}
