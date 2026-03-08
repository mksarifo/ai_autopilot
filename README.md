# Autopilot

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](#license)
[![Tests](https://img.shields.io/badge/tests-go%20test%20./...-2ea44f)](#development)
![Docs Badge](https://img.shields.io/badge/docs-lightblue?logo=files&link=https%3A%2F%2Fmksarifo.github.io%2Fai_autopilot%2F)

Autonomous multi-agent coding runtime for real repositories.

Autopilot is built for the workflow of: give one prompt, let the swarm work, watch the mission state live, and resume safely when something fails.

![Autopilot TUI](docs/assets/autopilot_tui.png)

## Why Autopilot

Most coding agents either:

- feel like a chat window with weak execution boundaries
- hide too much of what they are doing
- fall apart when model output gets messy or providers get flaky
- are locked to one LLM provider
- require a hosted subscription to be useful

Autopilot takes a stricter path:

- deterministic repo-local tools
- explicit agent roles
- strict JSON envelope protocol
- file-backed spec workflow with resume support
- mission-control TUI driven by structured orchestrator telemetry

## ✨ Highlights

- 🤖 Built-in swarm roles: `orchestrator`, `architect`, `editor`, `reviewer`, `security_analyst`, `tester`
- 🌐 Multi-provider model routing with per-agent fallback chains
- 🧰 Repo-scoped tools: `project_tree`, `rg_search`, `read_file`, `write_file`, `apply_patch`, `run_cmd`
- 🧭 Autonomous `/spec` workflow with `requirements.md`, `design.md`, `tasks.md`, `tasks.json`, `workflow.json`
- ⚡ Task-graph execution with bounded parallelism and write scopes
- ✅ Final verification pass after implementation completes
- 🖥️ Mission dashboard with timeline, swarm, task graph, findings, review tray, and chat

## 🚀 Quick Start

This is the fastest path from clone to running an autonomous spec.

### 1. 📥 Clone and enter the repo

```bash
git clone <repo-url> autopilot
cd autopilot
```

### 2. ⚙️ Create config

```bash
cp autopilot.yaml.example autopilot.yaml
```

Set at least one provider key:

```bash
export OPENAI_API_KEY="..."
export OPENROUTER_API_KEY="..."
export GEMINI_API_KEY="..."
export WAVESPEED_API_KEY="..."
```

Then point your agent roles at the models you want in `autopilot.yaml`.

### 3. 🏗️ Build the app

```bash
go build -o autopilot ./cmd/autopilot
```

### 4. ▶️ Run it

```bash
./autopilot
```

### 5. 🧪 Start an autonomous spec

Inside the TUI:

```text
/workspace sandbox
/spec Build a Svelte todo app with Supabase auth, realtime sync, and a polished modern UI
```

Autopilot will create a feature under:

```text
<workspace>/.autopilot/specs/<feature_name>/
```

and then generate:

- `requirements.md`
- `design.md`
- `tasks.md`
- `tasks.json`
- `workflow.json`

If the run stops, use:

```text
/spec resume
```

## 🧠 How It Works

High-level autonomous flow:

1. 🧭 `orchestrator` turns the prompt into a clarified implementation brief and short feature slug.
2. 📋 `architect` writes requirements.
3. 🏛️ `architect` writes design.
4. 🪜 `architect` writes the implementation plan.
5. 🧩 runtime derives `tasks.json` from `tasks.md`.
6. ✍️ `editor` and `architect` execute the task graph.
7. 🔍 After all implementation tasks are done, `tester`, `reviewer`, and `security_analyst` run final verification.
8. 🏁 The workflow completes or raises an escalation.

`tasks.json` is the execution source of truth. `tasks.md` is the human-readable plan.

## 🎭 Built-In Roles

### `orchestrator`

- owns mission progress, routing, retries, and completion decisions
- delegates specialized work

### `architect`

- generates design artifacts and implementation constraints

### `editor`

- performs code changes and debugging

### `reviewer`

- performs quality and best-practice review

### `security_analyst`

- performs threat modeling and security review

### `tester`

- runs verification commands and test checks

## 🛡️ Tools and Safety

Available tools:

- `project_tree`
- `rg_search`
- `read_file`
- `write_file`
- `apply_patch`
- `run_cmd`

Safety model:

- repo-root path enforcement
- symlink-safe path validation
- per-agent tool allowlists
- task write scopes during autonomous execution
- sensitive-tool approval flow
- repeated-tool and repeated-delegation loop guards

## 🎛️ Mission-Control TUI

The TUI is built around live mission state instead of raw chat logs.

Main modules:

- 🧭 `Mission`
- 🕘 `Timeline`
- 🤖 `Swarm`
- 🗺️ `Task Graph`
- 🔎 `Findings`
- ✅ `Review Tray`
- 💬 `Chat`

Useful keys:

- `Ctrl+1` to `Ctrl+5`: focus dashboard modules
- `Tab` / `Shift+Tab`: cycle focus
- `PgUp` / `PgDn`: scroll focused module
- `/`: open slash command autocomplete
- `Tab`: complete selected slash command
- `Y` / `N`: approve or reject pending requests

## ⌨️ Slash Commands

Core commands:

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

Specflow commands:

- `/spec`
- `/spec <prompt>`
- `/spec status`
- `/spec stop`
- `/spec resume`
- `/spec use <feature_name>`

## 🧩 Configuration

Config resolution order:

1. `./autopilot.yaml`
2. `./cmd/autopilot/autopilot.yaml`
3. built-in defaults

Important sections:

- `logging`
- `models`
- `runtime`
- `specflow`
- `tools`
- `tui`
- `agents`

Important knobs:

- `runtime.first_token_timeout`
- `runtime.provider_strike_limit`
- `runtime.agent_parallel_spawns`
- `specflow.default_execution_mode`
- `specflow.max_task_retries`
- `specflow.swarm_width`
- `tools.run_cmd_allowlist`

See [autopilot.yaml.example](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/autopilot.yaml.example) and [docs/configuration.md](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/configuration.md).

## 📚 Documentation

Docs site:

- [https://mksarifo.github.io/ai_autopilot/](https://mksarifo.github.io/ai_autopilot/)

Good entry points:

- [Overview](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/overview.md)
- [Getting Started](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/getting-started.md)
- [Spec Workflow](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/spec-workflow.md)
- [TUI](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/tui.md)
- [Tools](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/tools.md)

## 🛠️ Development

Run the full suite:

```bash
go test ./...
go vet ./...
```

## 🔐 Security

- prefer environment variables over literal API keys
- keep `run_cmd` allowlists tight
- review local workspace config before sharing it
- treat `cmd/autopilot/autopilot.yaml` as local development config, not a safe example file

## 📄 License

Released under the MIT License.
