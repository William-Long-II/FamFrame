# Contributing to FamFrame

Thank you for your interest in contributing to **FamFrame**! Whether you're reporting a bug, proposing a feature for busy households, improving docs, or opening a pull request, your help is welcome.

Please note that this project follows our [Code of Conduct](CODE_OF_CONDUCT.md).

---

## Tech Stack & Architecture

FamFrame is intentionally lightweight, self-hostable, and zero-bloat:

- **Backend:** Go 1.26+ (`net/http` standard library routing, `pgx/v5`)
- **Templates:** [`templ`](https://templ.guide/) (type-safe compiled HTML templates in `internal/web/templates/`)
- **Interactivity:** HTMX + Alpine.js (self-hosted in `internal/web/static/js/`)
- **Styling:** Tailwind CSS v4 (`web/input.css` → `internal/web/static/css/app.css`)
- **Database:** PostgreSQL 16 (embedded SQL migrations in `internal/db/migrations/`)
- **Real-time Sync:** Built-in Server-Sent Events (SSE) broker (`internal/sse/`)

---

## Local Development Setup

### Prerequisites

- **Go 1.26+**
- **Node.js 20+** (only needed to compile Tailwind CSS)
- **`templ` CLI** (`go install github.com/a-h/templ/cmd/templ@v0.3.1118`)
- **Docker & Docker Compose** (for PostgreSQL or full-stack local runs)

### Running Locally

1. **Fork and clone** the repository:
   ```bash
   git clone https://github.com/<your-username>/FamFrame.git
   cd FamFrame
   ```

2. **Install CSS dependencies** and build assets:
   ```bash
   npm install
   templ generate
   npm run css:build
   ```

3. **Start the full stack** with Docker Compose:
   ```bash
   docker compose up -d --build
   ```
   FamFrame will be available at `http://localhost:8805`.

4. **Run tests:**
   ```bash
   go test ./...
   ```

---

## Design & Code Guidelines

- **Keep it server-rendered & snappy:** Prefer `templ` + HTMX + minimal Alpine.js state over introducing heavy client-side frameworks.
- **Polish across viewports & themes:** Every UI change should look clean in both **Light & Dark Mode** across mobile (`390px`), tablet (`768px`), and wall-display desktop (`1280px+`) viewports.
- **No native browser dialogs:** Use FamFrame's built-in `data-confirm` / `data-confirm-title` modal attributes instead of `window.confirm()` or `window.alert()`.
- **Safe, idempotent migrations:** Add new schema changes as sequentially numbered SQL files in `internal/db/migrations/` using `IF NOT EXISTS` / `IF EXISTS` guards so upgrades never break existing self-hosted instances.
- **Respect privacy & security:** Never commit `.env` files, API secrets, or personal data. Encrypt any stored credentials using `internal/crypto`.
- **Bump the PWA cache:** If you modify static assets in `internal/web/static/`, increment `CACHE_NAME` in `internal/web/static/sw.js`.

---

## Submitting a Pull Request

1. For large features or architecture changes, please open a [Feature Request](https://github.com/William-Long-II/FamFrame/issues/new?template=feature_request.yml) first so we can align on the approach.
2. Create a descriptive branch from `main` (e.g., `fix/chore-streak-timezone` or `feat/recipe-categories`).
3. Run the verification suite before pushing:
   ```bash
   templ generate
   npm run css:build
   go test ./...
   ```
4. Open a pull request against `main` using the PR template and include screenshots for any UI updates.

Thank you for helping make self-hosted family organization better for everyone!
