# Contributing

## Setup

```bash
git clone <repo-url>
cd autopilot
cp autopilot.yaml.example autopilot.yaml
go test ./...
go vet ./...
```

## Development Guidelines

- keep TUI rendering and input handling in `internal/tui`
- keep orchestration and loop logic in `internal/runtime`
- keep `/spec` workflow logic in `internal/specflow`
- keep agents declarative in `internal/agents`
- keep tools deterministic and JSON-shaped in `internal/tools`
- avoid widening command or write privileges casually

## Testing Expectations

Before opening a PR:

```bash
go test ./...
go vet ./...
```

Add focused unit tests when changing:

- tool behavior
- specflow validation or retry logic
- TUI reducer/render behavior
- provider or protocol handling

## Documentation Expectations

When behavior changes:

- update [README.md](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/README.md)
- update the relevant page in [docs/](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs)
- update [docs/assets/app.js](/Users/kleiser_sarifo/IdeaProjects/agents-and-stuff/docs/assets/app.js) if you add or rename a docs page

## Security Hygiene

- do not commit credentials
- prefer environment variables over literal API keys
- keep `run_cmd` allowlists narrow
- be careful when changing write-scope or sandbox behavior
