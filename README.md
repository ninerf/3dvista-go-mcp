# `3dvista-go-mcp`

[![CI](https://github.com/ninerf/3dvista-go-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/ninerf/3dvista-go-mcp/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![MCP](https://img.shields.io/badge/MCP-47%20Tools%20%C2%B7%206%20Resources%20%C2%B7%203%20Prompts-7C3AED)](https://modelcontextprotocol.io/)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

A single-binary, zero-runtime-dependency **native Golang MCP server** for **3DVista Virtual Tour Pro** (`2026.0.3` & earlier).

Designed so AI coding assistants (T3 Code, Claude Desktop, Antigravity, Cursor, Codex CLI, Claude Code, Gemini CLI) can **see inside 360° panoramas & videos**, **build and edit real `.vtp` virtual tours end-to-end from raw footage**, **audit & auto-repair hotspot/connection inconsistencies**, **extract tour themes and craft custom room-aware buttons using your existing AI subscription (zero API keys required)**, **inspect all 872 built-in 3DVista LZMA library assets & 51 `.vts` skins**, **run 3D/Gaussian Splat & media toolchains**, **inspect live HTML5 exports via WebSocket/CDP**, and **drive `3DVista Virtual Tour.exe` via native Win32 APIs**.

---

## Use With Your Existing AI Subscription (**Zero API Keys Required**)

You do **not** need an OpenAI, Anthropic, or Google API key to design custom, room-aware, theme-matched buttons or run any tool in `3dvista-go-mcp`:

| Mode (`provider`) | How It Uses Your Existing Subscription / Host | Needs API Key? |
|---|---|:---:|
| **`host`** *(universal — works in T3 Code, Claude Desktop, Antigravity, Cursor, VS Code)* | Your active chat AI calls `theme_extract` + `vision_inspect_360` (seeing the actual 360° room), designs the bespoke button (`custom_svg`, `custom_label`, `icon`, `bg_hex`, `accent_hex`, `text_hex`), and `ai_generate_button` renders crisp transparent `normal`/`hover`/`pressed` PNGs via 3DVista's bundled ImageMagick (`RSVG:`) or the pure-Go SDF+Montserrat renderer — and optionally injects straight into `.vtp`! | **No** |
| **`mcp-sampling`** | Server sends a `sampling/createMessage` request (including the 360° room JPEG crop + `TourTheme` prompt) back to any MCP host client that supports sampling on MCP `2025-11-25` or earlier. | **No** |
| **`subscription`** / **`codex-cli`** / **`claude-cli`** / **`gemini-cli`** | Uses your locally authenticated subscription CLI (`codex exec`, `claude -p`, `gemini -p`) with `host` -> `mcp-sampling` -> `codex-cli` -> `claude-cli` -> `gemini-cli` -> `local` automatic fallback. | **No** |
| **`local`** | Built-in offline pure-Go SDF-antialiased + embedded Montserrat Bold renderer automatically matched to extracted `TourTheme`. | **No** |
| `openai` / `gemini` / `anthropic` / `openai-compatible` | Optional direct API endpoints (`OPENAI_API_KEY`, `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `LLM_BASE_URL`) including optional `use_image_gen: true` (`gpt-image-1` / `dall-e-3`). | Optional |

---

## Core Capabilities

- **360° Visual Vision Engine (`internal/vision360`)**: Parallel goroutine equirectangular-to-rectilinear pinhole crops (`vision_inspect_360`) and 6-view 3×2 annotated contact sheets (`vision_overview_360`) with compass reticle & existing hotspot overlays returned natively as MCP `ImageContent`; bidirectional `pixel <-> (yaw, pitch)` spherical math (`< 0.05°` round-trip error); raw footage folder scanner (`vision_scan_footage`) with `exiftool`/`ffprobe`/`ffmpeg`.
- **End-to-End Real `.vtp` Project Engine (`internal/vtp`)**: Losslessly reads, creates, and edits real 3DVista `.vtp` ZIP/JSON projects (both `player.definitions` and `preloadPlayer.definitions` variants) with automatic timestamped `.bak` backups across all 11 3DVista screens:
  - Panoramas, cameras, GPS, color filters
  - All hotspot types (`openPanorama` + automatic reciprocal return links, text, `popupImage`, `popupVideo`, `popupPDF`, `popupWebFrame`, `quadVideo`, polygons, `openURL`, `showHide`, `executeJS`, audio, `openModel3D`, `openFloorPlan`, `quiz`)
  - Tripod caps, weather/lens effects (`lensFlare`/`dust`/`rain`/`snow`), ambient & 3D directional spatial audio
  - 360° Video (`Video360Editable`), Floor Plans (`MapPlayer`) + Radar Pins, 3D Models & Gaussian Splats (`Model3D`), Photo Albums (`PhotoAlbumEditable`), `.vts` skins, global publish/VR/TTS/SCORM config, and `~/.VirtualTour/system/projects.xml` registration
- **14-Point Consistency & Connection Auditor (`internal/audit`)**: Audits `.vtp` projects and HTML5 exports for broken hotspot targets, `setPlayListSelectedIndex` drift, one-way connections, BFS-unreachable orphan panoramas, self-loops, overlapping hotspots, missing archive/source files, hotspot HFOV/family/flag inconsistencies, broken skin references, and offline/VR risks — outputs a health score + Mermaid connection graph and auto-fixes cleanly via `audit_autofix_tour`.
- **Theme Extractor & `.vts` Skin Engine (`internal/theme`, `internal/vts`)**: Extracts structural colors, pixel-sampled embedded button colors, typography, corner radius, opacity, and hotspot norms from `.vtp`, `.vts`, or HTML5 exports; full CRUD, diff, and validation on both `definitions` and `inline-children` `.vts` skins against `assets/schema/schema-2026.json`.
- **872-Item Pure-Go LZMA1 Built-In Library (`internal/install`)**: Decompresses and searches all 4 built-in 3DVista 2026.0.3 catalogs (`caps`, `hotspotsPanoramas`, `hotspotsFloorplans`, `skinComponents`) with visual PNG previews.
- **HTML5 Export, Preview Server, WebSocket `TDVH` Hub, CDP, 3D Toolchain & Win32 APIs (`internal/tour`, `internal/bridge`, `internal/toolchain`, `internal/winapi`)**: Pure-Go HTTP server (CORS + COEP + COOP for WebXR/Gaussian Splats), live `window.TDVH` WebSocket RPC hub, native Chrome DevTools Protocol client, pure-Go GLB/glTF analyzer + wrappers for all 16 bundled 3DVista CLIs (`three-d-tools.exe`, `gltfpack.exe`, `tdvtools_v2.exe`, `Video360Metadata.exe`, `ffmpeg`, `ffprobe`, `magick`, `exiftool`, `pngquant`, `jpegtran`, `woff`, `3DVista Tour Viewer.exe`), and DPI-aware pure-Go Win32 syscalls (`CreateToolhelp32Snapshot`, `EnumWindows`, `PrintWindow`/`BitBlt`, `SendInput`).

---

## Installation

### Option 1: Download Prebuilt Binary (No Go Needed)
Download `3dvista-go-mcp-windows-amd64.exe` from [GitHub Releases](https://github.com/ninerf/3dvista-go-mcp/releases/latest) and point your MCP client config to it (see [`examples/configs/`](examples/configs)).

### Option 2: Build From Source (Go 1.27+)
```powershell
git clone https://github.com/ninerf/3dvista-go-mcp.git
cd 3dvista-go-mcp
go build -ldflags="-s -w" -o 3dvista-go-mcp.exe ./cmd/3dvista-go-mcp
```

### Example MCP Client Configuration (Zero API Keys)

Templates for **T3 Code**, **Claude Desktop**, **Antigravity**, and **Cursor** live in [`examples/configs/`](examples/configs):

```json
{
  "mcpServers": {
    "vista-go": {
      "command": "C:\\path\\to\\3dvista-go-mcp.exe",
      "args": [],
      "env": {
        "TDV_INSTALL_DIR": "C:\\Program Files\\3DVista\\3DVista Virtual Tour"
      }
    }
  }
}
```

Optional environment variables (only needed if you want to customize 3DVista install path or use remote pay-per-token APIs instead of your subscription):

| Variable | Purpose |
|---|---|
| `TDV_INSTALL_DIR` | Override 3DVista install path (default `C:\Program Files\3DVista\3DVista Virtual Tour`) |
| `OPENAI_API_KEY` / `OPENAI_MODEL` / `OPENAI_BASE_URL` | Optional OpenAI API key for `provider: "openai"` / `gpt-image-1` |
| `GEMINI_API_KEY` / `GEMINI_MODEL` | Optional Gemini API key for `provider: "gemini"` |
| `ANTHROPIC_API_KEY` / `ANTHROPIC_MODEL` | Optional Anthropic API key for `provider: "anthropic"` |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | Optional OpenAI-compatible endpoint (Ollama, OpenRouter, vLLM, Azure) |

---

## Complete Tool Catalog (47 Tools · 6 Resources · 3 Prompts)

### 1. Installation, 872-Item LZMA Library & Projects (5 Tools)
- `install_status` — Detect 3DVista version, 16 bundled binaries, 51 skins, Local Store, 872-item library counts, and available subscription CLIs / zero-key modes.
- `library_search` — Search all 872 built-in LZMA1 library assets (`caps`, `hotspotsPanoramas`, `hotspotsFloorplans`, `skinComponents`).
- `library_preview` — Decompress a built-in library item's `definition.data` and return its PNG thumbnail.
- `projects_list` — List registered projects in `~/.VirtualTour/system/projects.xml`.
- `vtp_register_project` — Register a `.vtp` in 3DVista's `My Tours` (`projects.xml` with `.bak` backup).

### 2. 360° Visual Inspection & Footage Scanner (4 Tools)
- `vision_inspect_360` — Render distortion-free rectilinear crop from a 360° photo, 360° video frame, or `.vtp` scene at any `(yaw, pitch, hfov)` with compass grid & hotspot pins as `ImageContent`.
- `vision_overview_360` — Render a 6-view 3×2 annotated contact sheet (Front/Right/Back/Left/Ceiling/Floor) as `ImageContent`.
- `vision_pixel_to_yaw_pitch` — Exact spherical conversion from crop pixel or normalized `(0..1)` coordinates to 3DVista `(yaw, pitch)`.
- `vision_scan_footage` — Scan raw 360° footage folders (2:1 validation, batch `exiftool` GPS/GPano XMP, `ffprobe` streams, room groups).

### 3. End-to-End `.vtp` Project Creation & Editing (12 Tools)
- `vtp_inspect` — Full structural `.vtp` inspection.
- `vtp_create_from_footage` — Create a complete `.vtp` tour from raw 360° footage with bidirectional links, tripod caps, skin, and optional `projects.xml` registration.
- `vtp_add_panorama` / `vtp_edit_panorama` — Add scenes or edit labels, initial camera, GPS, and color filters.
- `vtp_set_hotspot` / `vtp_delete_hotspot` — Full CRUD for all 3DVista hotspot actions + automatic reciprocal links.
- `vtp_set_tripod_cap` — Embed & apply nadir tripod cap PNGs.
- `vtp_add_effect` — Add `lensFlare`, `dust`, `rain`, or `snow` overlays.
- `vtp_add_audio` — Attach ambient or 3D spatial directional audio.
- `vtp_add_media_feature` — Add 360° Video, Floor Plans + Radar Pins, 3D Models / Gaussian Splats, Photo Albums, or apply `.vts` skins.
- `vtp_set_skin_button` — Create/update skin buttons, containers, or WebFrames inside `.vtp`.
- `vtp_configure_tour` — Configure global `ShowProject` settings (publish targets, 3D transitions, VR/gyro/gaze, TTS, SCORM, analytics, locales).

### 4. Consistency Auditing & Auto-Repair (2 Tools)
- `audit_tour_consistency` — 14-point audit on `.vtp` projects or HTML5 exports (health score + Mermaid graph).
- `audit_autofix_tour` — Auto-repair playlist indices, add missing reciprocal links, normalize hotspot HFOV/flags, and clean broken targets/self-loops (creates `.bak` backup).

### 5. Theme Extraction, AI Button Generation & `.vts` Skins (7 Tools)
- `theme_extract` — Extract complete `TourTheme` from `.vtp`, `.vts`, or HTML5 export.
- `ai_generate_button` — Generate custom room-aware, theme-matched normal/hover/pressed button PNGs (works with zero API keys via `host`+`custom_svg`, `mcp-sampling`, `codex-cli`/`claude-cli`/`gemini-cli`, or offline pure-Go SDF renderer), return as `ImageContent`, and optionally inject straight into `.vtp`.
- `vts_read` / `vts_create` / `vts_patch` / `vts_diff` / `vts_validate` — Full native `.vts` skin engine.

### 6. HTML5 Export, Preview Server, Live WebSocket `TDVH` & CDP (8 Tools)
- `export_analyze` / `export_inject_tdvh` / `export_patch_recipe` / `export_webframe_widget`
- `preview_server` — Built-in Go HTTP server with `CORS` + `COEP` + `COOP` headers.
- `bridge_server` / `bridge_call` — Native Go WebSocket RPC hub for live `window.TDVH` browser control.
- `cdp_inspect` — Native Chrome/Edge DevTools Protocol inspection, JS eval, console errors, and live screenshot (`ImageContent`).

### 7. Native 3D Models, Gaussian Splats & Media Toolchain (5 Tools)
- `model3d_analyze_glb` / `model3d_three_d_tools` / `model3d_gltfpack` / `tools_tdvtools` / `media_process`

### 8. Native Win32 Desktop Automation (4 Tools)
- `app_status` / `app_launch` / `app_screenshot` / `app_input`

---

## Resources (`tdvista://`) & Prompts

- **Resources**: `tdvista://schema/2026`, `tdvista://features/catalog`, `tdvista://install/status`, `tdvista://library/summary`, `tdvista://projects/list`, `tdvista://workflows/guide`
- **Prompts**: `create_tour_from_footage`, `audit_and_fix_tour`, `generate_themed_room_buttons`

---

## Example Prompts to Use Inside Your AI Subscription Client

- *"Scan my footage folder with `vision_scan_footage`, show me `vision_overview_360` of each room so we can find every doorway's exact `(yaw, pitch)`, then build a complete bidirectional `.vtp` tour and audit it to 100/100."*
- *"Audit `MyTour.vtp` with `audit_tour_consistency`, fix all one-way links and playlist index mismatches via `audit_autofix_tour`, then extract its `TourTheme` and design custom SVG buttons using `ai_generate_button` (`provider: 'host'`) for each room."*
- *"Start `preview_server` + `bridge_server` on my HTML5 export, inject `TDVH`, and inspect live WebGL rendering via `cdp_inspect`."*

---

## License & Attributions

Licensed under the [MIT License](LICENSE). See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for upstream MCP attributions and embedded font/Go library licenses.
