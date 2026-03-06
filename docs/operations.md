# Operations and Troubleshooting

## Logging

Autopilot writes structured logs to file (default: `autopilot.log`).

Configure with:

```yaml
logging:
  file: autopilot.log
  level: info
```

Levels:

- `debug`
- `info`
- `warn`
- `error`

## Startup Checks

On launch, Autopilot performs provider health checks and reports degraded status when needed.

## Common Issues

## All models unavailable

Check:

- provider enabled flags
- API key env vars
- base URLs
- network reachability
- first-token timeout values

## Tool blocked or not allowed

Check:

- current agent allowlist
- tool registration at startup
- runtime safety policies

## `rg` not installed

`rg_search` falls back to a portable in-process search path if ripgrep is unavailable.
Install ripgrep for better performance on large repositories.

## `run_cmd` rejected

Command prefix must match configured allowlist exactly.

## `apply_patch` failures

Typical causes:

- empty diff
- invalid unified diff format
- context mismatch vs current file contents

## Delegation loops

Runtime includes delegation and repeated-tool-error loop guards. If triggered, inspect the prompt and recent tool history in logs.

## Operational Recommendations

- Use per-agent model chains with at least two targets for resilience.
- Keep `first_token_timeout` strict enough for failover.
- Keep `default_step_timeout` bounded for responsiveness.
- Keep `run_cmd` allowlist minimal.
- Avoid committing local credentialed config files.
