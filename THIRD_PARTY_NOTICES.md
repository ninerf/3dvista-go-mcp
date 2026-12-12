# Third-Party Notices & Attributions

`3dvista-go-mcp` synthesizes concepts, schemas, runtime helpers, and tool ergonomics from the open-source MCP ecosystem and bundles permissively licensed fonts and Go libraries.

## Inspirations & Reference MCP Repositories

1. **`juanchacon98/mcp-3dvista`** (MIT License, Copyright (c) 2026 Corporación 3JC)
   - Fork: `https://github.com/ninerf/mcp-3dvista`
   - Contributions referenced: `.vts` skin format architecture, `window.TDVH` helper runtime (`assets/runtime/tdv-helper.js`), HTML skin overlay runtime (`assets/runtime/skin-3jc.css`, `assets/runtime/skin-3jc.js`), and 3DVista 2026.0.3 schema conventions (`assets/schema/schema-2026.json`).
2. **`CursorTouch/Windows-MCP`** (MIT License)
   - Fork: `https://github.com/ninerf/Windows-MCP`
   - Contributions referenced: Windows desktop inspection, window screenshot, and native DPI-aware input automation ergonomics (re-implemented natively in pure Go Win32 syscalls in `internal/winapi`).
3. **`GeoLibra/3d-asset-processing-mcp`** (MIT License)
   - Fork: `https://github.com/ninerf/3d-asset-processing-mcp`
   - Contributions referenced: glTF/GLB structural validation & geometry optimization pipeline patterns (re-implemented natively in Go in `internal/toolchain`).
4. **`maoxiaoke/mcp-media-processor`** (MIT License)
   - Fork: `https://github.com/ninerf/mcp-media-processor`
   - Contributions referenced: FFmpeg / ImageMagick media processing MCP tool ergonomics (wired directly to 3DVista's bundled binaries).
5. **`ChromeDevTools/chrome-devtools-mcp`** (Apache License 2.0)
   - Fork: `https://github.com/ninerf/chrome-devtools-mcp`
   - Contributions referenced: Live Chromium DevTools inspection, JS evaluation, console error capture, and visual screenshot verification patterns (re-implemented natively over WebSocket CDP in `internal/bridge/cdp.go`).

## Embedded Fonts

- **Montserrat (`Montserrat-Regular.ttf`, `Montserrat-Bold.ttf`)**: Licensed under the **SIL Open Font License 1.1 (OFL-1.1)**.

## Go Module Dependencies

- `github.com/modelcontextprotocol/go-sdk` (MIT License)
- `github.com/gorilla/websocket` (BSD-2-Clause License)
- `github.com/ulikunitz/xz` (BSD-3-Clause License)
- `golang.org/x/image` (BSD-3-Clause License)
- `golang.org/x/sys` (BSD-3-Clause License)
