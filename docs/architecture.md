# Architecture

Autopilot follows layered, package-oriented architecture with explicit separation of concerns.

## Package Responsibilities

### `cmd/autopilot`

- entrypoint wiring
- config loading
- logger setup
- model client registration
- tool registry setup
- runtime + specflow + TUI boot

### `internal/tui`

- Bubble Tea state and rendering
- keyboard interactions
- slash command handling
- runtime event presentation

No business orchestration lives here.

### `internal/runtime`

- session lifecycle
- model interaction loop
- strict envelope parsing/validation
- tool-call execution and feedback
- safety guards and loop protections
- model fallback + strike policy integration

### `internal/models`

- provider-agnostic request/stream types
- `Client` interface
- provider implementations:
  - Ollama
  - OpenAI
  - OpenRouter
  - Gemini
  - OpenAI-compatible (named providers from config)
- router with ordered fallback and first-token checks

### `internal/tools`

- deterministic tool implementations
- repo-root path constraints
- structured JSON args/results
- bounded output/time behavior

### `internal/agents`

- declarative agent specs only
- prompt, allowlist, limits, model chain

### `internal/specflow`

- `/spec` workflow controller
- phase/state transitions
- persistence in `workflow.json`
- requirements/design/tasks generation orchestration

### `internal/repo`

- repository root detection
- ignore matching (`.gitignore`) for traversal tools

### `internal/config`

- YAML decode
- defaults
- validation
- per-agent model chain resolution support

### `internal/logging`

- leveled structured logger wrapper

## Runtime Protocol

Models must emit exactly one JSON envelope per step:

- final:
  - `{"type":"final","content":"..."}`
- tool call:
  - `{"type":"tool_call","id":"call_1","name":"rg_search","args":{...}}`

Runtime appends tool results as:

- `{"type":"tool_result","id":"call_1","name":"rg_search","result":{...}}`

Any malformed, mixed-text, or unsupported envelope is treated as protocol failure.

## Data Flow

1. User prompt submitted in TUI
2. Runtime selects agent + effective model chain
3. Router chooses first target that yields content
4. Runtime parses envelope
5. Tool calls execute if allowed
6. Tool result envelope is injected back to model
7. Session completes on valid `final`
