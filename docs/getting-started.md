# Getting Started

## Prerequisites

- Go 1.24+
- `rg` available on `PATH` recommended
- at least one configured provider:
  - OpenAI
  - OpenRouter
  - Gemini
  - Ollama
  - OpenAI-compatible providers such as `wavespeed`

## Installation

```bash
git clone <repo-url> autopilot
cd autopilot
cp autopilot.yaml.example autopilot.yaml
```

Set credentials:

```bash
export OPENAI_API_KEY="..."
export OPENROUTER_API_KEY="..."
export GEMINI_API_KEY="..."
export WAVESPEED_API_KEY="..."
```

## Start the App

```bash
go run ./cmd/autopilot
```

On startup Autopilot will:

- resolve repo root
- load config
- register model clients
- register deterministic tools
- start the TUI
- write logs to `autopilot.log`

## First Interactive Session

1. Run `/status`
2. Set the workspace with `/workspace <path>` if you do not want repo root
3. Keep the default `orchestrator` agent or switch with `/agent <id>`
4. Type a prompt and press `Enter`

## First Autonomous Spec Session

Start a spec directly:

```text
/spec Build a Svelte todo app with Supabase auth and realtime sync
```

This will create a feature under:

```text
<workspace>/.autopilot/specs/<feature_name>/
```

Autonomous mode will then:

- clarify the request
- generate requirements
- generate design
- generate tasks
- derive the task graph
- execute implementation
- run final verification

If the workflow stops, use:

```text
/spec resume
```

## Useful Keys

- `Enter`: submit input or insert selected slash command template
- `/`: open slash command suggestions
- `Tab`: autocomplete selected slash command
- `Esc`: close slash dropdown
- `Ctrl+1` to `Ctrl+5`: focus dashboard modules
- `Tab` / `Shift+Tab`: cycle dashboard focus
- `PgUp` / `PgDn`: scroll focused panel
- `Y` / `N`: approve or reject pending review/tool requests
- `Ctrl+C`: quit

## Run Tests

```bash
go test ./...
go vet ./...
```
