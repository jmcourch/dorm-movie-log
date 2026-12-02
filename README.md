# Dorm Movie Log

A small self-hosted website for Jake, Liam and Owen's dorm movie list: what we've **watched** and what's **up next**. It runs on Jacob's Windows laptop, starts with Windows, and saves everything locally.

## Features

- Sign in by picking your name. Password: `1234`
- Devices are remembered by IP address (plus a browser cookie), so friends don't have to keep signing in
- Add, edit, move and remove titles on both lists; changes show up for everyone within ~5 seconds
- Per-person star ratings with an average, notes, watched dates, "added by"
- Data stored in `%LOCALAPPDATA%\DormMovieLog\data.json` (previous save kept as `data.json.bak`)

## How it's built

- `main.go` — Go web server, standard library only. Serves the page and a small JSON API, stores data in one JSON file.
- `web/index.html` — the whole front end (HTML, CSS, JS in one file), embedded into the exe at build time.
- `msg_windows.go` / `msg_other.go` — error message box on Windows, console print elsewhere.
- `build/installer.nsi` — NSIS script for the Windows installer (Program Files install, Startup shortcut with `-background`, firewall rule for port 8080, uninstaller).

## Build

Requires [Go](https://go.dev/dl/) 1.22+ and, for the installer, [NSIS](https://nsis.sourceforge.io/).

```powershell
# Windows app (no console window)
go build -trimpath -ldflags "-H windowsgui -s -w" -o build/DormMovieLog.exe .

# Installer -> build/DormMovieLog-Setup.exe
makensis build/installer.nsi
```

Run locally for development (opens the browser, uses a data folder you choose):

```powershell
go run . -data .\devdata
```

## API

| Method | Path | Notes |
| --- | --- | --- |
| GET | `/api/session` | who you are (`user` empty if signed out), crew list, LAN URLs |
| POST | `/api/login` | `{user, pass}` |
| POST | `/api/logout` | forgets this device |
| GET | `/api/items?since=rev` | list (or `{same:true}` if unchanged) |
| POST | `/api/items` | add `{t, y, k, l}` (title, year, movie/show, watched/next) |
| PATCH | `/api/items/{id}` | any of `t y k l n d`, or `rate` (1–5, 0 clears) for the signed-in user |
| DELETE | `/api/items/{id}` | remove |
