<p align="center">
  <img src="https://raw.githubusercontent.com/Pi-in-Go/pig-opencode/main/assets/card.webp" alt="pig-opencode — PiG Piglet" width="100%">
</p>

<h1 align="center">pig-opencode</h1>

<p align="center">
  Unofficial Go homage to OpenCode as a fused PiG Piglet.
</p>

<p align="center">
  <a href="https://github.com/Pi-in-Go/pig-opencode/actions/workflows/ci.yml"><img src="https://github.com/Pi-in-Go/pig-opencode/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8" alt="Go: 1.26+">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue" alt="License: MIT"></a>
  <br>
  <a href="https://github.com/anomalyco/opencode"><img src="https://img.shields.io/badge/Upstream-opencode%20v2.7.0-8A2BE2" alt="Upstream: opencode v2.7.0"></a>
  <a href="https://pi-in-go.dev"><img src="https://img.shields.io/badge/PiG-pi--in--go.dev-25c99b" alt="PiG: pi-in-go.dev"></a>
</p>

---

`pig-opencode` is an unofficial Go homage to [OpenCode](https://github.com/anomalyco/opencode) (`v2.7.0`, `a90d7121`, MIT) built as a single fused [PiG](https://github.com/Pi-in-Go/PiG) 1.0.0 Piglet binary (SDK `v0.9.6`) with a 47-theme terminal frontend, native [Tern](https://stencil.so/tern) surface support, and drop-in `opencode.json` coexistence.

## Build and run

Requires Go 1.26+ and a matching `pig` binary.

```sh
mkdir -p dist/staged/piglets/pig-opencode/packages
cp -R piglets/pig-opencode/. dist/staged/piglets/pig-opencode/
cp -R components/pig-opencode dist/staged/piglets/pig-opencode/packages/pig-opencode
sed 's|local:\.\./\.\./components/pig-opencode|local:./packages/pig-opencode|g' \
  piglets/pig-opencode/piglet.yaml > dist/staged/piglets/pig-opencode/piglet.yaml

pig piglet validate dist/staged/piglets/pig-opencode/piglet.yaml
pig piglet build dist/staged/piglets/pig-opencode/piglet.yaml --format binary --out ./pig-opencode
./pig-opencode
```

## What is included

| Path | Role |
| --- | --- |
| `components/pig-opencode` | Go extension with OpenCode's 11 default wire tools (web fetching via Code Mode `fetch()`), `opencode.json` drop-in loader, Build/Plan/Explore/General agents, permissions (including `opencode_api`), and slash commands |
| `piglets/pig-opencode` | Piglet manifest, system prompt, terminal + Tern frontend (`frontend/`), `PARITY.md`, and `proof/` inventory |

## Tern and opt-outs

Inside a direct [Tern](https://stencil.so/tern) pane (`TERM_PROGRAM=tern`, no multiplexer), `pig-opencode` renders natively through the Tern Surface Protocol (welcome card, tool cards, diffs, exploration folding, sidebar, permission/question cards) and falls back to its ANSI frontend outside Tern.

- `PIG_TUI_NATIVE=0` or `TERN_TSP=0`: disable native Tern drawing and use the ANSI frontend.
- `PIG_OPENCODE_STOCK_TUI=1`: fall back to PiG's stock TUI while keeping the extension active.

## Test

```sh
go -C components/pig-opencode/extensions/pig-opencode test -count=1 ./...
go -C piglets/pig-opencode/frontend test -count=1 ./...
```

## Upstream and license

Unofficial homage; not affiliated with or endorsed by Anomaly. Licensed under [MIT](LICENSE); upstream notices and pinned commit are in `components/pig-opencode/CREDITS.md`, `components/pig-opencode/provenance.json`, and `components/pig-opencode/licenses/opencode-LICENSE`.

## Trademark

PiG is an independent project inspired by Pi. Pi is a trademark of Earendil Inc. PiG is not affiliated with, endorsed by, or sponsored by Earendil Inc.
