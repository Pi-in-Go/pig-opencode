# pig-opencode Component

Single fused Go PiG 1.0.0 (SDK `v0.9.6`) extension porting Anomaly's OpenCode v2.7.0 (`a90d7121ba3a903317386641cd76447a3810ca51`) tool surface, drop-in configuration coexistence, real child-session subagents, MCP/provider registration, agent modes, Code Mode `fetch()`, and slash commands.

## Surface

- **Default Wire Tools (11)**: `edit`, `execute`, `glob`, `grep`, `question`, `read`, `shell`, `skill`, `subagent`, `websearch`, `write` — each matching the pinned `opencode` v2.7.0 schema — plus `patch` and `todowrite`. Web fetching moved into Code Mode `fetch()` under the `webfetch` permission, and `opencode:///api/...` routes are gated by the `opencode_api` permission.
- **Drop-In `opencode.json` Coexistence**: Reads user (`~/.config/opencode/opencode.json`) and project (`opencode.json`, `.opencode/`) JSONC configuration, v1/v2 permission rules, instructions (`AGENTS.md`, `CLAUDE.md`), custom agents, custom providers, and MCP server definitions read-only without mutating upstream files.
- **Agents, Modes & Real Subagents**: `build` (default full-access), `plan` (read-only with Plan-directory enforcement and `opencode_api` deny), `explore` (codebase search with `execute` allowed), and `general` (general-purpose subagent that can spawn child subagents; default nesting depth 2) backed by PiG `CreateAgentSession`, plus custom agents from `.opencode/agents/`.
- **Slash Commands**: `/new`, `/clear`, `/compact`, `/agent`, `/build`, `/plan`, `/models`, `/themes`, `/thinking`, `/sessions`, `/resume`, `/status`, `/diff`, `/find`, `/copy`, `/share`, `/undo`, `/redo`, `/init`, `/help`, `/export`, `/exit`, plus custom commands from `.opencode/commands/`.

## Verification

Validated via `go test ./...`, PiG package/extension validation (`pig package validate`, `pig install --validate-only`), VT100 PTY interactive TUI suites, and upstream schema/behavior diffing against pinned `opencode` v2.7.0.
