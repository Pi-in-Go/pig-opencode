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

## Development & Verification

```bash
# Run Go unit tests (with a local PiG v0.9.0 SDK checkout at $PIG_SOURCE_ROOT)
go -C components/pig-opencode/extensions/pig-opencode test -count=1 -race ./...
go -C piglets/pig-opencode/frontend test -count=1 -race ./...
```

## License & Attribution

- This repository is licensed under the [MIT License](LICENSE).
- Upstream attribution and third-party license notices are in `piglets/pig-opencode/CREDITS.md`, `piglets/pig-opencode/licenses/opencode-LICENSE`, `components/pig-opencode/CREDITS.md`, and `components/pig-opencode/licenses/opencode-LICENSE`.
