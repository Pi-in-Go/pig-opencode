# Changelog

## [Unreleased] - 2026-12-31
### Changed (OpenCode v2.7.0 / PiG 1.0.0 sync)
- Synced upstream pin to `anomalyco/opencode` v2.7.0 (`a90d7121ba3a903317386641cd76447a3810ca51`) and PiG 1.0.0 SDK `v0.9.6` / Tern `v1.0.1`
- Removed standalone `webfetch` wire tool (11 default wire tools); web fetching uses Code Mode `fetch()` under the `webfetch` permission; `explore` enables `execute` by default
- Added Code Mode `fetch("opencode:///api/...")` curated route validation and `opencode_api` permission gating (`plan` denies by default)
- Graduated `subagent_join`, `codemode_shell_timeout`, `opencode_api`, `compaction_jobs`, and `litellm_gateways` to always-on; ignored leftover experimental entries and removed `no_project`
- Added `/side` alias for `/btw`, `Revert (keep files)` message action, subagent nesting default 2, head+tail tool output truncation, `Ctrl+Shift+P` / `Super+K` palette shortcuts, and removed deprecated `model.dialog.usage` keybind
- Migrated frontend to PiG SDK v0.9.6 APIs (line/View autocomplete, local modal dimming, queued status)

## [0.2.0] - 2026-12-06

### Added
- Fullscreen native D91 OpenCode v2.4.4 TUI with 48 built-in themes and searchable theme picker
- OpenCode v2.4.4's 12 default wire tools (`read`, `write`, `edit`, `shell`, `execute`, `glob`, `grep`, `question`, `skill`, `subagent`, `webfetch`, `websearch`)
- Drop-in `opencode.json` / `opencode.jsonc` coexistence, custom agents, MCP servers, and `/dropin` controls
- Interactive `Ctrl+P` Command Palette, `Shift+Tab` agent cycling, `Ctrl+X` leader chords, `!<cmd>` shell mode, and `/help` modal
