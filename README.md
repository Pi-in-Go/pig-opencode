# pig-opencode

Unofficial Go homage to [OpenCode](https://github.com/anomalyco/opencode) (`v2.4.4`, MIT License, by Anomaly / OpenCode contributors) built as a single fused [PiG](https://github.com/MichaelKinsy/PiG) (`v0.9.0`) Piglet with a native D91 TUI frontend.

> Unofficial homage; not affiliated with or endorsed by Anomaly.

## What It Ships

- **`components/pig-opencode`** — Go extension implementing OpenCode v2.4.4's 12 default wire tools (`read`, `write`, `edit`, `shell`, `execute`, `glob`, `grep`, `question`, `skill`, `subagent`, `webfetch`, `websearch`), drop-in `opencode.json` coexistence, Build/Plan/Explore/General agents with child-session subagents, permissions, and slash commands.
- **`piglets/pig-opencode`** — Fused PiG Piglet manifest (`piglet.yaml`), system prompt, and native D91 terminal frontend (`frontend/`, 47 themes with searchable 5-color swatch picker, `?1049h` alt-screen, scrolling, Markdown/code-block styling, collapsible tool/thought groups, Ctrl+P session-ID jump, and borderless modals).

## Build and Run

Requires PiG `v0.9.0` (`pig`) and Go `1.26+`:

```bash
# Stage the local package under the Piglet anchor
mkdir -p dist/staged/piglets/pig-opencode/packages
cp -R piglets/pig-opencode/. dist/staged/piglets/pig-opencode/
cp -R components/pig-opencode dist/staged/piglets/pig-opencode/packages/pig-opencode
sed 's|local:\.\./\.\./components/pig-opencode|local:./packages/pig-opencode|g' \
  piglets/pig-opencode/piglet.yaml > dist/staged/piglets/pig-opencode/piglet.yaml

# Validate the staged Piglet manifest
pig piglet validate dist/staged/piglets/pig-opencode/piglet.yaml

# Build a fused Piglet binary for your host platform
pig piglet build dist/staged/piglets/pig-opencode/piglet.yaml --format binary --out ./pig-opencode

# Run it
./pig-opencode
```

## Tern

When run directly inside a [Tern](https://stencil.so/tern) terminal pane (`TERM_PROGRAM=tern` with no multiplexer such as `TMUX`, `STY`, `ZELLIJ`, or `HERDR_ENV`), `pig-opencode` draws natively via the Tern Surface Protocol (TSP) using `pig-tern/frontend`. Outside Tern—or if Tern stops answering mid-run—it transparently runs `pig-opencode`'s ANSI frontend.

### What is native

- **Brand & welcome**: `pig-opencode` welcome card (`card[opencode.welcome]`) with product name, version, and shortcut hints.
- **Tool cards & diffs**: OpenCode's tools map to native TSP nodes: `edit`, `write`, and `patch`/`apply_patch` carry `diff` children with `+N -M` stats; `shell`/`bash` use command targets and `code` output; `subagent`/`task` render as `agent` rows; `todowrite` renders as a `checklist`; `read`, `glob`, `grep`, `list`, `execute`, `question`, `skill`, `webfetch`, and `websearch` render as `tool` cards with OpenCode titles and targets.
- **Exploration grouping**: consecutive `read`/`glob`/`grep`/`list`/`webfetch`/`websearch` calls fold into a collapsible `tool[opencode.group.exploration]` summary (`Explored: N reads, M searches, K fetches`).
- **Sidebar**: on panes ≥ 120 columns, a right-docked `overlay[opencode.sidebar]` shows session/agent/model/workspace (`kv`), context usage (`meter`), tokens/cost (`stats`), todos (`checklist`), modified files (`kv`), and MCP status (`kv`).
- **Dock, status & keys**: caret-anchored autocomplete overlay, custom working row (`row[opencode.working]` with `spinner`, `elapsed`, and `Stop` button), filtered status strip (hiding internal `opencode:*` machine statuses while showing the active agent), `Shift+Tab` (toggle Build/Plan) and `Ctrl+T` (thinking picker when idle), plus Tern's native pickers, prefs sheet, editor, and status strip. The composer tabs strip (`Subagents` / `Shell` / `Scripts` / `Terminals`) and ANSI `Ctrl+P` command palette are not drawn natively in Tern.
- **Structured transcript, prompts & compaction**: compaction notices render as horizontal `rule[opencode.compaction]` dividers; settled `AssistantTurn` nodes carry an agent-coloured per-turn footer (`text[opencode.turn.footer]` with `agent · model · duration · tok/s`); OpenCode's permission prompt renders as a two-stage `card[opencode.permission]` / `card[opencode.permission.reject]` (allow once/always/reject + reject-with-feedback); and OpenCode's question prompt renders as a native `questions[opencode.question]` questionnaire. Other toasts and forms use `toast` and `card[pig.form]`.

### Opt-outs

- `PIG_TUI_NATIVE=0` (or `TERN_TSP=0`): disables native Tern drawing and uses `pig-opencode`'s ANSI frontend inside Tern.
- `PIG_OPENCODE_STOCK_TUI=1`: disables both native Tern drawing and `pig-opencode`'s ANSI frontend, falling back to PiG's stock TUI.

## Development & Verification

```bash
# Run Go unit tests (with a local PiG v0.9.0 SDK checkout at $PIG_SOURCE_ROOT)
go -C components/pig-opencode/extensions/pig-opencode test -count=1 -race ./...
go -C piglets/pig-opencode/frontend test -count=1 -race ./...
```

## License & Attribution

- This repository is licensed under the [MIT License](LICENSE).
- Upstream attribution and third-party license notices are in `piglets/pig-opencode/CREDITS.md`, `piglets/pig-opencode/licenses/opencode-LICENSE`, `components/pig-opencode/CREDITS.md`, and `components/pig-opencode/licenses/opencode-LICENSE`.
