# Configuration

Autopilot reads YAML configuration from:

1. `./autopilot.yaml`
2. `./cmd/autopilot/autopilot.yaml`
3. defaults in code when no file exists

Base reference: `autopilot.yaml.example`.

## Top-Level Sections

- `project_name`
- `env`
- `logging`
- `models`
- `runtime`
- `tools`
- `tui`
- `agents`

## Models

`models.default_chain` defines global fallback order used when an agent has no explicit `model_chain`.

```yaml
models:
  default_chain:
    - provider: openai
      model: gpt-4.1-mini
      temperature: 0.2
    - provider: gemini
      model: gemini-2.0-flash
      temperature: 0.2
    - provider: openrouter
      model: openai/gpt-4.1-mini
      temperature: 0.2
    - provider: ollama
      model: qwen3:8b
      temperature: 0.2
```

`temperature` is configured per model target (not globally in `runtime`).

Provider client settings are under:

- `models.providers.ollama`
- `models.providers.openai`
- `models.providers.openrouter`
- `models.providers.gemini`
- `models.providers.openai_compatible.<provider_name>`

### Credentials

Use env vars with `api_key_env`:

```yaml
openai:
  api_key_env: OPENAI_API_KEY

gemini:
  api_key_env: GEMINI_API_KEY

openai_compatible:
  wavespeed:
    base_url: https://api.wavespeed.ai/v1
    api_key_env: WAVESPEED_API_KEY
```

For `openai_compatible`, use the map key as the `provider` value in model chains:

```yaml
models:
  default_chain:
    - provider: wavespeed
      model: gpt-4.1-mini
      temperature: 0.2
```

Do not commit raw API keys in YAML.

## Per-Agent Model Configuration

Each agent may specify an ordered `model_chain`.

If omitted, runtime uses `models.default_chain`.

```yaml
agents:
  editor:
    model_chain:
      - provider: openai
        model: gpt-4.1-mini
        temperature: 0.2
      - provider: ollama
        model: qwen3:8b
        temperature: 0.2
```

## Runtime

Important reliability and safety settings:

- `default_max_steps`
- `default_step_timeout` (default `12s`)
- `first_token_timeout` (default `4s`)
- `provider_strike_limit` (default `1`)
- `agent_parallel_spawns` (per-agent cap for parallel spec task execution)
- `max_tool_calls`
- `max_repeat_delegations`
- `max_repeated_tool_errors`
- `max_delegate_depth`
- `patch_confirm_timeout`
- `tool_confirm_timeout`

Example:

```yaml
runtime:
  agent_parallel_spawns:
    editor: 2
```

## Tools

Tool-level bounds:

- `rg_search_timeout`
- `read_file_max_lines`
- `apply_patch_max_diff_bytes`
- `run_cmd_timeout`
- `run_cmd_allowlist`
- `run_cmd_max_output_lines`
- `project_tree_max_depth`
- `project_tree_max_entries`

## Logging

```yaml
logging:
  file: autopilot.log
  level: info   # debug|info|warn|error
```

By default logging is file-oriented to avoid TUI disruption.
Autopilot writes to a single leveled log file (no split chat/tools log files).

## TUI

- `max_log_lines`
- `show_raw_envelopes`
