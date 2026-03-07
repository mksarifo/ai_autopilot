# Autopilot Overview

Autopilot is a production-oriented, repo-scoped, multi-agent coding CLI with a terminal UI.

It focuses on deterministic tooling, strict protocol enforcement, and operational safety while keeping the architecture modular.

## Core Value Proposition

- Use specialized agents for different responsibilities.
- Keep model/provider choice configurable per agent.
- Enforce structured JSON tool-calling, not free-form automation.
- Keep all file and command operations sandboxed to repository scope.
- Provide a responsive Bubble Tea interface with tool and diff visibility.

## Main Capabilities

- Multi-agent orchestration:
  - `orchestrator`, `architect`, `editor`, `reviewer`, `security_analyst`, `tester`
- Provider abstraction and fallback routing:
  - OpenAI, OpenRouter, Ollama, Gemini, OpenAI-compatible providers
- First-token timeout failover between model targets
- Strict envelope protocol for `final` and `tool_call`
- Safe tools:
  - `project_tree`
  - `rg_search`
  - `read_file`
  - `write_file`
  - `apply_patch`
  - `run_cmd`
- Diff preview and user confirmation before patch apply
- Slash command UX for agent/workspace/control flows
- Spec-driven workflow using `/spec`
  - clarification enhancement pass (no sequential Q&A)
  - interactive review gates or autonomous execution mode
  - persisted `tasks.json` task graph plus bounded parallel execution

## Architecture Snapshot

```text
cmd/autopilot/main.go
internal/
  agents/     # declarative specs
  config/     # YAML config + defaults + validation
  logging/    # leveled file logging
  models/     # provider clients + router
  repo/       # repo root + ignore matcher
  runtime/    # orchestration + protocol + tool loop
  specflow/   # /spec state machine + persistence
  tools/      # deterministic tool implementations
  tui/        # Bubble Tea presentation layer
```

## Design Principles

- Keep business logic out of TUI.
- Keep tools deterministic and structured.
- Keep runtime strict on protocol and guardrails.
- Keep fallback behavior explicit and configured.
- Keep state reproducible and file-backed where needed.

## Next Reading

- [Getting Started](#/getting-started)
- [Configuration](#/configuration)
- [Tools and Safety](#/tools)
- [Spec Workflow](#/spec-workflow)
