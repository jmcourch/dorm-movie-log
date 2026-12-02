# CLAUDE.md

Dorm Movie Log: Go server (`main.go`, stdlib only; `tailscale.go` is the one exception) + single-file front end (`web/index.html`, embedded with `//go:embed web`). Windows target, runs on Jacob's laptop on port 8080 for his dorm (Jake, Liam, Owen).

## Commands

- Dev run: `go build -o build/dml-dev.exe . && build/dml-dev.exe -data ./devdata` (opens browser at http://localhost:8080). Don't use `go run`: its exe lands in a new temp folder each time and Windows Firewall prompts Jacob on every run. A firewall allow rule ("Dorm Movie Log (dev build)") exists for `build/dml-dev.exe` on his laptop. Stop the running dev exe before rebuilding (Windows locks it).
- Vet: `go vet ./...`
- Windows build: `go build -trimpath -ldflags "-H windowsgui -s -w" -o build/DormMovieLog.exe .`
- Installer: `makensis build/installer.nsi` (expects `build/DormMovieLog.exe`, `build/app.ico`, `build/README.txt`)

## Conventions

- Keep the server standard library only, except `tailscale.com/tsnet` in `tailscale.go` (Jacob chose built-in Tailscale so friends can connect when campus Wi-Fi blocks device-to-device traffic). Don't add other modules. It still cross-compiles with `GOOS=windows CGO_ENABLED=0`.
- Tailscale ("friends from anywhere") is off until turned on from the laptop (`POST /api/tailscale`, 127.0.0.1 only); `ts: true` in `data.json` keeps it on across restarts, and its login lives in `<data>/tailscale`. Tailnet visitors arrive from their 100.x addresses, so they're never "local".
- Keep the front end one self-contained HTML file; no build step, no frameworks.
- All data lives in one JSON file written atomically (`.tmp` then rename, old copy to `.bak`). Never break the existing `data.json` format; add fields with `omitempty`-safe defaults.
- Item fields are short on purpose: `t` title, `y` year, `k` movie|show, `l` watched|next, `r` ratings map, `n` notes, `d` date watched, `by` added by, `at` unix time added, `p` poster URL (`""` not looked up yet, `"-"` none found; filled by a background worker from TMDB when a key is set, else Wikipedia), `tm` TMDB id like `movie/949` when picked from smart search.
- Smart search (`GET /api/search`) proxies TMDB `/search/multi`. The TMDB key lives in `data.json` as `tmdb`, is set from the laptop only (`POST /api/tmdb`, 127.0.0.1), and is never sent to browsers. Handlers that call out to the internet must not hold `mu` while waiting (use `signedIn`, not `authed`).
- Values from the API go into the page escaped (`esc()`) or via `textContent`.
- Password is the constant `password` in `main.go`; crew names are `crew`.
- `build/*.exe` is gitignored. Don't commit binaries.
