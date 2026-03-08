# Spec Workflow (`/spec`)

Autopilot includes a file-backed specflow controller for structured delivery.

## Supported Commands

- `/spec`
- `/spec <prompt>`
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

## Phases

1. `clarification`
2. `requirements`
3. `design`
4. `tasks`
5. `executing`
6. `completed`

Interactive mode may pause between document phases. Autonomous mode advances until completion or escalation.

## Clarification

Clarification is enhancement-only now:

- orchestrator expands the user prompt into an implementation-ready brief
- there is no sequential clarification Q/A loop
- the orchestrator also proposes a short feature slug

## Generated Artifacts

### `requirements.md`

- starts with `# Requirements Document`
- includes introduction and requirements sections
- enforces numbered requirement sections
- includes user stories and EARS-style acceptance criteria

### `design.md`

Required sections:

- Overview
- Architecture
- Components and Interfaces
- Data Models
- Error Handling
- Testing Strategy

### `tasks.md`

Human-readable implementation plan:

- starts with `# Implementation Plan`
- numbered checkbox tasks
- max two levels: `1`, `1.1`
- implementation detail bullets per task
- `_Requirements: ..._` line per task
- `[parallel:<group>]` tags for independent work
- task markers:
  - `[ ]` pending
  - `[~]` in progress
  - `[x]` done

### `tasks.json`

Machine-owned execution graph:

- task id and title
- dependencies
- write scope
- assigned role
- verification steps
- retries
- evidence
- reopen reason
- security review relevance

`tasks.json` is authoritative for autonomous execution. `tasks.md` is the rendered operator view.

## Autonomous Execution Model

Autonomous execution now works in two major stages.

### Stage 1: Implementation

1. derive the next ready batch from `tasks.json`
2. assign the task to the declared role, usually `editor` or `architect`
3. enforce task write scope while the role runs
4. mark successful tasks `done`
5. reopen or block failed tasks according to retry budget

### Stage 2: Final Verification

After all tasks are implemented:

1. `tester` verifies tasks
2. `reviewer` performs quality review
3. `security_analyst` reviews security-relevant tasks
4. failed tasks are reopened for another implementation cycle

This is intentionally different from the earlier batch-by-batch verification design.

## Resume Behavior

`/spec resume` can recover:

- interrupted document generation
- interrupted autonomous task runs
- transient provider failures

If the workflow is blocked on a non-transient escalation, resume will surface the stop condition without progressing further.

## Escalations

Autonomous mode stops and records an escalation when:

- a task exhausts retry budget
- the task graph becomes blocked
- provider/model failures remain unresolved
- another hard stop condition is reached by policy

Escalations are persisted in `workflow.json` and shown in the TUI mission panel.

## Status Surfaces

- `workflow.json` stores current phase, autonomy state, current task, findings, escalation, and last error
- `tasks.md` shows task checkbox progress
- `tasks.json` shows machine state
- the TUI mission dashboard renders structured mission updates live
