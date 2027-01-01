<p align="center">
  <img src="https://raw.githubusercontent.com/Pi-in-Go/pig-opencode/main/assets/card.webp" alt="pig-opencode — PiG Piglet" width="100%">
</p>

# pig-opencode

An unofficial single-binary fused Go homage to Anomaly's [OpenCode](https://github.com/anomalyco/opencode) v2.7.0 (commit `a90d7121ba3a903317386641cd76447a3810ca51`) built on PiG 1.0.0 (SDK `v0.9.6`). Not affiliated with or endorsed by Anomaly.

## Highlights

- **OpenCode v2.7.0 11-tool wire surface**: `edit`, `execute`, `glob`, `grep`, `question`, `read`, `shell`, `skill`, `subagent`, `websearch`, and `write` — plus `patch` and `todowrite` — with zero PiG built-in tools exposed. Standalone `webfetch` moved into Code Mode `fetch()` under the `webfetch` permission.
- **Drop-in read-only coexistence**: Reads `~/.config/opencode/opencode.json` (JSONC, v1 `permission` maps & v2 `permissions` arrays, `mcp` servers, and `providers`), project `opencode.json`, `.opencode/agents/`, `.opencode/commands/`, `~/.local/share/opencode/opencode.db` (read-only via optional `sqlite3` CLI; degrades cleanly to local sessions if `sqlite3` is absent), and `AGENTS.md` / `CLAUDE.md` without mutating upstream files.
- **Agents, Modes & Real Subagents**: `build`, `plan`, `explore`, and `general` agents with mode-aware tool permissions, Plan-directory enforcement, default subagent nesting depth 2, and real child-session `subagent` execution via PiG `CreateAgentSession`.
- **Code Mode & Permissions**: `execute` runs JavaScript with permission-checked `fetch()` (HTTP and curated `opencode:///api/...` routes gated by `opencode_api`), real Go-backed `tools.opencode.*` operations, and graduated v2.7.0 features enabled by default.
- **Rich Slash Commands**: `/new`, `/clear`, `/compact`, `/agent`, `/build`, `/plan`, `/models`, `/themes`, `/thinking`, `/sessions`, `/resume`, `/status`, `/diff`, `/find`, `/copy`, `/share`, `/undo`, `/redo`, `/init`, `/help`, `/export`, `/exit`, `/btw` (alias `/side`), plus custom `.opencode/commands/`.
- **Native D91 TUI**: OpenCode-inspired terminal UI with all **47** upstream themes (searchable `/themes` picker with 5-color ANSI swatches), interactive keybinds (`Shift+Tab` agent cycle, `Ctrl+P` / `Ctrl+Shift+P` / `Super+K` command palette with session-ID jump, `Ctrl+T` thinking/theme toggle, `Ctrl+X` leader chords, `!` shell mode), streaming tool cards with head+tail output truncation, and collapsible right sidebar.
- **Single fused binary**: Zero third-party Go dependencies beyond stdlib, `github.com/Pi-in-Go/PiG/extensions/sdk v0.9.6`, and the shared pig-tern frontend.

See [`PARITY.md`](./PARITY.md) for the detailed parity matrix against OpenCode v2.7.0.
