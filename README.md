```text
    ___    _       ______ __ _       __                         __
   /   |  (_)_____/ ____// /(_)___  / /_  ____  ____ __________/ /
  / /| | / // ___/ /    / // // __ \/ __ \/ __ \/ __ `/ ___/ __  /
 / ___ |/ // /  / /___ / // // /_/ / /_/ / /_/ / /_/ / /  / /_/ /
/_/  |_/_//_/   \____//_//_// .___/_.___/\____/\__,_/_/   \__,_/
                           /_/
        Instant LAN Text & Image Sharing Across All Your Devices
```

<p align="center">
  <strong>Zero-config, single-binary LAN copy-paste sharing server built with Go &amp; Pure-Go SQLite.</strong><br/>
  Share text snippets and images seamlessly between <strong>Android, iOS, Ubuntu, Windows, and macOS</strong> on your local network.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go Version" />
  <img src="https://img.shields.io/badge/Database-SQLite_(WAL)-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite" />
  <img src="https://img.shields.io/badge/Security-LAN--Only-10B981?style=flat-square" alt="LAN Only" />
  <img src="https://img.shields.io/badge/Default_Port-5003-3B82F6?style=flat-square" alt="Port 5003" />
</p>

---

## Features

- **Text & Image Clipboard Sharing**: Post text snippets or images (PNG, JPG, GIF, WebP, BMP up to 25 MB).
- **Direct Paste Button (No Input Required)**: Click **Direct Paste** to read text or images straight from your OS clipboard and share immediately.
  - On `localhost` / HTTPS, uses the native Clipboard API (`navigator.clipboard.read()`).
  - On plain `http://<LAN-IP>:5003` (where browsers restrict `navigator.clipboard`), opens an auto-focused **Quick Paste** pad—one `Ctrl+V` or mobile **Paste** tap auto-uploads immediately.
- **Global `Ctrl+V` / `Cmd+V`**: Press `Ctrl+V` anywhere on the page to instantly share clipboard text or screenshots.
- **Drag & Drop + Mobile File Picker**: Drop images onto the composer or tap **+ Image** to pick a photo/screenshot from your phone.
- **One-Click Copy, Download & Delete**:
  - Copy text on both desktop and mobile HTTP LAN (with automatic `execCommand('copy')` fallback).
  - Copy images (converted to PNG via `<canvas>`) or download directly, plus click any image to zoom in a lightbox modal.
  - Delete individual clips or use **Clear All** with a custom dark-themed confirmation dialog.
- **Real-Time Sync (SSE)**: Any paste or deletion updates all open devices on the network instantly without refreshing.
- **Search, Type & Date Range Filter**: Search text, filenames, or device names; filter by `All` / `Text` / `Images` or pick a **From / To date range** (with Today / 7d / 30d presets); paginate large histories with **Load More**.
- **Light & Dark Theme**: Minimalist neutral UI with a Light/Dark toggle saved in your browser.
- **Auto-Initialized Pure-Go SQLite**: Uses `modernc.org/sqlite` (zero CGO) in WAL mode—automatically creates `data/airclipboard.db` and `data/uploads/` on first launch.
- **Strictly LAN-Only by Default**: Blocks non-private/public IP addresses with `403 Forbidden` (ignores spoofable proxy headers).

---

## Quick Start

### 1. One-Command Linux Install (Auto-Start on Boot/Login)

Installs `airclipboard` into `~/.local/bin/`, stores data in `~/.local/share/airclipboard`, and creates + enables a `systemd --user` service (`airclipboard.service`) with **no `sudo` required** (requires Go 1.26+):

```bash
curl -fsSL https://raw.githubusercontent.com/ChandonSK/AirClipboard/main/install.sh | bash
```

Or from a cloned repository:
```bash
git clone https://github.com/ChandonSK/AirClipboard.git
cd AirClipboard
bash install.sh
```

Custom port or data directory:
```bash
AIRCLIPBOARD_PORT=8080 AIRCLIPBOARD_DATA_DIR=~/airclip-data bash install.sh
```

**Manage the background service:**
```bash
systemctl --user status airclipboard
systemctl --user restart airclipboard
journalctl --user -u airclipboard -f
```

**Uninstall:**
```bash
curl -fsSL https://raw.githubusercontent.com/ChandonSK/AirClipboard/main/uninstall.sh | bash
```

### 2. Run Directly Without Installing

```bash
git clone https://github.com/ChandonSK/AirClipboard.git
cd AirClipboard
go run .
```

### 3. Or Build a Standalone Binary

**Linux / macOS:**
```bash
go build -o airclipboard .
./airclipboard
```

**Cross-Compile from Linux:**
```bash
# Windows (64-bit)
GOOS=windows GOARCH=amd64 go build -o airclipboard.exe .

# Linux (64-bit)
GOOS=linux GOARCH=amd64 go build -o airclipboard-linux .

# macOS (Apple Silicon)
GOOS=darwin GOARCH=arm64 go build -o airclipboard-mac .
```

Once started, AirClipboard prints your local and LAN URLs in the terminal:

```text
AirClipboard (LAN-only) running on http://localhost:5003
LAN access URL: http://192.168.x.x:5003
```

Open the printed `http://192.168.x.x:5003` URL in any browser on your phone, Ubuntu, Windows, or Mac connected to the same Wi-Fi/LAN.

---

## How to Use

| Action | Desktop (Ubuntu / Windows / macOS) | Mobile (Android / iOS) |
| :--- | :--- | :--- |
| **Share Text** | Type in the box and click **Submit** (or `Ctrl+Enter`) | Type/paste in the box and tap **Submit** |
| **Direct Paste (Text or Image)** | Click **Direct Paste**, or press `Ctrl+V` anywhere on the page | Tap **Direct Paste** &rarr; long-press &rarr; **Paste** in the green box |
| **Share Screenshot / Photo** | `Ctrl+V` screenshot anywhere, drag &amp; drop, or **+ Image** | Tap **+ Image** to select from Gallery / Camera |
| **Copy from List** | Click **Copy** / **Copy Image** | Tap **Copy** (text) or **Download** / long-press image |
| **Search & Filter** | Type in the search box or switch **All / Text / Images** | Same on mobile |
| **Delete** | Click **Delete** on an item, or **Clear All** to wipe all | Tap **Delete** or **Clear All** |

> [!TIP]
> You can click any LAN URL chip in the top-right header to copy it directly and send it to another device.

---

## Configuration Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-port` | `5003` | HTTP port to listen on |
| `-data` | `./data` | Directory where `airclipboard.db` and `uploads/` are stored |
| `-allow-public` | `false` | Set `-allow-public=true` only if you intentionally want to allow non-LAN/public IPs |

Example with custom port and data path:
```bash
./airclipboard -port 8080 -data /var/lib/airclipboard
```

---

## Architecture & Data Storage

- **Single Binary UI**: `index.html` is embedded directly into the Go binary via `//go:embed index.html`.
- **Persistence**:
  - `data/airclipboard.db` — SQLite database (WAL mode) storing clip metadata and text.
  - `data/uploads/` — Uploaded image files stored on disk (never bloated inside SQLite).
  - Deleting an item or clearing all removes both the database record and the image file from disk.
- **API Endpoints**:
  - `GET /` — Embedded web UI
  - `GET /api/info` — Port, `lanOnly` status, and detected LAN URLs
  - `GET /api/items?q=&kind=&from=&to=&limit=50&offset=0` — Search, filter by type/date range, and paginated clip list
  - `POST /api/items` — Create text (`application/json`) or upload image (`multipart/form-data`)
  - `DELETE /api/items/{id}` — Delete a single item
  - `DELETE /api/items` — Clear all items
  - `GET /api/events` — Server-Sent Events (SSE) stream for live multi-device sync
  - `GET /uploads/{file}` — Serve stored images

---

## Testing

```bash
go test -v ./...
```

---

## Author

Created and maintained by **Chandon Roy**

- **GitHub**: [@ChandonSK](https://github.com/ChandonSK)
- **Email**: [chandon@skpedia.com](mailto:chandon@skpedia.com)
- **Repository**: [https://github.com/ChandonSK/AirClipboard](https://github.com/ChandonSK/AirClipboard)
