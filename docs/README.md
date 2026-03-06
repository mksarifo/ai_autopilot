# Documentation Guide

This folder contains markdown docs and a static web viewer.

## Structure

- `index.html`: docs web app shell
- `assets/app.js`: markdown loader/router
- `assets/app.css`: styles
- `*.md`: source documentation pages

## Local Preview

```bash
cd docs
python3 -m http.server 8080
```

Open:

- [http://localhost:8080](http://localhost:8080)

## Add a New Page

1. Create a markdown file in `docs/`.
2. Register it in `DOCS` array in `docs/assets/app.js`.
3. Verify hash route works:
   - `#/your-slug`

## Hosting

Any static host works:

- GitHub Pages
- Netlify
- Vercel static
- Nginx static directory

