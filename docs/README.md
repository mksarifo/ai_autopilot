# Documentation Guide

This folder contains the markdown source for the static docs site.

## Structure

- `index.html`: docs shell
- `assets/app.js`: page registry and client-side routing
- `assets/app.css`: docs site styling
- `*.md`: source pages

## Main Pages

- `overview.md`
- `getting-started.md`
- `configuration.md`
- `architecture.md`
- `protocol.md`
- `agents.md`
- `tools.md`
- `tui.md`
- `spec-workflow.md`
- `operations.md`
- `contributing.md`

## Local Preview

```bash
cd docs
python3 -m http.server 8080
```

Open [http://localhost:8080](http://localhost:8080).

## When Updating Docs

1. Edit the markdown page.
2. If you add or rename a page, update `DOCS` in `docs/assets/app.js`.
3. Verify navigation and hash routes still work.
4. Update the root README when behavior changed materially.
