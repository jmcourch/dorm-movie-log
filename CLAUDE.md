# CLAUDE.md

Dorm Movie Log: Go server (`main.go`, stdlib only; `tailscale.go` is the one exception) + single-file front end (`web/index.html`, embedded with `//go:embed web`). Windows target, runs on Jacob's laptop on port 8080 for his dorm (Jake, Liam, Owen).

## Commands

- Dev run: `go build -o build/dml-dev.exe . && build/dml-dev.exe -data ./devdata -port 8081` (opens browser at http://localhost:8081; the installed app holds 8080, so a dev build needs `-port`). Don't use `go run`: its exe lands in a new temp folder each time and Windows Firewall prompts Jacob on every run. A firewall allow rule ("Dorm Movie Log (dev build)") exists for `build/dml-dev.exe` on his laptop. Rebuilding while it runs works; restart it to pick up the change (open pages then reload themselves).
- Vet: `go vet ./...`
- Test: `go test ./...` (the TMDB lookups against a stand-in server; no key or internet needed)
- Build and update: `build.cmd` (runs `build.ps1`): `go vet`, Windows build, installer, then if the app is installed, a silent reinstall (`/S`, one UAC prompt) and a restart with `-background`. `build.cmd -NoUpdate` only builds.
- Windows build by hand: `go build -trimpath -ldflags "-H windowsgui -s -w" -o build/DormMovieLog.exe .`
- Installer by hand: `makensis build/installer.nsi` (expects `build/DormMovieLog.exe`, `build/app.ico`, `build/README.txt`; NSIS lives in `C:\Program Files (x86)\NSIS`, not on PATH)
- Open pages reload themselves after an update: every API answer carries `X-Page-Version` (hash of the embedded page, also written into it as `__PAGE_VERSION__`).

## Conventions

- Keep the server standard library only, except `tailscale.com/tsnet` in `tailscale.go` (Jacob chose built-in Tailscale so friends can connect when campus Wi-Fi blocks device-to-device traffic). Don't add other modules. It still cross-compiles with `GOOS=windows CGO_ENABLED=0`.
- Tailscale ("friends from anywhere") is off until turned on from the laptop (`POST /api/tailscale`, 127.0.0.1 only); `ts: true` in `data.json` keeps it on across restarts, and its login lives in `<data>/tailscale`. Tailnet visitors arrive from their 100.x addresses, so they're never "local".
- Keep the front end one self-contained HTML file; no build step, no frameworks.
- All data lives in one JSON file written atomically (`.tmp` then rename, old copy to `.bak`). Never break the existing `data.json` format; add fields with `omitempty`-safe defaults.
- Item fields are short on purpose: `t` title, `y` year, `k` movie|show, `l` watched|next, `r` ratings map (person to stars, 0.5–5 in half stars; older lists have whole numbers, which read the same), `n` notes, `d` date watched, `by` added by, `at` unix time added, `p` poster URL (`""` not looked up yet, `"-"` none found; filled by a background worker from TMDB when a key is set, else Wikipedia), `tm` TMDB id like `movie/949` when picked from smart search, `g` genres comma-separated (`""` not looked up yet, `"-"` none found), `rt` movie runtime in minutes and `o` blurb (TMDB's overview, at most 600 characters; `""` not looked up yet, `"-"` none found), all three from one TMDB details lookup by the same worker, only while a key is set, and never taken from a browser. Blurbs show in the details window, and on Up next tickets (two lines).
- Crew Wrapped (the Wrapped tab and its story) is worked out in the page from the items (`wrapCards()`); the server only supplies `g` and `rt`. A card shows only when there's enough data for it, and ties share the credit.
- Trailers and where to watch (`GET /api/items/{id}/extras`) come from one TMDB request (`append_to_response=videos,watch/providers`, US only via `watchRegion`), cached in memory for 12 hours. The page plays the trailer in a `youtube-nocookie.com` iframe created on open and removed on close (`openTV`/`closeTV`); it keeps `referrerpolicy="strict-origin-when-cross-origin"` because YouTube refuses embeds without a referrer. Provider data needs the "JustWatch" credit shown with it.
- Smart search (`GET /api/search`) proxies TMDB `/search/multi`. The TMDB key lives in `data.json` as `tmdb`, is set from the laptop only (`POST /api/tmdb`, 127.0.0.1), and is never sent to browsers. Handlers that call out to the internet must not hold `mu` while waiting (use `signedIn`, not `authed`).
- Keep it light on the laptop: the server runs at Low priority in Windows efficiency mode (`lowPower()` in `power_windows.go`) and must stay idle (no polling loops or timers) when nobody's connected. Any child process it starts must go through `normalPriority(cmd)`, or it inherits Low priority (a browser opened that way runs slowly). The page pauses its animations and polls every 30 s instead of 5 s after a minute without input (`body.zz`); the poster reel runs `requestAnimationFrame` only while it is moving and its autoplay stops while idle, hidden, hovered or behind a dialog (`canAuto()`).
- Values from the API go into the page escaped (`esc()`) or via `textContent`.
- Password is the constant `password` in `main.go`; crew names are `crew`.
- `build/*.exe` is gitignored. Don't commit binaries.
