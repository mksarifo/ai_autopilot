# Tools and Safety

Autopilot tools are deterministic, JSON-driven, and constrained to repo scope.

## Available Tools

## `project_tree`

- lists files/directories
- respects `.gitignore`
- bounded by depth and entry count

## `rg_search`

- wraps ripgrep (`rg --json`)
- automatically falls back to portable in-process search when `rg` is not installed
- structured match output:
  - file
  - line
  - column
  - text
- supports `glob`, `paths`, `max_results`

## `read_file`

- reads file lines with `offset` + `limit`
- enforces max line/byte boundaries
- returns structured metadata (`total_lines`, `eof`)

## `write_file`

- writes content to a target path
- supports `overwrite` and `create_dirs`
- returns created/overwritten/unchanged flags

## `apply_patch`

- validates unified diff
- returns preview hunks
- preserves newline behavior on write
- supports preview-only mode (`apply=false` or `dry_run=true`)

## `run_cmd`

- executes command arrays only
- command prefix must match allowlist
- bounded timeout and output line limits
- structured stdout/stderr line output

## Safety Guarantees

- all paths resolved under repo root
- no absolute path traversal
- tool allowlist enforced per agent
- workflow-specific write scopes can further restrict writes (for example, spec doc generation path scopes)
- sensitive tools can require explicit confirmation
- patch apply requires confirmation unless policy overrides

## Tool Error Behavior

Tool failures are surfaced as structured `tool_result` errors in-loop.
Runtime loop guards prevent repeated identical tool failure loops from running indefinitely.
