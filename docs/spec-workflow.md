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
  tasks.json
  workflow.json
```

## Workflow Phases

1. Clarification
   - orchestrator enhances the user prompt into an implementation-ready brief (no question loop)
2. Requirements
3. Design
4. Tasks
5. Ready-to-execute gate (interactive mode only)
6. Execution loop

Interactive mode uses `Y/N` gates in the TUI. Autonomous mode advances automatically until completion or escalation.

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

## `tasks.json`

- authoritative execution graph for autonomous mode
- stores dependencies, assigned role, write scope, verification steps, retries, evidence, and reopen reason
- `tasks.md` remains the human-readable view

## Execution Mode

Execution supports single-task and parallel-task batches plus a verification loop:

1. mark ready task graph nodes in progress
2. if tasks include `[parallel:<group>]` (or `[p:<group>]`), eligible non-overlapping tasks in the same group can run in the same batch
3. execute implementation for each selected task with the assigned role
4. run tester verification, reviewer quality review, and security review when relevant
5. reopen failed tasks with bounded repair context
6. stop on escalation when retry budget or policy is exhausted

Parallel execution is bounded by:

- controller worker cap
- per-agent spawn limits (`runtime.agent_parallel_spawns`)

## State Persistence

`workflow.json` tracks:

- current phase
- execution mode and autonomy state
- selected feature/workspace
- current task id
- attempt counters
- last error
- latest findings and pending escalation

Resume behavior is file-backed and deterministic.

## Review Gates in TUI

Interactive review prompts remain phase-specific and explicit:

- Clarification review is pending...
- Requirements review is pending...
- Design review is pending...
- Tasks review is pending...

`/spec status` renders a readable multi-line summary including feature, phase, gate, current task, and last error.
