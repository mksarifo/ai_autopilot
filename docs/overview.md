# Autopilot Overview

Autopilot is a repo-scoped multi-agent coding runtime with a mission-control terminal UI and an autonomous spec workflow.

It is built for long-running repository work where you need:

- deterministic tools instead of free-form shell access
- explicit agent roles instead of one general-purpose assistant
- persistent workflow state and resume support
- live operational visibility while work is running

## Core Model

Autopilot separates concerns across:

- `orchestrator`
- `architect`
- `editor`
- `reviewer`
- `security_analyst`
- `tester`

Each role is a declarative agent spec with:

- a system prompt
- allowed tools
- model chain
- max steps
- per-step timeout

## Main Capabilities

- provider-agnostic model routing with ordered fallback
- strict JSON envelope protocol for `final` and `tool_call`
- repo-scoped deterministic tools
- autonomous `/spec` workflow with `tasks.json`
- mission telemetry surfaced directly into the TUI
- workflow persistence via `workflow.json`

## Safety Model

Safety is layered:

- tool allowlists per agent
- repo-root path resolution
- symlink-safe path validation
- workflow write scopes for bounded task execution
- confirmation gates for sensitive operations such as `run_cmd`
- repeated-tool and repeated-delegation loop guards

## What Changed Recently

The current implementation differs from the older docs and screenshots in a few important ways:

- the TUI is a mission-control dashboard, not a simple tools/diff/chat shell
- autonomous specflow uses `tasks.json` as the execution source of truth
- verification happens after implementation completes, not after every batch
- the default role set is `orchestrator`, `architect`, `editor`, `reviewer`, `security_analyst`, `tester`

## Next Reading

- [Getting Started](#/getting-started)
- [Configuration](#/configuration)
- [Agents and Routing](#/agents)
- [Spec Workflow](#/spec-workflow)
- [TUI and Commands](#/tui)
- [Tools and Safety](#/tools)
