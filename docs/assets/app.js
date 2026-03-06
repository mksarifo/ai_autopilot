const DOCS = [
  { slug: "overview", title: "Overview", file: "overview.md" },
  { slug: "getting-started", title: "Getting Started", file: "getting-started.md" },
  { slug: "configuration", title: "Configuration", file: "configuration.md" },
  { slug: "architecture", title: "Architecture", file: "architecture.md" },
  { slug: "protocol", title: "Envelope Protocol", file: "protocol.md" },
  { slug: "agents", title: "Agents and Routing", file: "agents.md" },
  { slug: "tools", title: "Tools and Safety", file: "tools.md" },
  { slug: "tui", title: "TUI and Commands", file: "tui.md" },
  { slug: "spec-workflow", title: "Spec Workflow", file: "spec-workflow.md" },
  { slug: "operations", title: "Operations and Troubleshooting", file: "operations.md" },
  { slug: "contributing", title: "Contributing", file: "contributing.md" }
];

const navEl = document.getElementById("nav");
const titleEl = document.getElementById("doc-title");
const pathEl = document.getElementById("doc-path");
const contentEl = document.getElementById("content");
const searchEl = document.getElementById("nav-search");
const prevEl = document.getElementById("prev-doc");
const nextEl = document.getElementById("next-doc");
const themeToggleEl = document.getElementById("theme-toggle");

let filterQuery = "";

function getSlugFromHash() {
  const raw = window.location.hash.trim();
  if (!raw || raw === "#") {
    return "overview";
  }
  const clean = raw.replace(/^#\/?/, "");
  return clean || "overview";
}

function getDocBySlug(slug) {
  return DOCS.find((d) => d.slug === slug) || DOCS[0];
}

function sanitizeHTML(html) {
  if (window.DOMPurify && typeof window.DOMPurify.sanitize === "function") {
    return window.DOMPurify.sanitize(html);
  }
  return html;
}

function filteredDocs() {
  const q = filterQuery.trim().toLowerCase();
  if (!q) {
    return DOCS;
  }
  return DOCS.filter((doc) => {
    return doc.slug.includes(q) || doc.title.toLowerCase().includes(q) || doc.file.toLowerCase().includes(q);
  });
}

function renderNav(activeSlug) {
  const docs = filteredDocs();
  navEl.innerHTML = "";
  if (docs.length === 0) {
    const empty = document.createElement("div");
    empty.className = "empty-nav";
    empty.textContent = "No matching pages.";
    navEl.appendChild(empty);
    return;
  }

  for (const doc of docs) {
    const a = document.createElement("a");
    a.className = "nav-link";
    if (doc.slug === activeSlug) {
      a.classList.add("active");
    }
    a.href = `#/${doc.slug}`;
    a.textContent = doc.title;
    navEl.appendChild(a);
  }
}

function updatePrevNext(activeSlug) {
  const idx = DOCS.findIndex((doc) => doc.slug === activeSlug);
  const prev = idx > 0 ? DOCS[idx - 1] : null;
  const next = idx >= 0 && idx < DOCS.length - 1 ? DOCS[idx + 1] : null;

  prevEl.disabled = !prev;
  nextEl.disabled = !next;

  prevEl.title = prev ? `Go to ${prev.title}` : "No previous page";
  nextEl.title = next ? `Go to ${next.title}` : "No next page";

  prevEl.onclick = prev ? () => { window.location.hash = `#/${prev.slug}`; } : null;
  nextEl.onclick = next ? () => { window.location.hash = `#/${next.slug}`; } : null;
}

function applyTheme(theme) {
  const normalized = theme === "dark" ? "dark" : "light";
  document.documentElement.setAttribute("data-theme", normalized);
  if (themeToggleEl) {
    themeToggleEl.textContent = normalized === "dark" ? "Light" : "Dark";
  }
  window.localStorage.setItem("autopilot_docs_theme", normalized);
}

function initTheme() {
  const saved = window.localStorage.getItem("autopilot_docs_theme");
  if (saved === "dark" || saved === "light") {
    applyTheme(saved);
    return;
  }
  const systemDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
  applyTheme(systemDark ? "dark" : "light");
}

async function loadDoc() {
  const slug = getSlugFromHash();
  const doc = getDocBySlug(slug);
  renderNav(doc.slug);
  updatePrevNext(doc.slug);

  titleEl.textContent = doc.title;
  pathEl.textContent = doc.file;
  contentEl.innerHTML = "<p>Loading...</p>";

  try {
    const response = await fetch(`./${doc.file}`);
    if (!response.ok) {
      throw new Error(`HTTP ${response.status}`);
    }
    const md = await response.text();
    if (!window.marked || typeof window.marked.parse !== "function") {
      contentEl.innerHTML = `<div class="error">Markdown renderer not loaded.</div><pre>${md}</pre>`;
      return;
    }
    const html = window.marked.parse(md, {
      mangle: false,
      headerIds: true,
      breaks: false
    });
    contentEl.innerHTML = sanitizeHTML(html);
  } catch (err) {
    contentEl.innerHTML = `<div class="error">Failed to load ${doc.file}: ${String(err)}</div>`;
  }
}

window.addEventListener("hashchange", loadDoc);

window.addEventListener("DOMContentLoaded", () => {
  initTheme();

  if (themeToggleEl) {
    themeToggleEl.addEventListener("click", () => {
      const current = document.documentElement.getAttribute("data-theme");
      applyTheme(current === "dark" ? "light" : "dark");
    });
  }

  if (searchEl) {
    searchEl.addEventListener("input", (ev) => {
      filterQuery = String(ev.target.value || "");
      renderNav(getSlugFromHash());
    });
  }

  loadDoc();
});

