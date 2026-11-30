# AirClipboard

A lightweight, zero-config LAN copy-paste sharing server written in pure Go (with embedded web UI and pure-Go SQLite storage). Share text snippets and images instantly across Android, iOS, Ubuntu, Windows, and macOS over your local Wi-Fi/LAN.

## Features
- **Text & Image Sharing**: Type/submit text, paste images (`Ctrl+V`), drag & drop, or pick files from mobile/desktop.
- **Direct Paste & HTTP LAN Support**: Reads clipboard text/images directly where supported (`localhost`/HTTPS), with an instant auto-submitting paste catcher fallback for non-HTTPS LAN IPs.
- **One-Click Copy & Delete**: Copy text or images (with PNG conversion) and delete individual items or clear all with a custom confirmation dialog.
- **Live Sync (SSE)**: Changes appear immediately across all connected devices.
- **Search, Filter & Pagination**: Filter by `All` / `Text` / `Images`, search text/device/filename, and paginate with `Load More`.
- **Auto-Initialized SQLite (`data/airclipboard.db`)**: Pure-Go SQLite (`modernc.org/sqlite`, WAL mode) created automatically on first run—no external database or CGO required.
- **LAN-Only by Default**: Blocks non-private/public IP addresses with `403 Forbidden` unless `-allow-public` is explicitly set.

## Run
```bash
go run .
```
Or build a standalone binary:
```bash
go build -o airclipboard .
./airclipboard
```

Open `http://localhost:5003` or the printed `http://<LAN-IP>:5003` URL on any device on your network.

### Flags
- `-port 5003` — HTTP port (default `5003`)
- `-data ./data` — Directory for SQLite database (`airclipboard.db`) and uploaded images (`uploads/`)
- `-allow-public=false` — Set `true` only if you intentionally want to accept non-LAN IPs
