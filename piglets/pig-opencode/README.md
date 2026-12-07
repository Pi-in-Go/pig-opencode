# pig-opencode

An unofficial single-binary fused Go homage to Anomaly's [OpenCode](https://github.com/anomalyco/opencode) v2.4.4 (commit `2bd7b0a1379794d95e5c95e9cb0780acf7f238ad`) built on PiG v0.9.0. Not affiliated with or endorsed by Anomaly.

## Highlights

- **Exact 12-tool OpenCode v2.4.4 wire surface**: `edit`, `execute`, `glob`, `grep`, `question`, `read`, `shell`, `skill`, `subagent`, `webfetch`, `websearch`, and `write` — plus `patch` and `todowrite` — with zero PiG built-in tools exposed.
- **Drop-in read-only coexistence**: Reads `~/.config/opencode/opencode.json` (JSONC, v1 `permission` maps & v2 `permissions` arrays, `mcp` servers, and `providers`), project `opencode.json`, `.opencode/agents/`, `.opencode/commands/`, `~/.local/share/opencode/opencode.db` (read-only via optional `sqlite3` CLI; degrades cleanly to local sessions if `sqlite3` is absent), and `AGENTS.md` / `CLAUDE.md` without mutating upstream files.
- **Agents, Modes & Real Subagents**: `build`, `plan`, `explore`, and `general` agents with mode-aware tool permissions, Plan-directory enforcement, and real child-session `subagent` execution via PiG v0.9.0's `CreateAgentSession`.
- **Rich Slash Commands**: `/new`, `/clear`, `/compact`, `/agent`, `/build`, `/plan`, `/models`, `/themes`, `/thinking`, `/sessions`, `/resume`, `/status`, `/diff`, `/find`, `/copy`, `/share`, `/undo`, `/redo`, `/init`, `/help`, `/export`, `/exit`, plus custom `.opencode/commands/`.
- **Native D91 TUI**: OpenCode-inspired terminal UI with all **47** upstream themes (searchable `/themes` picker with 5-color ANSI swatches), interactive keybinds (`Shift+Tab` agent cycle, `Ctrl+P` command palette with session-ID jump, `Ctrl+T` thinking/theme toggle, `Ctrl+X` leader chords, `!` shell mode), streaming tool cards, and collapsible right sidebar.
- **Single fused binary**: Zero third-party Go dependencies beyond stdlib and `github.com/MichaelKinsy/PiG/extensions/sdk v0.9.0`.

See [`PARITY.md`](./PARITY.md) for the detailed parity matrix against OpenCode v2.4.4.
