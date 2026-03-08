# Operations and Troubleshooting

## Logging

Autopilot writes structured logs to `autopilot.log` by default.

Useful config:

```yaml
logging:
  file: autopilot.log
  level: debug
  also_stderr: false
```

Use `debug` when diagnosing provider, specflow, or TUI issues.

## Startup Health

On launch, Autopilot performs provider health checks and records the result in logs and startup UI state.

This does not guarantee later model availability. It only confirms the provider looked reachable at startup.

## Common Issues

### All models failed

Check:

- API keys
- provider base URLs
- current model IDs
- network reachability
- `runtime.first_token_timeout`

If you see frequent document-generation failures on long prompts, increase `first_token_timeout`.

### `document generation failed`

Common causes:

- provider timeouts
- protocol-invalid model output
- document validator rejection

Look at `spec_doc_generation_attempt`, `spec_doc_generated`, `spec_doc_validation_error`, and `spec_failed` in the log.

### `run_loop: model finalized without successful write operations`

The model produced a final response without performing the required `write_file` or edit tool call. This is usually prompt/protocol drift, not a tool failure.

### `exhausted retry budget`

This usually means one task kept failing in a deterministic way:

- bad write scope
- repeated malformed patch
- blocked command
- provider instability during the same task

Inspect the task id and the immediately preceding `autonomous_task_attempt_failed` entries.

### `write blocked by workflow path scope`

The current autonomous task is trying to edit outside its allowed write scope. Check the relevant task node in `tasks.json` and the editor prompt for that task.

### `apply_patch` failures

Typical causes:

- malformed unified diff
- context mismatch with current file
- missing file headers

Runtime can recover some malformed payloads, but not all of them.

### `run_cmd` rejected

The command prefix did not match the configured allowlist, or the active role was not permitted to run commands.

### Slash dropdown or TUI oddities

If behavior changed after code updates, restart the app. The TUI is not hot-reloaded.

## Resume Guidance

Use `/spec resume` for:

- interrupted document generation
- interrupted autonomous execution
- transient provider/connectivity issues

If the workflow is stopped on a real escalation, resume will show the blocked state until the underlying issue is fixed.

## Operational Recommendations

- keep at least two model targets in important agent chains
- keep `run_cmd` restricted to `tester` unless there is a strong reason not to
- review local config for invalid or outdated model names
- restart the app after changing config or updating binaries
