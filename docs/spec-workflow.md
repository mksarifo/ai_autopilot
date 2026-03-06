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
   - clarification questions are handled one-by-one in sequence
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

Execution supports single-task and parallel-task batches with the editor agent:

1. mark first pending task `[~]`
2. if tasks include `[parallel:<group>]` (or `[p:<group>]`), eligible tasks in the same group can run in the same batch
3. execute implementation for each selected task
4. mark `[x]` on success
5. retry up to configured attempt budget on failure
6. stop on repeated failure with `last_error`

Parallel execution is bounded by:

- controller worker cap
- per-agent spawn limits (`runtime.agent_parallel_spawns`)

## State Persistence

`workflow.json` tracks:

- current phase
- approval waits
- selected feature/workspace
- current task id
- attempt counters
- last error

Resume behavior is file-backed and deterministic.

## Review Gates in TUI

Review prompts are phase-specific and explicit:

- Clarification review is pending...
- Requirements review is pending...
- Design review is pending...
- Tasks review is pending...

`/spec status` renders a readable multi-line summary including feature, phase, gate, current task, and last error.
