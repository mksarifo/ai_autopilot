# Contributing

## Setup

```bash
git clone <repo-url>
cd autopilot
cp autopilot.yaml.example autopilot.yaml
go test ./...
```

## Development Guidelines

- Keep `tui` presentation-only.
- Keep runtime logic in `internal/runtime`.
- Keep agents declarative.
- Keep tools deterministic and structured.
- Avoid introducing global mutable state.
- Keep provider/model fallback explicit in config.

## Testing Expectations

Before opening a PR:

```bash
go test ./...
```

If you change tool behavior, add or update focused unit tests.

## Documentation Updates

If behavior changes:

- update root `README.md`
- update relevant docs page in `docs/`
- update docs nav in `docs/assets/app.js` if adding pages

## Security Hygiene

- do not commit API keys
- prefer env vars (`api_key_env`) in config
- keep `run_cmd` allowlist tight

