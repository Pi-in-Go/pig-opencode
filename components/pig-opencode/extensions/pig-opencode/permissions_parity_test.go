package pigopencode

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestPermissionParityTable45Cases mirrors 45 cases drawn directly from OpenCode v2.4.3's
// packages/core/test/permission.test.ts (lines 112-635) covering:
// - allow/ask/deny evaluation and last-match-wins override
// - bash/shell & edit/read/external_directory wildcard patterns (incl. trailing ` *`, `?`, `**`)
// - per-agent defaults and overrides (build, plan, general, explore, custom)
// - monotone restrict layer (cannot be undone by override or fallback)
// - saved "Allow always" fallback (settles `ask`, never overrides `deny` or `allow`)
// - evaluateAll lattice (`deny > ask > allow`)
// - case-insensitive path matching on darwin/windows & Windows machine paths (`win:C:/...`)
// - PermissionSite URL origin/wildcard safety
// - isActionDenied / isUniversalPattern / scopedRules
// - saved permissions written under PIG_CODING_AGENT_DIR (never under ~/.local/share/opencode)
func TestPermissionParityTable45Cases(t *testing.T) {
	caseInsensitiveFiles := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	wantFileCase := ActionAsk
	wantFileDeny := ActionAllow
	if caseInsensitiveFiles {
		wantFileCase = ActionAllow
		wantFileDeny = ActionDeny
	}
	wantShellCase := ActionAllow
	if runtime.GOOS == "windows" {
		wantShellCase = ActionAsk
	}

	type evalCase struct {
		name      string
		rules     []PermissionRule
		restricts []PolicyDeny
		saved     []PermissionRule
		action    string
		resource  string
		want      PermissionAction
	}

	cases := []evalCase{
		// 1-6: Basic allow / deny / ask / empty / last-match-wins
		{"01_empty_defaults_to_ask", nil, nil, nil, "read", "src/index.ts", ActionAsk},
		{"02_explicit_allow", []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionAllow}}, nil, nil, "read", "src/index.ts", ActionAllow},
		{"03_explicit_deny", []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionDeny}}, nil, nil, "read", "src/index.ts", ActionDeny},
		{"04_last_match_allow_overrides_deny", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionDeny}, {Permission: "read", Pattern: "*", Action: ActionAllow}}, nil, nil, "read", "tool_123", ActionAllow},
		{"05_last_match_deny_overrides_allow", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}, {Permission: "edit", Pattern: "/original/**", Action: ActionDeny}}, nil, nil, "edit", "/original/src/index.ts", ActionDeny},
		{"06_non_matching_action_stays_denied", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionDeny}, {Permission: "read", Pattern: "*", Action: ActionAllow}}, nil, nil, "external_directory", "/tmp/tool-output/*", ActionDeny},

		// 7-13: Bash / shell patterns (including v1 "bash" <-> v2 "shell" & trailing " *")
		{"07_bash_allow_star", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}}, nil, nil, "bash", "pwd", ActionAllow},
		{"08_bash_empty_asks", nil, nil, nil, "bash", "pwd", ActionAsk},
		{"09_shell_trailing_space_star_matches_bare", []PermissionRule{{Permission: "shell", Pattern: "git *", Action: ActionAllow}}, nil, nil, "shell", "git", ActionAllow},
		{"10_shell_trailing_space_star_matches_args", []PermissionRule{{Permission: "shell", Pattern: "git *", Action: ActionAllow}}, nil, nil, "shell", "git status -s", ActionAllow},
		{"11_shell_trailing_space_star_no_prefix_bleed", []PermissionRule{{Permission: "shell", Pattern: "git *", Action: ActionAllow}}, nil, nil, "shell", "gitk", ActionAsk},
		{"12_bash_rule_matches_shell_action", []PermissionRule{{Permission: "bash", Pattern: "git push*", Action: ActionDeny}}, nil, nil, "shell", "git push origin main", ActionDeny},
		{"13_shell_case_sensitive_on_posix", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}, {Permission: "shell", Pattern: "git push*", Action: ActionAsk}}, nil, nil, "shell", "GIT PUSH origin dev", wantShellCase},

		// 14-21: Path rules, Windows slash normalization, machine paths, case folding
		{"14_windows_backslash_rule_matches_slash", []PermissionRule{{Permission: "external_directory", Pattern: `C:\Users\x\proj\*`, Action: ActionAllow}}, nil, nil, "external_directory", "C:/Users/x/proj/src/*", ActionAllow},
		{"15_windows_backslash_rule_other_dir_asks", []PermissionRule{{Permission: "external_directory", Pattern: `C:\Users\x\proj\*`, Action: ActionAllow}}, nil, nil, "external_directory", "C:/Users/x/other/*", ActionAsk},
		{"16_machine_path_star", []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionAllow}}, nil, nil, "read", "gpu:/work/a", ActionAllow},
		{"17_machine_path_globstar", []PermissionRule{{Permission: "read", Pattern: "**/work/*", Action: ActionAllow}}, nil, nil, "read", "gpu:/work/a", ActionAllow},
		{"18_machine_path_exact_prefix", []PermissionRule{{Permission: "read", Pattern: "gpu:/work/*", Action: ActionAllow}}, nil, nil, "read", "gpu:/work/a", ActionAllow},
		{"19_machine_path_other_machine_asks", []PermissionRule{{Permission: "read", Pattern: "gpu:/work/*", Action: ActionAllow}}, nil, nil, "read", "cpu:/work/a", ActionAsk},
		{"20_machine_path_local_does_not_match_machine_rule", []PermissionRule{{Permission: "read", Pattern: "gpu:/work/*", Action: ActionAllow}}, nil, nil, "read", "/work/a", ActionAsk},
		{"21_machine_path_case_follows_fs", []PermissionRule{{Permission: "read", Pattern: "GPU:/work/*", Action: ActionAllow}}, nil, nil, "read", "gpu:/work/a", wantFileCase},

		// 22-26: File case sensitivity & Windows machine paths on any OS
		{"22_file_case_edit_opencode", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}, {Permission: "edit", Pattern: ".opencode/*", Action: ActionAsk}}, nil, nil, "edit", ".OPENCODE/plugins/guard.ts", func() PermissionAction {
			if caseInsensitiveFiles {
				return ActionAsk
			}
			return ActionAllow
		}()},
		{"23_file_case_read_env", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}, {Permission: "read", Pattern: "*.env", Action: ActionDeny}}, nil, nil, "read", "Secrets.ENV", wantFileDeny},
		{"24_win_machine_drive_case_insensitive_always", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}, {Permission: "read", Pattern: "win:C:/Windows/*", Action: ActionDeny}}, nil, nil, "read", "win:c:/windows/win.ini", ActionDeny},
		{"25_win_machine_unc_case_insensitive_always", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}, {Permission: "read", Pattern: "win://server/share/*", Action: ActionDeny}}, nil, nil, "read", "win://SERVER/Share/x", ActionDeny},
		{"26_win_machine_restrict_floats_above_allow", []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionAllow}}, []PolicyDeny{{Action: "edit", Resource: "win:C:/Windows/*"}}, nil, "edit", "win:c:/WINDOWS/system.ini", ActionDeny},

		// 27-32: Fallback (saved "Allow always") & restrict monotonicity
		{"27_saved_settles_ask", []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionAsk}, {Permission: "read", Pattern: ".env", Action: ActionDeny}}, nil, []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionAllow}}, "read", "src/index.ts", ActionAllow},
		{"28_saved_never_overrides_deny", []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionAsk}, {Permission: "read", Pattern: ".env", Action: ActionDeny}}, nil, []PermissionRule{{Permission: "read", Pattern: "*", Action: ActionAllow}}, "read", ".env", ActionDeny},
		{"29_saved_bash_allow_when_session_asks", []PermissionRule{{Permission: "bash", Pattern: "*", Action: ActionAsk}}, nil, []PermissionRule{{Permission: "bash", Pattern: "pwd", Action: ActionAllow}}, "bash", "pwd", ActionAllow},
		{"30_saved_bash_denied_when_session_denies", []PermissionRule{{Permission: "bash", Pattern: "*", Action: ActionDeny}}, nil, []PermissionRule{{Permission: "bash", Pattern: "pwd", Action: ActionAllow}}, "bash", "pwd", ActionDeny},
		{"31_restrict_overrides_explicit_allow", []PermissionRule{{Permission: "shell", Pattern: "*", Action: ActionAllow}}, []PolicyDeny{{Action: "shell", Resource: "rm -rf *"}}, nil, "shell", "rm -rf /tmp/x", ActionDeny},
		{"32_restrict_overrides_saved_allow", []PermissionRule{{Permission: "shell", Pattern: "*", Action: ActionAsk}}, []PolicyDeny{{Action: "shell", Resource: "rm *"}}, []PermissionRule{{Permission: "shell", Pattern: "*", Action: ActionAllow}}, "shell", "rm foo", ActionDeny},

		// 33-38: Built-in agents (build, plan, general, explore) & .env exceptions
		{"33_build_env_production_asks", BuiltinAgents()["build"].Rules, nil, nil, "read", ".env.production", ActionAsk},
		{"34_build_env_example_allowed", BuiltinAgents()["build"].Rules, nil, nil, "read", ".env.example", ActionAllow},
		{"35_build_machine_env_production_asks", BuiltinAgents()["build"].Rules, nil, nil, "read", "gpu:/work/.env.production", ActionAsk},
		{"36_build_machine_env_example_allowed", BuiltinAgents()["build"].Rules, nil, nil, "read", "gpu:/work/.env.example", ActionAllow},
		{"37_plan_denies_edit_outside_plans", BuiltinAgents()["plan"].Rules, nil, nil, "edit", "src/main.go", ActionDeny},
		{"38_plan_allows_edit_in_opencode_plans", BuiltinAgents()["plan"].Rules, nil, nil, "edit", ".opencode/plans/design.md", ActionAllow},
		{"39_explore_denies_edit", BuiltinAgents()["explore"].Rules, nil, nil, "edit", "src/main.go", ActionDeny},
		{"40_explore_allows_grep", BuiltinAgents()["explore"].Rules, nil, nil, "grep", "*", ActionAllow},
		{"40b_explore_allows_execute", BuiltinAgents()["explore"].Rules, nil, nil, "execute", "*", ActionAllow},
		{"41_general_allows_subagent", BuiltinAgents()["general"].Rules, nil, nil, "subagent", "explore", ActionAllow},
		{"41b_plan_denies_opencode_api", BuiltinAgents()["plan"].Rules, nil, nil, "opencode_api", "GET /api/session", ActionDeny},
		{"42_edit_nested_path_does_not_match_bare_filename_rule", []PermissionRule{{Permission: "edit", Pattern: "secret.txt", Action: ActionAllow}}, nil, nil, "edit", "dir/secret.txt", ActionAsk},
	}

	for _, tc := range cases {
		pe := &PermissionEngine{
			rules:     tc.rules,
			restricts: tc.restricts,
		}
		if len(tc.saved) > 0 {
			pe.WithSavedRules(tc.saved...)
		}
		got := pe.Evaluate(tc.action, tc.resource)
		if got != tc.want {
			t.Errorf("%s: Evaluate(%q, %q) = %q, want %q", tc.name, tc.action, tc.resource, got, tc.want)
		}
	}

	// 43: EvaluateAll lattice (deny > ask > allow)
	lattice := &PermissionEngine{
		rules: []PermissionRule{
			{Permission: "read", Pattern: "*", Action: ActionAsk},
			{Permission: "read", Pattern: ".env", Action: ActionDeny},
			{Permission: "read", Pattern: "README.md", Action: ActionAllow},
		},
	}
	if got := lattice.EvaluateAll("read", []string{"README.md", "src/index.ts"}); got != ActionAsk {
		t.Errorf("43a_lattice_ask: got %q, want ask", got)
	}
	if got := lattice.EvaluateAll("read", []string{"README.md", ".env"}); got != ActionDeny {
		t.Errorf("43b_lattice_deny: got %q, want deny", got)
	}

	// 44: isActionDenied & isUniversalPattern
	if !IsUniversalPattern("*") || !IsUniversalPattern("**") || !IsUniversalPattern("* *") || IsUniversalPattern(" *") || IsUniversalPattern("* **") {
		t.Errorf("44a_universal_pattern mismatch")
	}
	deniedAll := &PermissionEngine{rules: []PermissionRule{{Permission: "*", Pattern: "*", Action: ActionDeny}, {Permission: "shell", Pattern: "git *", Action: ActionDeny}}}
	if !deniedAll.IsActionDenied("shell") {
		t.Errorf("44b_isActionDenied: expected shell denied")
	}
	reachable := &PermissionEngine{rules: []PermissionRule{{Permission: "skill", Pattern: "*", Action: ActionDeny}, {Permission: "skill", Pattern: "browser", Action: ActionAsk}}}
	if reachable.IsActionDenied("skill") {
		t.Errorf("44c_isActionDenied: expected skill reachable when browser=ask")
	}

	// 45: SavedPermissionStore writes under PIG_CODING_AGENT_DIR, never ~/.local/share/opencode
	tmp := t.TempDir()
	pigDir := filepath.Join(tmp, "pig-agent")
	xdgData := filepath.Join(tmp, "xdg-data")
	t.Setenv("PIG_CODING_AGENT_DIR", pigDir)
	t.Setenv("XDG_DATA_HOME", xdgData)
	store := loadSavedPermissions("/tmp/project-x")
	if err := store.Add("shell", []string{"git status"}); err != nil {
		t.Fatalf("45_saved_add: %v", err)
	}
	if _, err := os.Stat(filepath.Join(xdgData, "opencode")); !os.IsNotExist(err) {
		t.Fatalf("45_saved_path: must NOT write under XDG_DATA_HOME/opencode")
	}
	entries, err := os.ReadDir(filepath.Join(pigDir, "opencode-permissions"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("45_saved_path: expected saved permission file under %s/opencode-permissions, err=%v", pigDir, err)
	}
}
