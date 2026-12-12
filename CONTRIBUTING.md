# Contributing to `3dvista-go-mcp`

Thank you for helping improve `3dvista-go-mcp`!

## Prerequisites

- **Go 1.27+** (module targets `go 1.27.5`)
- Optional for live local 3DVista workstation tests: **3DVista Virtual Tour Pro** on Windows (all unit, `.vtp` builder/autofix, 360° projection, SVG/SDF button, `.vts`, HTTP/WS bridge, GLB, and MCP stdio JSON-RPC tests run cleanly even without 3DVista installed).

## Local Development & Verification

```powershell
# Vet & build Windows executable
go vet ./...
go build -ldflags="-s -w" -o 3dvista-go-mcp.exe ./cmd/3dvista-go-mcp

# Verify Linux cross-compilation too
$env:GOOS="linux"; $env:GOARCH="amd64"; go build ./...

# Run full automated test suite
go test -v -count=1 ./...
```

### Testing Against Private Local Tours

Never commit private `.vtp` files or hardcoded local drive paths. You can run the integration tests against your own tours via environment variables:

- `TDV_TEST_VTP_PATH` — path to a `.vtp` project (read-only; AutoFix runs on an isolated `t.TempDir()` copy)
- `TDV_TEST_PRELOAD_VTP_PATH` — optional `.vtp` using the `preloadPlayer.definitions` layout
- `TDV_TEST_LARGE_VTP_PATH` — optional large multi-scene `.vtp` benchmark
- `TDV_TEST_PANO_PATH` — optional 360° equirectangular `.jpg`/`.png` panorama
- `TDV_TEST_EXPORT_DIR` — optional published HTML5 export directory

## Pull Request Checklist

- Keep stdout strictly clean in the server binary (`log` and diagnostics must go to `os.Stderr`; stdout is reserved exclusively for MCP JSON-RPC).
- Keep cross-platform compatibility (`internal/winapi` changes require matching stubs in `winapi_other.go`).
- Ensure `go vet ./...`, `GOOS=linux GOARCH=amd64 go build ./...`, and `go test -v -count=1 ./...` pass.
