# Agents and Routing

Autopilot agents are declarative specs. Runtime decides how to execute them; the specs only define role behavior, tool access, and model preferences.

## Built-In Roles

### `orchestrator`

- owns mission progress, planning, routing, retries, and completion decisions
- delegates specialized work to other roles
- does not write files or run commands directly by default
- default tools:
  - `project_tree`
  - `rg_search`
  - `read_file`
  - `delegate_agent`

### `architect`

- produces design artifacts, interfaces, and implementation constraints
- may write spec documents and selected code artifacts when assigned
- default tools:
  - `project_tree`
  - `rg_search`
  - `read_file`
  - `write_file`
  - `apply_patch`

### `editor`

- performs code edits and debugging
- default write-capable implementation role
- default tools:
  - `project_tree`
  - `rg_search`
  - `read_file`
  - `write_file`
  - `apply_patch`

### `reviewer`

- quality and maintainability review
- read-only by default
- returns findings and approve/reopen decisions

### `security_analyst`

- threat modeling and security review
- read-only by default
- returns security findings and approve/reopen decisions

### `tester`

- verification and test execution
- command-execution role by default
- default tools:
  - `run_cmd`

## Agent Spec Shape

Each agent spec includes:

- `id`
- `system_prompt`
- `allowed_tools`
- `model_chain`
- `max_steps`
- `step_timeout`

## Model Resolution

For each session:

1. use `agents.<id>.model_chain` if set
2. otherwise use `models.default_chain`
3. route through the ordered chain until a target emits content

## Routing Behavior

Runtime tracks target failures during the session:

- protocol-invalid output
- timeouts
- no-content responses
- provider request failures

Once a target exceeds the per-session strike limit, runtime skips it for the rest of that session.

## Delegation

Delegation is explicit through `delegate_agent`.

Current role model:

- `orchestrator` delegates
- subordinate roles mainly execute bounded work and report back
- specflow can disable delegation for deterministic document-generation phases

## Practical Notes

- give `tester` the smallest possible `run_cmd`-compatible chain
- keep `reviewer` and `security_analyst` read-only unless you have a strong reason otherwise
- avoid giving `orchestrator` file-write or shell-write powers unless you deliberately want it to bypass role separation
