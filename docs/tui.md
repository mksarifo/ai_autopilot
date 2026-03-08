# TUI and Commands

Autopilot uses Bubble Tea for a mission-control terminal UI.

## Dashboard Layout

The current UI is centered on structured mission telemetry, not raw status text.

Main modules:

- `Mission`
- `Timeline`
- `Swarm`
- `Task Graph`
- `Findings`
- `Review Tray`
- `Chat`

The top ribbon shows:

- app state
- workspace
- feature
- execution mode
- phase
- autonomy state
- active roles
- current task
- pending approvals

## Mission Panel

The mission panel shows:

- current summary
- phase and execution metadata
- current task ids or titles
- progress counts
- escalation banner when present

There is no separate escalation panel anymore. Escalations are highlighted inside the mission view.

## Timeline

Timeline entries are driven by structured mission updates plus runtime sub-events:

- orchestrator phase changes
- delegated role sessions
- tool starts and finishes
- model target selection
- verification and review events
- failures and escalations

## Swarm Panel

Swarm shows:

- each role
- active/idle state
- current summary
- selected active model on the active row

## Task Graph

The task graph view is summarized by default so it does not flood the dashboard.

It focuses on:

- what is running now
- blocked tasks
- next queued tasks
- completed counts

When the task graph panel is focused, it expands to show more queue detail.

## Review Tray

The review tray is the approval surface for:

- patch previews
- sensitive tool requests
- interactive spec gates when interactive mode is enabled

## Chat

Chat remains available for prompts and transcript, but it is secondary to mission state during autonomous runs.

## Slash Commands

Supported commands:

- `/help`
- `/workspace`
- `/workspace <path>`
- `/workspace reset`
- `/changes`
- `/changes allow`
- `/changes confirm`
- `/agent`
- `/agent <id>`
- `/clear`
- `/status`
- `/spec`
- `/spec <prompt>`
- `/spec status`
- `/spec stop`
- `/spec resume`
- `/spec use <feature_name>`

Typing `/` opens the dropdown. `Tab` autocompletes the selected command and keeps the cursor at the end of the input.

## Keyboard Controls

- `Ctrl+1`: Mission
- `Ctrl+2`: Timeline
- `Ctrl+3`: Task Graph
- `Ctrl+4`: Review Tray
- `Ctrl+5`: Chat
- `Tab` / `Shift+Tab`: cycle focus
- `PgUp` / `PgDn`: scroll focused panel
- `Home` / `End`: jump within focused panel
- `Up` / `Down`: navigate slash suggestions
- `Enter`: submit input or insert selected slash template
- `Esc`: close slash dropdown
- `Y` / `N`: approve or reject pending requests

## Status Line

The footer status line is derived from current runtime and mission state. It is width-bounded and kept to one rendered line in normal operation.
