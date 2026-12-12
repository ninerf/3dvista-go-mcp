package server

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/assets"
	"github.com/ninerf/3dvista-go-mcp/internal/bridge"
	"github.com/ninerf/3dvista-go-mcp/internal/install"
	"github.com/ninerf/3dvista-go-mcp/internal/tour"
)

// App holds shared server state across all MCP tool handlers.
type App struct {
	Env     install.Environment
	Preview *tour.PreviewServer
	Hub     *bridge.Hub
}

// New creates and wires the full 3DVista Go MCP server (all tools, resources, and prompts).
func New(installDirOverride string) (*mcp.Server, *App) {
	app := &App{
		Env:     install.Detect(installDirOverride),
		Preview: tour.NewPreviewServer(),
		Hub:     bridge.NewHub(),
	}

	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "3dvista-go-mcp",
		Version: "1.0.0",
	}, &mcp.ServerOptions{
		Instructions: "Native Go MCP server for 3DVista Virtual Tour Pro 2026.0.3: visually inspect 360° panoramas & videos, create and edit real .vtp projects end-to-end from footage, audit & auto-fix button/connection inconsistencies, extract tour themes and generate room-aware custom buttons with your existing AI subscription (host custom_svg/design, MCP sampling, codex/claude/gemini CLIs, or local SDF+Montserrat renderer — zero API keys required!), manage .vts skins & 872 built-in library assets, optimize 3D models/Gaussian splats/media, preview & inspect live tours via WebSocket TDVH & Chrome DevTools Protocol, and control the 3DVista desktop app via native Win32 APIs.",
	})

	app.registerInstallTools(srv)
	app.registerVisionTools(srv)
	app.registerVTPTools(srv)
	app.registerAuditTools(srv)
	app.registerThemeAIVTSTools(srv)
	app.registerExportBridgeTools(srv)
	app.registerToolchainTools(srv)
	app.registerWinAPITools(srv)
	app.registerResourcesAndPrompts(srv)

	return srv, app
}

// Shutdown cleanly stops any active preview HTTP servers or WebSocket bridges.
func (a *App) Shutdown() {
	if a.Preview != nil {
		a.Preview.Stop("all")
	}
	if a.Hub != nil {
		a.Hub.Stop()
	}
}

func jsonResult(v any) *mcp.CallToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(`{"error": %q}`, err.Error())}},
			IsError: true,
		}
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(b)}},
	}
}

func imageAndJSONResult(imgBytes []byte, mimeType string, meta any) *mcp.CallToolResult {
	b, _ := json.MarshalIndent(meta, "", "  ")
	content := []mcp.Content{
		&mcp.TextContent{Text: string(b)},
	}
	if len(imgBytes) > 0 {
		content = append(content, &mcp.ImageContent{
			Data:     imgBytes,
			MIMEType: mimeType,
		})
	}
	return &mcp.CallToolResult{Content: content}
}

func (a *App) registerResourcesAndPrompts(srv *mcp.Server) {
	// Resource 1: Embedded 3DVista 2026.0.3 schema
	srv.AddResource(&mcp.Resource{
		URI:         "tdvista://schema/2026",
		Name:        "3DVista 2026.0.3 Skin & Runtime Schema",
		Description: "Ground-truth schema extracted from installed 3DVista Virtual Tour Pro 2026.0.3 (41 skin classes, 17 mediaControls, 21 actions, 8 events, 51 bundled skins).",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(assets.Schema2026JSON),
			}},
		}, nil
	})

	// Resource 2: Complete 11-screen 3DVista 2026.0.3 feature matrix
	srv.AddResource(&mcp.Resource{
		URI:         "tdvista://features/catalog",
		Name:        "3DVista 2026.0.3 Complete Feature Matrix",
		Description: "All 11 top-level screens of 3DVista Virtual Tour Pro 2026.0.3 mapped to .vtp classes and MCP tools.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		b, _ := json.MarshalIndent(install.FeatureCatalog(), "", "  ")
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(b),
			}},
		}, nil
	})

	// Resource 3: Detected workstation environment & binaries
	srv.AddResource(&mcp.Resource{
		URI:         "tdvista://install/status",
		Name:        "Installed 3DVista Environment Status",
		Description: "Detected 3DVista installation path, version, 16 bundled binaries, 51 skins, and user Local Store paths.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		b, _ := json.MarshalIndent(a.Env, "", "  ")
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(b),
			}},
		}, nil
	})

	// Resource 4: Built-in 872-item LZMA library summary
	srv.AddResource(&mcp.Resource{
		URI:         "tdvista://library/summary",
		Name:        "3DVista 2026.0.3 Built-In Library Summary",
		Description: "Counts and families across all 4 built-in 3DVista LZMA library catalogs (caps, hotspotsPanoramas, hotspotsFloorplans, skinComponents).",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		b, _ := json.MarshalIndent(a.Env.LibrarySummary(), "", "  ")
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(b),
			}},
		}, nil
	})

	// Resource 5: Registered 3DVista projects from projects.xml
	srv.AddResource(&mcp.Resource{
		URI:         "tdvista://projects/list",
		Name:        "3DVista Registered Projects",
		Description: "Projects currently registered in ~/.VirtualTour/system/projects.xml.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		projs, err := a.Env.ListRegisteredProjects()
		if err != nil {
			projs = nil
		}
		b, _ := json.MarshalIndent(projs, "", "  ")
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(b),
			}},
		}, nil
	})

	// Resource 6: Workflow guide
	srv.AddResource(&mcp.Resource{
		URI:         "tdvista://workflows/guide",
		Name:        "3DVista Go MCP End-to-End Workflows Guide",
		Description: "Step-by-step patterns for creating tours from 360° footage, visually placing hotspots, generating theme-matched AI buttons, and auditing tours.",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		guide := "# 3DVista Go MCP End-to-End Workflows\n\n" +
			"1. **Create a Virtual Tour from Raw 360° Footage**:\n" +
			"   - Call `vision_scan_footage` on the footage folder to discover 360° images/videos, GPS, and room groups.\n" +
			"   - Call `vision_overview_360` on key scenes to see doorways, landmarks, and orientation.\n" +
			"   - Call `vision_inspect_360` + `vision_pixel_to_yaw_pitch` to pinpoint exact doorway (yaw, pitch).\n" +
			"   - Call `vtp_create_from_footage` with ordered scenes, links (with `reciprocal: true`), and skin.\n" +
			"   - Call `audit_tour_consistency` to verify 100% graph & button health.\n" +
			"   - Call `vtp_register_project` + `app_launch` to open directly in 3DVista Virtual Tour Pro!\n\n" +
			"2. **Generate Custom Place-Aware Theme-Matched Buttons (Zero API Keys Required)**:\n" +
			"   - Call `theme_extract` on the `.vtp`, `.vts`, or export to learn exact palette, font, radius, and hotspot norms.\n" +
			"   - Inspect the 360° scene with `vision_inspect_360` using your active AI subscription chat (Claude, ChatGPT/Codex, Gemini, Antigravity, Cursor).\n" +
			"   - Call `ai_generate_button` with `provider: \"host\"` (passing your crafted `custom_svg`, `custom_label`, `icon`, and theme hex colors directly) OR `provider: \"subscription\"` (`mcp-sampling` -> `codex-cli`/`claude-cli`/`gemini-cli` -> pure-Go local SDF renderer), optionally setting `inject_as: \"hotspot\"` or `\"skin_button\"`.\n\n" +
			"3. **Audit & Repair Existing Tours**:\n" +
			"   - Call `audit_tour_consistency` on any `.vtp` or HTML5 export directory.\n" +
			"   - Review broken targets, playlist index mismatches, one-way links, orphans, overlapping hotspots, and off-theme buttons.\n" +
			"   - Call `audit_autofix_tour` to automatically repair playlist indices, add missing reciprocal links, and normalize button styles (creates a `.bak` backup first!).\n"
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     guide,
			}},
		}, nil
	})

	// Prompts
	srv.AddPrompt(&mcp.Prompt{
		Name:        "create_tour_from_footage",
		Description: "Guide end-to-end creation of a 3DVista .vtp virtual tour from a folder of 360° footage with visual doorway alignment and bidirectional navigation.",
		Arguments: []*mcp.PromptArgument{
			{Name: "footage_dir", Description: "Directory containing raw 360° equirectangular photos/videos", Required: true},
			{Name: "tour_name", Description: "Name of the virtual tour", Required: true},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		dir := req.Params.Arguments["footage_dir"]
		name := req.Params.Arguments["tour_name"]
		return &mcp.GetPromptResult{
			Description: "End-to-end 3DVista virtual tour creation workflow",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{Text: fmt.Sprintf(
					"Build a complete 3DVista virtual tour named %q from 360° footage in %q:\n1. Call vision_scan_footage on %q.\n2. Visually inspect each 360° panorama with vision_overview_360 and vision_inspect_360 to identify rooms, initial view yaw/pitch, and doorway positions.\n3. Convert doorway pixels with vision_pixel_to_yaw_pitch.\n4. Create the .vtp project via vtp_create_from_footage with bidirectional links.\n5. Run audit_tour_consistency and fix any warnings.\n6. Optionally generate room-specific themed buttons with ai_generate_button.",
					name, dir, dir,
				)},
			}},
		}, nil
	})

	srv.AddPrompt(&mcp.Prompt{
		Name:        "audit_and_fix_tour",
		Description: "Audit an existing .vtp tour or HTML5 export for broken buttons, mismatched playlist indices, one-way connections, unreachable rooms, and off-theme styles.",
		Arguments: []*mcp.PromptArgument{
			{Name: "tour_path", Description: "Path to .vtp project or HTML5 export directory", Required: true},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		p := req.Params.Arguments["tour_path"]
		return &mcp.GetPromptResult{
			Description: "Tour button & connection audit workflow",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{Text: fmt.Sprintf(
					"Audit %q thoroughly:\n1. Run audit_tour_consistency.\n2. Inspect any flagged scenes visually with vision_inspect_360 (markers overlaid) to verify overlapping or misplaced hotspots.\n3. Propose repairs and run audit_autofix_tour on the .vtp (which creates a backup) to resolve playlist index mismatches, one-way links, and button style outliers.",
					p,
				)},
			}},
		}, nil
	})

	srv.AddPrompt(&mcp.Prompt{
		Name:        "generate_themed_room_buttons",
		Description: "Extract a tour's visual theme, inspect a 360° room, and generate custom AI-designed buttons matching both the room and the tour's theme.",
		Arguments: []*mcp.PromptArgument{
			{Name: "vtp_path", Description: "Path to .vtp project", Required: true},
			{Name: "scene", Description: "Scene name or ID inside the .vtp", Required: true},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Description: "Scene-aware themed button creation workflow",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{Text: fmt.Sprintf(
					"Create custom theme-matched buttons for scene %q in %q (zero API keys needed):\n1. Extract the tour's visual theme with theme_extract.\n2. Inspect the scene visually with vision_overview_360 or vision_inspect_360.\n3. Call ai_generate_button using provider='host' (with custom_svg / custom_label / theme colors designed directly by your current subscription AI) or provider='subscription' (MCP sampling / local codex, claude, gemini CLI / pure-Go renderer), and inject the custom button directly into the .vtp.",
					req.Params.Arguments["scene"], req.Params.Arguments["vtp_path"],
				)},
			}},
		}, nil
	})
}
