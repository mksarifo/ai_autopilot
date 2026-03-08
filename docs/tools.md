# Tools and Safety

Autopilot tools are deterministic, JSON-driven, and constrained to repository scope.

## Available Tools

### `project_tree`

- lists files and directories
- respects ignore rules
- bounded by depth and entry count

### `rg_search`

- uses ripgrep when available
- falls back to in-process search when `rg` is missing
- returns structured matches with path, line, column, and text

### `read_file`

- reads file content by line window
- returns metadata such as total lines and EOF state

### `write_file`

- writes file content
- supports `overwrite`
- supports `create_dirs`
- now respects `create_dirs=false` strictly

### `apply_patch`

- validates unified diffs
- supports preview and apply paths
- runtime includes recovery for some malformed model-generated diffs

### `run_cmd`

Canonical args shape:

```json
{
  "command": ["go", "test", "./..."],
  "dir": "sandbox",
  "timeout_seconds": 20
}
```

- command prefix must match allowlist
- working directory is repo-relative
- output is line-bounded
- execution goes through a command-executor abstraction

## Safety Guarantees

- repo-root path enforcement
- symlink-safe path resolution
- per-agent tool allowlists
- task-level write scopes for autonomous execution
- approval flow for sensitive tools
- patch preview/approval flow when required

## Path Safety

File tools do more than simple lexical checks:

- resolve paths under repo root
- reject symlink escapes
- block writes outside the allowed workflow scope

This applies to:

- `read_file`
- `write_file`
- `apply_patch`
- `run_cmd` working directories

## Runtime Recovery

Runtime contains recovery and normalization for common model failures:

- malformed `tool_call.args.json` wrappers
- broken `apply_patch` payloads in some recoverable cases
- repeated identical tool failure loop detection
- `run_cmd` arg canonicalization

The goal is to salvage common provider-constrained output without silently changing intent.

## Operational Recommendations

- keep `run_cmd_allowlist` narrow
- give `run_cmd` only to roles that actually need it, usually `tester`
- keep `project_tree` and `rg_search` available to read-mostly roles
- use `write_file` for new files and `apply_patch` for existing-file edits
