# Configuration

Autopilot reads YAML from:

1. `./autopilot.yaml`
2. `./cmd/autopilot/autopilot.yaml`
3. built-in defaults when neither file exists

Base reference:

- [`autopilot.yaml.example`](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/autopilot.yaml.example)

## Top-Level Sections

- `project_name`
- `env`
- `logging`
- `models`
- `runtime`
- `specflow`
- `tools`
- `tui`
- `agents`

## Logging

```yaml
logging:
  file: autopilot.log
  level: info
  also_stderr: false
```

- `file`: log destination
- `level`: `debug`, `info`, `warn`, `error`
- `also_stderr`: mirror logs to stderr in addition to the log file

## Models

`models.default_chain` is the fallback chain when an agent does not define its own `model_chain`.

```yaml
models:
  default_chain:
    - provider: openai
      model: gpt-4.1-mini
      temperature: 0.2
    - provider: gemini
      model: gemini-2.0-flash
      temperature: 0.2
```

Provider config lives under:

- `models.providers.ollama`
- `models.providers.openai`
- `models.providers.openrouter`
- `models.providers.gemini`
- `models.providers.openai_compatible.<name>`

Each provider supports:

- `enabled`
- `base_url`
- `api_key`
- `api_key_env`
- `default_model`
- `timeout`

`api_key_env` currently accepts either an environment variable name or a literal key. Prefer environment variable names and avoid committing literal secrets.

For OpenAI-compatible providers, the map key becomes the `provider` name in model chains:

```yaml
models:
  providers:
    openai_compatible:
      wavespeed:
        base_url: https://api.wavespeed.ai/v1
        api_key_env: WAVESPEED_API_KEY
        default_model: qwen/qwen3.5-122b-a10b
```

## Runtime

Important runtime controls:

- `default_agent`
- `default_max_steps`
- `default_step_timeout`
- `first_token_timeout`
- `provider_strike_limit`
- `agent_parallel_spawns`
- `max_tool_calls`
- `tool_min_interval`
- `sensitive_tools`
- `tool_confirm_timeout`
- `max_repeat_delegations`
- `max_repeated_tool_errors`
- `max_delegate_depth`
- `patch_confirm_timeout`

Example:

```yaml
runtime:
  default_agent: orchestrator
  first_token_timeout: 8s
  agent_parallel_spawns:
    editor: 2
  sensitive_tools:
    - run_cmd
```

## Specflow

The `specflow` block controls `/spec` behavior:

```yaml
specflow:
  default_execution_mode: autonomous
  approval_policy: escalation_only
  assumption_policy: bounded_assumptions
  verification_policy: both
  escalation_policy: stop_on_blocked
  max_task_retries: 3
  swarm_width: 3
```

Current meanings:

- `default_execution_mode`
  - `interactive` or `autonomous`
- `approval_policy`
  - `manual`, `escalation_only`, `auto`
- `assumption_policy`
  - `ask_first`, `bounded_assumptions`
- `verification_policy`
  - retained in config and mission state; the current autonomous implementation runs final verification after implementation completes
- `escalation_policy`
  - current default is `stop_on_blocked`
- `max_task_retries`
  - retry budget per task before escalation
- `swarm_width`
  - max autonomous task workers

## Tools

Tool-level limits:

- `rg_search_timeout`
- `read_file_max_lines`
- `apply_patch_max_diff_bytes`
- `run_cmd_timeout`
- `run_cmd_allowlist`
- `run_cmd_max_output_lines`
- `project_tree_max_depth`
- `project_tree_max_entries`

Example:

```yaml
tools:
  run_cmd_allowlist:
    - go test
    - go vet
    - npm run
    - pytest
```

## TUI

```yaml
tui:
  max_log_lines: 1200
  show_raw_envelopes: false
```

- `max_log_lines`: retained chat/log history in the UI
- `show_raw_envelopes`: show raw protocol content for debugging

## Agents

Each agent may override:

- `system_prompt`
- `allowed_tools`
- `model_chain`
- `max_steps`
- `step_timeout`

Example:

```yaml
agents:
  tester:
    allowed_tools:
      - run_cmd
    model_chain:
      - provider: openrouter
        model: openai/gpt-4.1-mini
        temperature: 0.2
```

If an agent omits `model_chain`, runtime falls back to `models.default_chain`.
