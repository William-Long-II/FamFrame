# FamFrame

[![License: MIT](https://img.shields.io/badge/License-MIT-2F7D62.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/William-Long-II/FamFrame?color=D45F43)](https://github.com/William-Long-II/FamFrame/releases)
[![Docker GHCR](https://img.shields.io/badge/Docker-GHCR%20amd64%20%7C%20arm64-2563EB.svg)](https://github.com/William-Long-II/FamFrame/pkgs/container/famframe)
[![Buy Me a Coffee](https://img.shields.io/badge/Buy%20Me%20a%20Coffee-Support-FFDD00?logo=buy-me-a-coffee&logoColor=000)](https://buymeacoffee.com/darkomenzz)

A self-hosted, subscription-free **Digital Family Wall Planner & Ambient Photo Frame** built in **Go + `templ` + HTMX + Alpine.js + Tailwind CSS + PostgreSQL**.

Designed to run on a single Docker host (including Raspberry Pi `arm64` and standard `amd64` servers) and work seamlessly on wall-mounted touchscreens (old tablets, Fire tablets, Raspberry Pi touch displays, spare monitors) as well as phones and laptops across Android, Windows, ChromeOS, and Apple iOS/iPadOS via Progressive Web App (PWA) install.

---

## Screenshots

![FamFrame Kitchen Today Dashboard](docs/screenshots/today-light.png)

| Unified Family Calendar (Light Mode) | Chores & Rewards (Dark Mode) |
| :---: | :---: |
| ![FamFrame Calendar](docs/screenshots/calendar-light.png) | ![FamFrame Chores Dark Mode](docs/screenshots/chores-dark.png) |
| **Multi-Store Lists & Quantities** | **Open Family Map & School Bus Alerts (Dark Mode)** |
| ![FamFrame Lists](docs/screenshots/lists-light.png) | ![FamFrame Map & Bus Dark Mode](docs/screenshots/map-dark.png) |

---

## Features

- **Kitchen "Today" Wall Dashboard (`/today`)** — At-a-glance family home screen combining a **5-Day Weather Forecast** (current temp, daily High/Low, and rain probability via Open-Meteo with zero API keys), Today's Schedule, Tomorrow Preview, Tonight's Dinner & Menu, live Kid Chore Progress bars, **Pinned Fridge Notes**, **Event Countdowns**, Family Map whereabouts, and Grocery Snapshot.
- **Unified Family Calendar & Global Support** — Day, Week, Month, and Agenda views with configurable **Sunday or Monday week start**, full regional **IANA timezone support**, color-coded member filters, recurring events (`RRULE`), **30-second Quick Connect (Secret iCal links)** for Google/Outlook/Apple, plus an **In-App Two-Way OAuth Setup Wizard** (AES-256-GCM encrypted in PostgreSQL — no SSH or `.env` editing required).
- **Chore Chart & Customizable Reward Store** — Side-by-side member columns with live progress bars, daily/weekday/weekend/specific-days/one-off schedules, custom reward currency (`★ Stars`, `🪙 Coins`, `💎 Gems`, `🏆 Points`), manual parent bonus/deduction adjustments, and **quantity & reset-window limits** (*daily, weekly, monthly, one-time*, household-shared or per-person).
- **Weekly Meal Planner & 1-Click Recipe URL Import** — 7-day Breakfast, Lunch, Dinner, and Snack board with editable saved family recipes, **instant Recipe URL Auto-Import** (parses `schema.org/Recipe` JSON-LD from AllRecipes, Budget Bytes, Serious Eats, NYT Cooking, and recipe blogs), and 1-tap **"Send to Grocery List"** that auto-parses and merges ingredient quantities (`2 lbs` + `1 lb` → `3 lbs`).
- **Multi-Store Shared Lists & Shopping Trips** — Grocery, Store-specific (*Costco*, *Target*, *Aldi*, etc.), Family To-Do, Packing, and custom lists synced live via Server-Sent Events (SSE), with item **quantities & `−/+` steppers**, **Complete Shopping Trip**, **Past Trips** history, **1-tap Frequent Staples**, and **Copy List**.
- **Open Family Map & Live School Bus Tracker** — Self-hosted Leaflet + OpenStreetMap map with **OwnTracks** (Android/iOS) and generic JSON webhook location sharing, auto-geofenced **Saved Places** (*Home, School, Work*), 1-tap browser check-in, and an Android notification webhook bridge for **Where'sTheBus** (via MacroDroid or Tasker) with a live Wall Display Bus Alert Banner.
- **Smart-Shuffle Ambient Photo Frame & Auto-Sync** — Automatically sync photos every 15 minutes from a self-hosted **Immich album** (including HEIC!) or a read-only mounted **NAS / Syncthing folder** (`/data/watch`), or upload directly (JPEG, PNG, WebP, GIF) with pure-Go **EXIF auto-orientation** and SHA-256 **duplicate detection**. Features a CSPRNG **Shuffle-Bag** engine (zero repeats across cycles/restarts), **Ambient Blur-Fill** full-photo framing, live Prev/Pause/Next & swipe controls, 1-tap Rotate & Lightbox, Clock + Weather + "Up Next" overlay, and **Night Auto-Dim** sleep hours.
- **Passkeys, SSO, Wall Kiosk & Hardened Self-Hosting** — Sign in with **Passkeys (Face ID / Touch ID / Android / Windows Hello)**, **Google**, **Microsoft**, or self-hosted **OIDC (Authentik, Authelia, Pocket ID, Keycloak)**; pair wall displays via **QR code** with HMAC-signed **Parent PIN** lock; organized **5-Tab Settings Console**; **1-click JSON Backup Export**; built-in **Update Checker**; 5 accent themes; 12h/24h clock; and zero-flash per-device **Light / Dark Mode**.

---

## Architecture & Stack

| Component | Technology |
| :--- | :--- |
| Backend | Go 1.26+ (`net/http` stdlib router, background sync goroutines, SSE broker, gzip compression) |
| Templates & UI | `templ` + HTMX + Alpine.js + Leaflet (all vendored locally) + Tailwind CSS v4 |
| Database | PostgreSQL 16 (`pgx/v5`, embedded SQL auto-migrations on startup) |
| Security | Zero-shell `FROM scratch` non-root container (`~27 MB`, `~4 MB` RAM), Argon2id password/PIN hashing, AES-256-GCM encryption at rest, signed PIN cookies, CSRF origin guard, SSRF-safe HTTP client, auth rate limiting, security headers |
| Weather | Open-Meteo (zero API key required, 5-day forecast + precipitation %, server-side 15-minute cache) |
| Deployment | Multi-arch (`linux/amd64` + `linux/arm64`) scratch Docker image + `postgres:16-alpine` |

---

## Self-Hosting Installation Guide (Docker Compose)

### Prerequisites
- A Linux VPS, Raspberry Pi, NAS, or PC with **Docker** and **Docker Compose** installed.
- *(Recommended for mobile access & OAuth sync)* A domain or subdomain (e.g., `famframe.yourdomain.com`) pointed at your server with HTTPS via **Caddy**, **Nginx**, or **Traefik**.

### 1. Quick Start with Pre-Built Docker Image (Recommended)

No Go or Node toolchain required — multi-architecture images (`linux/amd64` and `linux/arm64`) are published automatically to GitHub Container Registry:

```bash
mkdir -p /opt/famframe && cd /opt/famframe
curl -fsSLO https://raw.githubusercontent.com/William-Long-II/FamFrame/main/docker-compose.prod.yml
mv docker-compose.prod.yml docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/William-Long-II/FamFrame/main/.env.example
cp .env.example .env
```

*(Prefer building from source? Clone the repo instead: `git clone https://github.com/William-Long-II/FamFrame.git && cd FamFrame && cp .env.example .env`)*

### 2. Configure `.env`

Copy the example environment file and generate a 32-byte encryption key:

```bash
cp .env.example .env
openssl rand -hex 32
```

Edit `.env` with your production values:

```dotenv
# Public URL used for QR pairing links and OAuth callbacks (no trailing slash)
BASE_URL=https://famframe.yourdomain.com
HOST_PORT=8805

# PostgreSQL credentials
POSTGRES_USER=famframe
POSTGRES_PASSWORD=replace_with_strong_password
POSTGRES_DB=famframe

# 64-character hex string (output of `openssl rand -hex 32`)
APP_ENCRYPTION_KEY=replace_with_64_hex_chars

# Set to true when serving behind HTTPS
COOKIE_SECURE=true

# Optional: Google Calendar Two-Way Sync (one-time server setup)
GOOGLE_CLIENT_ID=
GOOGLE_CLIENT_SECRET=

# Optional: Microsoft Outlook Two-Way Sync (one-time server setup)
MICROSOFT_CLIENT_ID=
MICROSOFT_CLIENT_SECRET=
MICROSOFT_TENANT_ID=common
```

### 3. Start the Stack

Using the pre-built GHCR image:

```bash
docker compose pull
docker compose up -d
```

*(Or if building from a cloned repo: `docker compose up -d --build`)*

FamFrame will wait for PostgreSQL to become healthy, automatically apply all SQL migrations on startup, and listen on `127.0.0.1:8805` (configurable via `HOST_PORT`).

Verify it's healthy:

```bash
curl http://127.0.0.1:8805/healthz
# ok
```

### 4. Reverse Proxy with Automatic HTTPS (Caddy Example)

Add a block to `/etc/caddy/Caddyfile`:

```caddyfile
famframe.yourdomain.com {
    request_body {
        max_size 64MB
    }
    reverse_proxy 127.0.0.1:8805 {
        flush_interval -1
    }
}
```

Reload Caddy:

```bash
sudo systemctl reload caddy
```

*(Caddy automatically provisions and renews TLS certificates and supports SSE streams out of the box. If using Nginx, ensure `proxy_buffering off;` and `proxy_http_version 1.1;` are set on `/events` for live SSE sync.)*

### 5. First-Run Guided Setup Wizard
1. Open `https://famframe.yourdomain.com` in your browser and create your household + parent admin account.
2. FamFrame automatically launches the **4-Step Guided Setup Wizard**:
   - **Step 1 — Home & Look:** Set your weather city (5-day forecast), °F/°C, 12h/24h clock, Sun/Mon week start, and accent color.
   - **Step 2 — Your Family:** Add your partner & kids (with optional 1-click starter chores & rewards so the board feels alive immediately).
   - **Step 3 — Calendar Sync:** Connect Google, Outlook, or Apple calendars in 30 seconds (or skip for later).
   - **Step 4 — Pair Wall Display:** Scan the ready-to-go QR code with your kitchen tablet and launch your Today Dashboard!

---

## Setting Up a Wall Display (Kiosk Mode)

1. Open **Settings → Wall Kiosk Displays** on your phone or laptop and click **Generate Pairing QR & Code**.
2. Scan the QR code with your wall tablet's camera (or open `https://famframe.yourdomain.com/pair` and type the 6-digit code), then tap **Connect Wall Frame**.
3. Install as a fullscreen app:
   - **Android / Fire Tablet:** Chrome menu → *Add to Home screen* (or use **Fully Kiosk Browser** for true always-on wall mounting).
   - **iPad / iPhone:** Safari Share button → *Add to Home Screen*.
   - **Raspberry Pi / Mini PC:** Launch Chromium in kiosk mode:
     ```bash
     chromium-browser --kiosk --noerrdialogs --disable-infobars https://famframe.yourdomain.com/calendar
     ```

---

## Calendar Sync Setup (One-Time Server Admin Setup)

Once you configure OAuth credentials in `.env`, **no family member ever touches developer consoles or redirect URIs**—they simply click **Connect Google** or **Connect Outlook** in Settings, sign in, and pick which calendars to sync.

### Google Calendar (Two-Way Sync)
1. Go to [Google Cloud Console](https://console.cloud.google.com/) and create a project.
2. Enable the **Google Calendar API**.
3. Configure the **OAuth Consent Screen** (External → Testing mode; add your family's Gmail addresses under **Test users** so no public app verification is needed).
4. Create an **OAuth Client ID** (Application type: *Web application*) with Authorized Redirect URI:
   ```text
   https://famframe.yourdomain.com/settings/calendars/google/callback
   ```
5. Put `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` in `.env` and restart: `docker compose up -d app`.

### Microsoft Outlook (Two-Way Sync via Microsoft Graph)
1. Go to [Microsoft Entra Admin Center](https://entra.microsoft.com/) → **App registrations** → **New registration**.
2. Supported account types: **Accounts in any organizational directory and personal Microsoft accounts** (`common`).
3. Add Redirect URI (Platform: *Web*):
   ```text
   https://famframe.yourdomain.com/settings/calendars/outlook/callback
   ```
4. Under **API permissions**, add Delegated permissions: `User.Read`, `Calendars.ReadWrite`, `offline_access`.
5. Under **Certificates & secrets**, create a Client Secret and put `MICROSOFT_CLIENT_ID` and `MICROSOFT_CLIENT_SECRET` in `.env`, then restart: `docker compose up -d app`.

### Apple iCloud / School / Sports Calendars (`.ics` Feeds)
No OAuth keys required—just paste any public or shared `https://` or `webcal://` `.ics` URL directly under **Settings → Calendar Sync**.

---

## Updating & Backups

FamFrame includes a built-in **Version & Update Checker** under **Settings → About FamFrame & Updates** that lets parents know whenever a new GitHub Release is published.

### Updating (Pre-Built Docker Image)
```bash
docker compose pull
docker compose up -d
```
PostgreSQL schema migrations run automatically on startup. You can pin a specific release in `.env` with `FAMFRAME_VERSION=v1.0.0` (defaults to `latest`), or pair with [Watchtower](https://containrrr.dev/watchtower/) / [Diun](https://crazymax.dev/diun/) if you prefer automated container update alerts.

### Updating (Built From Source)
```bash
git pull
docker compose up -d --build
```

### Backing Up Data
FamFrame stores all state in two Docker volumes: `famframe_pgdata` (PostgreSQL) and `famframe_photos` (uploaded family photos).

```bash
# Backup PostgreSQL database
docker compose exec -T db pg_dump -U famframe famframe > famframe_backup_$(date +%F).sql

# Backup uploaded photos volume
docker run --rm -v famframe_famframe_photos:/data -v $(pwd):/backup alpine \
  tar czf /backup/famframe_photos_$(date +%F).tar.gz -C /data .
```

---

## Local Development

### Prerequisites
- Go 1.26+
- [`templ`](https://templ.guide/) (`go install github.com/a-h/templ/cmd/templ@v0.3.1118`)
- Node.js 20+ (only for building Tailwind CSS)
- PostgreSQL 16 (or run `docker compose up -d db`)

### Run Locally
```bash
cp .env.example .env
npm install
templ generate
npm run css:build
go test ./...
go run ./cmd/famframe
```

On Windows PowerShell, you can also use `./dev.ps1` (or `./dev.ps1 -BuildOnly`).

---

## Support & License

FamFrame is free and open-source under the [MIT License](LICENSE). If FamFrame replaces a paid wall calendar subscription in your home and you'd like to support ongoing development:

[![Buy Me a Coffee](https://img.shields.io/badge/Buy%20Me%20a%20Coffee-buymeacoffee.com%2Fdarkomenzz-FFDD00?style=for-the-badge&logo=buy-me-a-coffee&logoColor=000)](https://buymeacoffee.com/darkomenzz)
