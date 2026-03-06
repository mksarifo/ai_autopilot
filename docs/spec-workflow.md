# Spec Workflow (`/spec`)

Autopilot includes a spec-driven workflow controller for structured project execution.

## Triggering

- `/spec`
  - arms spec mode
  - next natural prompt starts workflow
- `/spec <prompt>`
  - starts immediately
- `/spec status`
- `/spec stop`
- `/spec resume`
- `/spec use <feature_name>`

## Storage Layout

All artifacts are workspace-scoped:

```text
<workspace>/.autopilot/specs/<feature_name>/
  requirements.md
  design.md
  tasks.md
  workflow.json
```

## Workflow Phases

1. Clarification
2. Requirements
3. Design
4. Tasks
5. Ready-to-execute gate
6. Execution loop

Approvals are `Y/N` gated from the TUI.

## Artifact Rules

## `requirements.md`

- heading and section structure enforced
- user stories + EARS-style acceptance criteria

## `design.md`

Required sections:

- Overview
- Architecture
- Components and Interfaces
- Data Models
- Error Handling
- Testing Strategy

## `tasks.md`

- numbered checkbox plan
- max two hierarchy levels
- coding tasks only
- requirements references per task
- runtime markers:
  - `[ ]` not started
  - `[~]` in progress
  - `[x]` completed

## Execution Mode

Execution runs task-by-task with the editor agent:

1. mark first pending task `[~]`
2. execute implementation for that task
3. mark `[x]` on success
4. retry once on failure
5. stop on repeated failure with `last_error`

## State Persistence

`workflow.json` tracks:

- current phase
- approval waits
- selected feature/workspace
- current task id
- attempt counters
- last error

Resume behavior is file-backed and deterministic.

