# Agents and Routing

Autopilot agents are declarative specs with no embedded execution logic.

## Built-In Agents

- `orchestrator`
  - owns mission progress, planning, routing, and delegation
- `architect`
  - system design, API design, and design artifact generation
- `editor`
  - code/file modification workflows
- `reviewer`
  - read-only quality review and best-practice analysis
- `security_analyst`
  - read-only threat modeling and security review
- `tester`
  - bounded command execution and verification workflows

## Agent Spec Shape

Each spec includes:

- `id`
- `system_prompt`
- `allowed_tools`
- `model_chain` (optional)
- `max_steps`
- `step_timeout`

## Per-Agent Model Chain

Model resolution policy:

1. Use `agents.<id>.model_chain` when non-empty.
2. Else use `models.default_chain`.
3. Fail if effective chain is empty.

## Router Behavior

Given an ordered model chain:

1. Try targets in order.
2. For each target, start stream.
3. Enforce first-token timeout.
4. First target that emits content wins.
5. Aggregate errors if all targets fail.

No hidden fallback outside configured chains.

## Reliability Policy

Runtime tracks provider/model strikes per session and can skip flaky targets according to config:

- no content
- protocol-invalid output
- other target-level reliability failures

## Delegation

`delegate_agent` is available where allowlisted and policy allows.

For workflow modes that require deterministic behavior (for example specific spec phases), delegation can be explicitly disabled at session level.
