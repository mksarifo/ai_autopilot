# Getting Started

## Prerequisites

- Go 1.24+
- `rg` (ripgrep) available in `PATH` (recommended; `rg_search` has a portable fallback if missing)
- At least one model provider configured:
  - Ollama (local)
  - OpenAI
  - OpenRouter
  - Gemini
  - OpenAI-compatible providers (for example Wavespeed)

Optional for docs local preview:

- Python 3 (`python3 -m http.server`)

## Installation

Clone the repo and initialize config:

```bash
git clone <your-fork-or-repo-url> autopilot
cd autopilot
cp autopilot.yaml.example autopilot.yaml
```

Configure credentials via environment variables:

```bash
export OPENAI_API_KEY="..."
export OPENROUTER_API_KEY="..."
export GEMINI_API_KEY="..."
# Optional OpenAI-compatible provider
export WAVESPEED_API_KEY="..."
```

## Run Autopilot

```bash
go run ./cmd/autopilot
```

Autopilot will:

- detect repo root
- load YAML config
- initialize model clients/tools/runtime
- start TUI
- write logs to `autopilot.log` (default)

## First Session

1. Start with `/status`
2. Choose workspace with `/workspace <path>` (or keep `.`)
3. Switch agent if needed with `/agent <id>`
4. Enter a prompt and press `Enter`

## Key Controls

- `Enter`: submit prompt
- `Ctrl+C`: quit
- `/`: open slash command suggestions
- `Y/N`: approve/reject pending confirmations

## Run Tests

```bash
go test ./...
```

## Local Docs Website

```bash
cd docs
python3 -m http.server 8080
```

Open:

- [http://localhost:8080](http://localhost:8080)
