# Autopilot

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](#license)
[![Tests](https://img.shields.io/badge/tests-go%20test%20./...-2ea44f)](#development)
![Docs Badge](https://img.shields.io/badge/docs-lightblue?logo=files&link=https%3A%2F%2Fmksarifo.github.io%2Fai_autopilot%2F)

Repo-focused multi-agent CLI/TUI for production coding workflows.

Autopilot combines strict JSON tool-calling, deterministic tools, multi-provider model routing, and a responsive terminal UI designed for real repository work.

## Contents

- [Why Autopilot](#why-autopilot)
- [Feature Highlights](#feature-highlights)
- [Architecture](#architecture)
- [Quick Start](#quick-start)
- [Commands](#commands)
- [Spec-Driven Workflow](#spec-driven-workflow)
- [Configuration](#configuration)
- [Docs Website](#docs-website)
- [Development](#development)
- [Security](#security)
- [License](#license)

## Why Autopilot

Most agent CLIs fail in one of two ways:

1. They are flexible but unsafe.
2. They are safe but brittle.
3. Require accounts and paid credits.

Autopilot targets a middle path:

- strict execution protocol
- explicit guardrails
- configurable model/provider fallback
- clear operator visibility in the TUI

## Feature Highlights

## Multi-Agent Runtime

- Built-in agents:
  - `orchestrator`
  - `architect`
  - `editor`
  - `reviewer`
  - `security_analyst`
  - `tester`
- Agents are declarative specs, not embedded logic.
- You can create your own agents.

## Provider-Agnostic Model Layer

- Supported providers:
  - OpenAI
  - OpenRouter
  - Ollama
  - Gemini
  - OpenAI-compatible providers (configured by name, e.g. `wavespeed`)
- Per-agent `model_chain` with global default chain fallback.
- Ordered routing with first-token timeout failover.

## Strict Tool-Calling Protocol

- Enforced envelope formats:
  - `{"type":"final","content":"..."}`
  - `{"type":"tool_call","id":"...","name":"...","args":{...}}`
- Invalid/malformed protocol output is rejected by runtime.

## Deterministic Tools

- `project_tree`
- `rg_search`
- `read_file`
- `write_file`
- `apply_patch`
- `run_cmd`

All tool I/O is structured JSON with repo-root sandboxing.

## TUI Built for Operations



  ![Autopilot TUI](docs/assets/autopilot_tui.png "Autopilot TUI")
- Streaming token rendering
- Tool timeline
- Diff preview panel with confirmation
- Slash-command dropdown
- Model/provider visibility
- Active parallel-agent visibility in header/timeline
- Workspace-aware controls


## Spec-Driven Delivery

- `/spec` supports both interactive and autonomous execution modes
- Workspace-scoped artifacts:
  - `requirements.md`
  - `design.md`
  - `tasks.md`
  - `tasks.json`
  - `workflow.json`
- Clarification enhancement pass (orchestrator expands prompt into an implementation-ready brief)
- Interactive review gates remain available for Requirements/Design/Tasks
- Autonomous mode maintains a task graph, verification loop, and escalation-only stop points

## Architecture

```text
cmd/autopilot/
internal/
  agents/
  config/
  logging/
  models/
  repo/
  runtime/
  specflow/
  tools/
  tui/
```

Package boundaries:

- `tui`: presentation only
- `runtime`: orchestration, protocol, guardrails
- `models`: provider clients + fallback router
- `tools`: deterministic sandboxed operations
- `agents`: declarative specs
- `specflow`: `/spec` state machine
- `repo`: root/ignore handling
- `config`: YAML + defaults + validation

## Quick Start

### Prerequisites

- Go 1.24+
- `rg` (ripgrep) on PATH (recommended; `rg_search` falls back to portable search when unavailable)
- at least one configured provider

### Setup

```bash
cp autopilot.yaml.example autopilot.yaml
```

Set credentials (if using hosted providers):

```bash
export OPENAI_API_KEY="..."
export OPENROUTER_API_KEY="..."
export GEMINI_API_KEY="..."
# Optional OpenAI-compatible provider credentials
export WAVESPEED_API_KEY="..."
```

### Run

```bash
go run ./cmd/autopilot
```

Default logs are written to `autopilot.log`.

## Commands

Core slash commands:

- `/help`
- `/workspace`
- `/workspace <path>`
- `/workspace reset`
- `/changes`
- `/changes allow`
- `/changes confirm`
- `/agent`
- `/agent <id>`
- `/status`
- `/clear`

Spec workflow commands:

- `/spec`
- `/spec <prompt>`
- `/spec status`
- `/spec stop`
- `/spec resume`
- `/spec use <feature_name>`

## Spec-Driven Workflow

`/spec` runs the staged flow:

1. Clarification
2. Requirements
3. Design
4. Tasks
5. Start-development confirmation
6. Task execution (single task or parallel task batch)

State and artifacts are persisted under:

```text
<workspace>/.autopilot/specs/<feature_name>/
```

## Configuration

Config resolution order:

1. `./autopilot.yaml`
2. `./cmd/autopilot/autopilot.yaml`
3. in-code defaults

Reference:

- [`autopilot.yaml.example`](autopilot.yaml.example)

Notable runtime controls:

- `runtime.first_token_timeout`
- `runtime.provider_strike_limit`
- `runtime.agent_parallel_spawns`

## Docs Website

Complete documentation:

- [`docs/`](https://mksarifo.github.io/ai_autopilot/)


## Development

Run test suite:

```bash
go test ./...
```

## Security

- Prefer `api_key_env` + environment variables.
- Do not commit plaintext keys.
- Keep `run_cmd` allowlist minimal.

## License

MIT License

Copyright (c) 2026 Autopilot Contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
