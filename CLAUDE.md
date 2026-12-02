# CLAUDE.md

Dorm Movie Log: Go server (`main.go`, stdlib only) + single-file front end (`web/index.html`, embedded with `//go:embed web`). Windows target, runs on Jacob's laptop on port 8080 for his dorm (Jake, Liam, Owen).

## Commands

- Dev run: `go run . -data ./devdata` (opens browser at http://localhost:8080)
- Vet: `go vet ./...`
- Windows build: `go build -trimpath -ldflags "-H windowsgui -s -w" -o build/DormMovieLog.exe .`
- Installer: `makensis build/installer.nsi` (expects `build/DormMovieLog.exe`, `build/app.ico`, `build/README.txt`)

## Conventions

- Keep the server dependency-free (standard library only) so it cross-compiles with `GOOS=windows CGO_ENABLED=0`.
- Keep the front end one self-contained HTML file; no build step, no frameworks.
- All data lives in one JSON file written atomically (`.tmp` then rename, old copy to `.bak`). Never break the existing `data.json` format; add fields with `omitempty`-safe defaults.
- Item fields are short on purpose: `t` title, `y` year, `k` movie|show, `l` watched|next, `r` ratings map, `n` notes, `d` date watched, `by` added by, `at` unix time added.
- Values from the API go into the page escaped (`esc()`) or via `textContent`.
- Password is the constant `password` in `main.go`; crew names are `crew`.
- `build/*.exe` is gitignored. Don't commit binaries.
