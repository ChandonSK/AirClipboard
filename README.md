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
  <img src="https://img.shields.io/badge/License-MIT-F59E0B?style=flat-square" alt="MIT License" />
</p>

---

## Features

- **Text, `.txt`, Image & Any-File Sharing**:
  - Text, `.txt` files (up to 10 MB inline preview), and Images (`PNG`, `JPG`, `GIF`, `WebP`, `BMP`) with instant 1-click **Copy**.
  - Any other file (`.pdf`, `.zip`, `.docx`, `.apk`, video, etc. up to 200 MB by default, configurable via `-max-mb`) for instant upload & **Download** sharing.
- **Direct Paste Button (No Input Required)**: Click **Direct Paste** to read text or images straight from your OS clipboard and share immediately.
  - On `localhost` / HTTPS, uses the native Clipboard API (`navigator.clipboard.read()`).
  - On plain `http://<LAN-IP>:5003` (where browsers restrict `navigator.clipboard`), opens an auto-focused **Quick Paste** pad—one `Ctrl+V` or mobile **Paste** tap auto-uploads immediately.
- **Global `Ctrl+V` & `Ctrl+C` Shortcuts**:
  - Press `Ctrl+V` anywhere on the page to instantly share clipboard text, screenshots, or `.txt` files.
  - Press `Ctrl+C` anywhere (when not editing or selecting text) to instantly copy the latest clip at the top of the list.
- **Drag & Drop + Mobile Pickers**: Drop images or `.txt` files onto the composer, or click **Image** / **.txt** to pick files.
- **Quick-Copy Button, Download & Delete**:
  - Large **Copy** button right beside every clip for fast one-click copying (with HTTP LAN fallback).
  - Copy images (converted to PNG via `<canvas>`) or download images and `.txt` files directly, plus click any image to zoom in a lightbox modal.
  - Delete individual clips or use **Clear All** with a custom confirmation dialog.
- **Real-Time Sync (SSE)**: Any paste or deletion updates all open devices on the network instantly without refreshing.
- **Search, Type & Date Range Filter**: Search text, filenames, or device names; filter by `All` / `Text` / `Images` or pick a **From / To date range** (with Today / 7d / 30d presets); paginate large histories with **Load More**.
- **Light & Dark Mode**: Frosted two-column workspace with a **Dark Mode / Light Mode** toggle saved in your browser.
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

### 2. One-Command Windows Install (Auto-Start on Login)

Downloads `airclipboard-windows-amd64.exe` from the latest GitHub Release into `%LOCALAPPDATA%\AirClipboard\`, stores data in `%LOCALAPPDATA%\AirClipboard\data\`, adds a hidden auto-start launcher in your Windows Startup folder (no Go or Admin rights required), and starts immediately in the background:

```powershell
irm https://raw.githubusercontent.com/ChandonSK/AirClipboard/main/install.ps1 | iex
```

Custom port or data directory:

```powershell
$env:AIRCLIPBOARD_PORT="8080"; $env:AIRCLIPBOARD_DATA_DIR="D:\AirClipboardData"; irm https://raw.githubusercontent.com/ChandonSK/AirClipboard/main/install.ps1 | iex
```

**Uninstall (Windows):**

```powershell
irm https://raw.githubusercontent.com/ChandonSK/AirClipboard/main/uninstall.ps1 | iex
```

### 3. Run Directly Without Installing

```bash
git clone https://github.com/ChandonSK/AirClipboard.git
cd AirClipboard
go run .
```

### 4. Or Build a Standalone Binary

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

| Action                                 | Desktop (Ubuntu / Windows / macOS)                                       | Mobile (Android / iOS)                                             |
| :------------------------------------- | :----------------------------------------------------------------------- | :----------------------------------------------------------------- |
| **Share Text**                         | Type in the box and click **Send** (or `Ctrl+Enter`)                     | Type/paste in the box and tap **Send**                             |
| **Direct Paste (Text / Image / .txt)** | Click **Direct Paste**, or press `Ctrl+V` anywhere on the page           | Tap **Direct Paste** &rarr; long-press &rarr; **Paste** in the box |
| **Share Image or `.txt` File**         | `Ctrl+V` file/screenshot, drag &amp; drop, or click **Image** / **.txt** | Tap **Image** or **.txt** to select a file                         |
| **Quick Copy Latest Clip**             | Press `Ctrl+C` anywhere (with nothing selected) or click big **Copy**    | Tap the large **Copy** button below any clip                       |
| **Search & Filter**                    | Search box, **All / Text / Images**, or **Filter** date range            | Same on mobile                                                     |
| **Delete**                             | Click **Delete** on an item, or **Clear All** to wipe all                | Tap **Delete** or **Clear All**                                    |

> [!TIP]
> You can click any LAN URL chip in the top-right header to copy it directly and send it to another device.

---

## Configuration Flags

| Flag            | Default  | Description                                                                         |
| :-------------- | :------- | :---------------------------------------------------------------------------------- |
| `-port`         | `5003`   | HTTP port to listen on                                                              |
| `-data`         | `./data` | Directory where `airclipboard.db` and `uploads/` are stored                         |
| `-allow-public` | `false`  | Set `-allow-public=true` only if you intentionally want to allow non-LAN/public IPs |
| `-max-mb`       | `200`    | Maximum upload size in MB (`0` for unlimited)                                       |
| `-tls`          | `false`  | Enable HTTPS with auto-generated self-signed TLS cert (unlocks full LAN clipboard)  |
| `-cert`         | `""`     | Optional custom TLS certificate PEM path                                            |
| `-key`          | `""`     | Optional custom TLS private key PEM path                                            |

Example with HTTPS enabled (recommended for 1-click Image Copy & Direct Paste across all LAN devices):

```bash
./airclipboard -tls
```

Or install as a service with HTTPS enabled (`AIRCLIPBOARD_TLS=1`):

```bash
AIRCLIPBOARD_TLS=1 bash install.sh
```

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
- **API Endpoints & Quick CLI / Editor Integration**:
  - `GET /` — Embedded web UI
  - `GET /last` — Returns raw content of the latest clip (`text/plain`, image bytes, or file download); append `?json=1` (or `Accept: application/json`) for JSON metadata
  - `GET /id/{n}` — Returns raw content (or JSON with `?json=1`) by 1-based list order (`/id/1`, `/id/4`) or exact clip ID
  - `POST /post` — Quick-create from raw plain-text body, JSON (`{"text":"..."}`), or multipart (`file`, `image`, `txt`)
  - `GET /api/info` — Port, `lanOnly` status, `tls` status, and detected LAN URLs
  - `GET /api/items?q=&kind=&from=&to=&limit=50&offset=0` — Search, filter by type/date range, and paginated clip list
  - `POST /api/items` — Create text (`application/json`) or upload image/file (`multipart/form-data`)
  - `DELETE /api/items/{id}` — Delete a single item
  - `DELETE /api/items` — Clear all items
  - `GET /api/events` — Server-Sent Events (SSE) stream for live multi-device sync
  - `GET /uploads/{file}` — Serve stored images/files

```bash
# Quick paste from terminal / scripts
curl -k -X POST -d "hello from terminal" https://localhost:5003/post
curl -k -F "file=@screenshot.png" https://localhost:5003/post

# Quick read latest clip or #4 from list
curl -k https://localhost:5003/last
curl -k https://localhost:5003/id/4
curl -k https://localhost:5003/last?json=1
```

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

---

## License

This project is licensed under the [MIT License](LICENSE) — feel free to use, modify, and distribute it.
