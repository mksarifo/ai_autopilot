# Architecture

Autopilot is split into explicit packages with narrow responsibilities.

## Package Responsibilities

### `cmd/autopilot`

- startup wiring
- config loading
- logger initialization
- model client registration
- tool registry setup
- runtime, specflow, and TUI boot

### `internal/tui`

- Bubble Tea update loop
- mission-control dashboard rendering
- slash command UX
- runtime event presentation
- approval and review tray interactions

Business orchestration does not live here.

### `internal/runtime`

- session lifecycle
- model routing and failover
- JSON envelope validation
- tool execution
- sensitive-tool approval flow
- loop guards
- delegated session handling

### `internal/models`

- provider client interface
- OpenAI, OpenRouter, Gemini, Ollama, and OpenAI-compatible clients
- ordered fallback router
- first-content winner selection

### `internal/tools`

- deterministic tool implementations
- repo-scoped path resolution
- symlink-safe sandbox checks
- structured JSON args/results
- command execution abstraction for `run_cmd`

### `internal/agents`

- declarative built-in role specs
- no execution logic

### `internal/specflow`

- `/spec` controller
- document generation
- task graph derivation and persistence
- autonomous execution loop
- final verification and escalation handling
- mission update emission for the TUI

### `internal/repo`

- repo root detection
- ignore handling for traversal/search tools

### `internal/config`

- YAML decoding
- defaults
- validation
- agent spec merging

### `internal/logging`

- leveled structured logger wrapper

## Protocol Layer

Runtime enforces one JSON envelope per model turn:

- final:
  - `{"type":"final","content":"..."}`
- tool call:
  - `{"type":"tool_call","id":"call_1","name":"read_file","args":{...}}`

Runtime injects tool results back into the loop as `tool_result`.

Malformed envelopes are treated as protocol failures and can trigger fallback, recovery, or session termination.

## Mission Telemetry

Specflow emits structured `MissionUpdate` events into runtime/TUI:

- workflow
- feature name
- phase
- autonomy state
- summary and detail
- current task ids and titles
- active agent(s)
- progress counts
- findings
- pending approvals
- pending escalations

The TUI renders the mission dashboard from these events instead of reverse-parsing status strings.

## Specflow Data Flow

1. User starts `/spec`
2. Orchestrator generates a short feature slug
3. Orchestrator expands the prompt into a clarified brief
4. Architect writes `requirements.md`
5. Architect writes `design.md`
6. Architect writes `tasks.md`
7. Runtime derives `tasks.json`
8. Editor and architect execute task batches
9. After implementation completes, tester, reviewer, and security analyst perform final verification
10. Workflow completes or escalates

## Persistence Model

Per-feature state lives under:

```text
<workspace>/.autopilot/specs/<feature_name>/
  requirements.md
  design.md
  tasks.md
  tasks.json
  workflow.json
```

- `tasks.json` is the machine-owned task graph
- `workflow.json` is the persisted workflow state
- markdown docs remain operator-facing artifacts

## Command Execution

`run_cmd` is executed through a command-executor seam. The current implementation uses a host executor, but the interface allows future container-backed execution without rewriting the specflow roles or prompts.
