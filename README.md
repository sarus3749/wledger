<p align="center">
  <img src="website/static/img/wledger-logo.png" alt="WLEDger Logo" width="500">
</p>
<div align="center">

[![CI](https://github.com/sarus3749/wledger/actions/workflows/ci.yml/badge.svg)](https://github.com/sarus3749/wledger/actions/workflows/ci.yml) [![Docker image](https://img.shields.io/badge/ghcr.io-sarus3749%2Fwledger-2496ED?logo=docker&logoColor=white)](https://github.com/sarus3749/wledger/pkgs/container/wledger) [![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)

</div>

> **A self-hosted inventory for makers, with a friendlier UI and a richer API.**
> *This is a fork of [tuxedocurly/wledger](https://github.com/tuxedocurly/wledger). All credit for the original project goes to its author.*

## What is WLEDger?

WLEDger (WLED + Ledger) is a modern, high-performance inventory system designed specifically for electronics hobbyists, makers, and labs. It solves the problem of "I know I have this part, but where is it?" by integrating with **WLED** controllers.

When you search for a component, WLEDger doesn't just tell you "Bin A1" — **it lights up the specific bin on your storage rack.**

<details>
<summary><strong>Why I Made WLEDger</strong></summary>
I have hundreds of electronic components in my lab. I couldn't remember what parts I had or where they were stored, leading to over-buying and under-utilizing. I wanted a system that solved these problems and got me back to doing what I love: making!
<br><br>
Existing tools were expensive, closed source, or lacking in features and WLED integration. WLEDger bridges these gaps, providing a purpose-built, open-source inventory manager that's simple to use and feature-rich.
</details>

---

## What this fork adds

This fork layers on features that were missing for day-to-day use. Everything below is merged into `main` and published as a Docker image.

**Parts**
- **Duplicate a part** (image copy, tags, links, attached documents and stock quantities).
- **Quick +/- stock buttons** straight from the inventory list, with audit logging.
- **Per-part critical stock level.** Parts without one keep the previous automatic rule.
- **Full images, no cropping**: thumbnails and the part page show the whole component instead of a zoomed square.
- **Paste an image** (Ctrl+V) or **take a photo with your device camera**, then crop and rotate freely in the built-in editor.
- **Currency setting** for prices.

**Storage**
- **Drawer width and height** (like `colspan` / `rowspan`) so racks look like the real thing; overlaps are rejected.
- **Compound containers** with several sections of different widths.
- **Unsaved-changes warning:** leaving the part form, the settings or the rack editor with edits that were not saved asks for confirmation first.
- **Add an existing part** to a drawer, not only create a new one.
- **Stock count by location**: walk through drawers one by one, enter what you counted, validate and move to the next. The counted quantity replaces the stock and every change is audited.

**Lighting**
- **Stock count lights the drawers:** the drawer being counted is lit steadily and every other drawer holding the same part, in any rack, blinks in another colour.
- **Configurable states and patterns** (Settings → LEDs & colours): colour, pattern (steady, blinking, fast blinking, pulsing) and on/off for each state: locate, the three stock levels, the drawer being counted, other drawers with the same part, and empty drawers. Switching the stock-level colouring off is possible too.
- **Light empty drawers:** one button in the sidebar lights every drawer that holds no stock.

**Dashboard**
- Optional **rack view with the real drawer layout**; hover a drawer to see its contents with images (enable it in Settings).

**Projects**
- **Attach a project to a GitHub repository** (`owner/repo` or any github.com URL). Pushing the BOM to it is planned.

**API**
- Parts carry a free-text `sourcing` field (order, seller, price paid) next to the technical `description`.
- Upload, copy from another part (`{"copy_from_part_id": N}`) and delete part images (`POST` / `DELETE /api/v1/parts/{id}/image`), create/list/delete containers (including compound ones) and edit bins (`PATCH /api/v1/bins/{id}`: rename and/or resize with `col_span` / `row_span`; overlaps return 409) and delete empty bins (`DELETE /api/v1/bins/{id}`; 409 if the bin still holds stock). Projects and BOMs are fully manageable: `GET/POST /api/v1/projects`, `GET/PATCH/DELETE /api/v1/projects/{id}` (`?boards=N` evaluates stock and shortages for N boards), `GET/POST /api/v1/projects/{id}/bom`, `PATCH/DELETE /api/v1/projects/{id}/bom/{item_id}` (`"part_id": null` unlinks the inventory part), `POST /api/v1/projects/{id}/bom/import` (CSV body or multipart `file`) and `POST /api/v1/projects/{id}/bom/{item_id}/locate`. Project summaries include `github_repo`.

**Delivery**
- A GitHub Actions workflow builds and publishes a `linux/amd64` image to GHCR, and static assets carry a content hash so a reverse proxy never serves stale files.

---

## Core Features

### Visual LED Locating System (WLED v2)

Connect your WLED-powered LED strips or matrices to your storage — or manage controller-less storage racks natively.

- **MCP server (`/mcp`):** the REST API is also exposed as a Model Context Protocol server (Streamable HTTP, same `Authorization: Bearer wlg_...` tokens and scopes) so AI assistants can search the inventory, adjust stock, light drawers and manage projects and BOMs. Example: `claude mcp add --transport http wledger https://your-host/mcp --header "Authorization: Bearer wlg_..."`. Tool calls replay the REST API in-process, so validation and audit logging (source "api") are identical.
- **Audit log source:** every audit entry records whether the action came from the website or from the REST API (a bearer token), with a badge and a filter in the Audit Logs page. Entries older than this feature show as website.
- **Safe LED Auto Map:** the painter's "Auto Map" buttons only renumber LEDs on existing drawers; they never move, rename, resize or add drawers on a rack that already has a layout (they populate a rack only when it is empty).
- **Visual Locate, Multi-LED & X/Y Crosshair Bins:** Click "Locate" on a part and its bin glows instantly — supporting 1-LED-per-bin grids, multi-LED wide bins (`Width >= 1`), and front-mounted **X/Y Crosshair (2-Strip)** perimeter layouts (`Cols + Rows` LEDs across 1 or 2 GPIOs).
- **Standalone Containers:** Create and organize controller-less containers without any fake controller IP workarounds, mount them on Dashboard Walls, and attach/detach them to WLED controllers anytime.
- **mDNS Auto-Discovery & Health Polling:** Discover `_wled._tcp.local.` devices on your LAN automatically, self-heal DHCP IP changes matched by MAC address, and keep Online/Offline controller status fresh via configurable background polling and one-click refresh.
- **Controller Editing & State Restoration:** Configure HTTP ports, per-controller **UDP Realtime (DNRGB)** streaming, pre-locate WLED state snapshots with automatic restoration, or fall back to an **Idle Preset ID** when locating finishes.
- **Stock-Health Locate Colors:** Optionally illuminate located bins using stock status colors (`OK`, `Low`, `Critical`) alongside custom Walls / Dashboards.

### Powerful Inventory & 2D Supplier Barcode Scanning

- **Fast Search:** Instant results using pure-Go SQLite **FTS5** (Full-Text Search) with safe query sanitization for technical part strings like `ESP32-S3`, `0.1uF`, or `10k/1%`.
- **2D Supplier Bag Scanning:** Scan or paste **DigiKey** and **Mouser** ANSI MH10.8.2 / TIA-1063 DataMatrix/PDF417 labels, **LCSC** QR/DataMatrix labels, and 1D barcodes (EAN/UPC/Code128) to auto-fill MPN, Manufacturer, Supplier, and detect existing parts.
- **Built-In Mobile Camera Scanner:** Uses native `BarcodeDetector` with `html5-qrcode` fallback. Enable built-in self-signed HTTPS (`WLEDGER_TLS_SELF_SIGNED=true`) so mobile devices on your LAN have camera & clipboard access out of the box.
- **Rich Data & Tagging:** Store datasheets (PDFs), thumbnails, external links, cost data, and flexible tags.

### Projects & BOM Kitting ("Pick Mode")

- **KiCad & CSV BOM Import:** Upload or paste a BOM and auto-link rows to inventory by MPN, barcode, or part name.
- **Multi-Board Shortage Tracking:** Calculate component availability and shortages for `N` boards at a glance.
- **Pick Mode (`Locate All`):** Light up every bin needed for a project simultaneously across all WLED controllers, or locate individual BOM lines.
- **Atomic Project Builds:** Verify full BOM stock in a single transaction, deduct inventory across bins, and record full audit logs.

### REST API v1 & Personal Access Tokens

- **Scoped API Tokens:** Create `wlg_...` personal access tokens (`read`, `write`, `admin` scopes with optional expiry) in Settings, stored as SHA-256 hashes at rest.
- **JSON REST API (`/api/v1/*`):** Automate inventory queries, low-stock checks, stock adjustments, 2D barcode parsing, WLED locating, and project builds using `Authorization: Bearer wlg_...`.

### LLM Prompt Templates, Security & Backups

- **Inspiration Prompts:** Generate structured prompts populated with your live inventory for Gemini, ChatGPT, Claude, or local LLMs.
- **Hardened Auth & RBAC:** Admin, Editor, Viewer, and optional Guest roles, CSRF protection, login rate limiting, protected document/image uploads, and full audit logging.
- **Portable Backups & Bulk Import:** Export/restore full ZIP backups and bulk-import parts via CSV (including standalone containers).

### Localization

WLEDger supports 8 languages out of the box (embedded directly into the binary):

- English (`en`)
- German / Deutsch (`de`)
- Spanish / Español (`es`)
- French / Français (`fr`)
- Italian / Italiano (`it`)
- Portuguese / Português - Brasil (`pt-BR`)
- Russian / Русский (`ru`)
- Simplified Chinese / 简体中文 (`zh`)

> Non-English translations may contain inaccuracies. If you notice any translation errors or have suggestions for improvements, please [file an issue on GitHub](https://github.com/sarus3749/wledger/issues).

---

## The Tech Stack

WLEDger V2 is built as a self-contained, single-binary application with zero external runtime dependencies:

- **Backend:** [Go](https://go.dev/) (1.25+) — Pure-Go static compilation (`CGO_ENABLED=0`), embedded assets, locales, and migrations.
- **Database:** Pure-Go [SQLite](https://www.sqlite.org/) (`modernc.org/sqlite` with FTS5) + `sqlc` + `goose`.
- **Frontend:** [Templ](https://templ.guide/) + [HTMX](https://htmx.org/) + [Alpine.js](https://alpinejs.dev/) (all vendor JS bundled offline).
- **Styling:** [Tailwind CSS v4](https://tailwindcss.com/) + [DaisyUI v5](https://daisyui.com/).
- **Hardware:** [WLED](https://kno.wled.ge/) JSON API + UDP Realtime DNRGB + mDNS auto-discovery.

---

## Install WLEDger

### Option 1: Docker (Recommended)

The easiest way to run WLEDger is via Docker. The image is published at `ghcr.io/sarus3749/wledger:latest` (`linux/amd64`; it is public, no login required). The container runs as a hardened non-root user (`wledger`) with all static assets, locales, and database migrations embedded inside the binary.

1. Create a directory for your WLEDger data:

```bash
mkdir -p wledger/data wledger/uploads && cd wledger
```

2. Create `docker-compose.yaml`:

```yaml
services:
  wledger:
    image: ghcr.io/sarus3749/wledger:latest
    container_name: wledger
    ports:
      - "8080:8080"
    # Optional: enable built-in HTTPS for mobile camera scanning & clipboard over LAN
    # environment:
    #   WLEDGER_TLS_SELF_SIGNED: "true"
    volumes:
      - ./data:/wledger/data
      - ./uploads:/wledger/app/uploads
    restart: unless-stopped
```

3. Start the container:

```bash
docker compose up -d
```

> **Permissions:** the container runs as UID `10001`. Make the host folders writable by it (`sudo chown -R 10001:10001 data uploads`) or you will get `unable to open database file`. Mount `data` on `/wledger/data` and `uploads` on `/wledger/app/uploads` (not the other way round).
>
> **Updating:** `docker compose pull && docker compose up -d` (in Portainer: *Recreate* with *Re-pull image*).

Visit `http://localhost:8080` (or `https://<host-ip>:8080` if `WLEDGER_TLS_SELF_SIGNED=true` is enabled) to complete the Setup Wizard.

> **mDNS Discovery in Docker:** On Linux hosts, set `network_mode: host` (and remove `ports:`) in [docker-compose.yaml](docker-compose.yaml) so WLEDger can send/receive LAN mDNS (`_wled._tcp.local.`) and resolve `.local` hostnames. On macOS/Windows, Docker containers run inside a Linux VM whose NAT bridge does not forward multicast, so add controllers by LAN IP address (or run the native binary for mDNS auto-discovery).

### Option 2: Pre-Built Pure-Go Single Binary

Download the static archive for your platform (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`, or `windows/amd64`) from [GitHub Releases](https://github.com/sarus3749/wledger/releases) (if this fork has published one; otherwise use Docker or build from source):

```bash
tar -xzf wledger_v*_linux_amd64.tar.gz
./wledger
```

No Node.js, CGO, or SQLite shared libraries are required at runtime. Configure paths, port, TLS, or reverse-proxy behavior via environment variables (`WLEDGER_PORT`, `WLEDGER_DATA_DIR`, `WLEDGER_UPLOADS_DIR`, `WLEDGER_TLS_SELF_SIGNED`, `WLEDGER_TLS_CERT`, `WLEDGER_TLS_KEY`, `WLEDGER_TRUST_PROXY`, `WLEDGER_COOKIE_SECURE`).

### Option 3: Build from Source

**Prerequisites:**

- **Go:** Version 1.25+ (no C compiler/CGO needed for production builds)
- **Node.js:** Version 22+ (for Tailwind CSS compilation)
- **Make:** A `make` compatible command line tool

```bash
# 1. Clone the repository
git clone https://github.com/sarus3749/wledger.git
cd wledger

# 2. Install Go codegen tools (templ, sqlc) and Node dependencies
make install_dependencies

# 3. Generate templ, sqlc, and minified Tailwind CSS
make generate

# 4. Build a static pure-Go binary (CGO_ENABLED=0) or start the dev server
make build   # outputs ./bin/wledger
make dev     # live reload server + Tailwind watcher
```

---

## UI Screenshots

| Dashboard | Inventory |
| :---: | :---: |
| ![Dashboard](website/static/img/dashboard_page.png) | ![Inventory](website/static/img/inventory_page.png) |

| Part Details | Settings |
| :---: | :---: |
| ![Part Details](website/static/img/part_details_page.png) | ![Settings](website/static/img/settings_page.png) |

---

## Contributing

Contributions are welcome!

1. Fork this repository.
2. Create a feature branch (`git checkout -b feature/amazing-feature`).
3. Run `make generate`, `make vet`, and `make test`.
4. Commit your changes and open a Pull Request. `main` is protected: changes land through PRs with a green CI check.

## License

WLEDger is released under AGPL-3.0-only — see the [LICENSE](LICENSE) file for details.

## Credits

WLEDger is created by [tuxedocurly](https://github.com/tuxedocurly/wledger) ([documentation](https://wledger.app)). This fork builds on that work; please support the original project.
