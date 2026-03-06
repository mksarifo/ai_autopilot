# TUI and Commands

Autopilot uses Bubble Tea for a reactive terminal UI.

## Panels

The interface is organized into:

- Tools timeline
- Diff panel (collapsible/expandable behavior depending on pending changes)
- Chat panel
- Footer + input

## Streaming UX

- token-by-token streaming in chat
- active model/provider shown during steps
- active parallel sessions shown by agent (header + tools timeline)
- tool calls/results shown in timeline
- confirmation prompts for sensitive actions

## Slash Commands

Typing `/` opens a command dropdown with keyboard navigation.

### Supported Commands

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

### Keyboard Interaction

- `Up/Down`: move dropdown selection
- `Tab`: autocomplete selected command
- `Enter`: insert/execute depending on state
- `Esc`: close dropdown
- `Ctrl+C`: quit app

## Confirmation Rules

Priority order:

1. pending tool/patch confirmations (`Y/N`)
2. spec workflow approval gates (`Y/N`)

## Status Line

Status includes:

- run state
- active agent
- workspace
- model
- step
- token counters

When spec workflow is active, review and clarification gates are phase-specific (for example: Requirements review pending, Design review pending, Tasks review pending) and `/spec status` prints a multi-line summary in chat.
