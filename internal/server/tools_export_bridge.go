package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/bridge"
	"github.com/ninerf/3dvista-go-mcp/internal/theme"
	"github.com/ninerf/3dvista-go-mcp/internal/tour"
)

func (a *App) registerExportBridgeTools(srv *mcp.Server) {
	type exportAnalyzeIn struct {
		ExportDir string `json:"export_dir" jsonschema:"Path to a published 3DVista HTML5 tour directory (containing index.htm/index.html)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "export_analyze",
		Description: "Analyze a published 3DVista HTML5 tour export directory: tdvplayer version, scenes, classes, locales, WebXR/Gaussian Splatting support, media/skin counts, and bridge/skin injection status.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in exportAnalyzeIn) (*mcp.CallToolResult, any, error) {
		sum, err := tour.AnalyzeExport(in.ExportDir)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(sum), nil, nil
	})

	type exportInjectIn struct {
		ExportDir       string `json:"export_dir" jsonschema:"Path to published HTML5 tour export directory"`
		WSURL           string `json:"ws_url,omitempty" jsonschema:"WebSocket hub URL (defaults to active bridge_server URL or ws://127.0.0.1:8765/ws)"`
		IncludeHTMLSkin bool   `json:"include_html_skin,omitempty" jsonschema:"Also inject the responsive HTML5 overlay skin (skin-3jc.css + skin-3jc.js)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "export_inject_tdvh",
		Description: "Idempotently inject window.TDVH helper (tdv-helper.js), live WebSocket RPC bridge (tdvh-ws-bridge.js), and optional responsive HTML skin into a published 3DVista HTML5 tour.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in exportInjectIn) (*mcp.CallToolResult, any, error) {
		wsURL := in.WSURL
		if wsURL == "" {
			if st := a.Hub.Status(); st["ws_url"] != "" {
				wsURL, _ = st["ws_url"].(string)
			}
		}
		res, err := tour.InjectBridgeAndSkin(in.ExportDir, wsURL, in.IncludeHTMLSkin)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(res), nil, nil
	})

	type exportRecipeIn struct {
		ExportDir string            `json:"export_dir" jsonschema:"Path to published HTML5 tour export directory"`
		Steps     []tour.RecipeStep `json:"steps" jsonschema:"Ordered post-export customization steps (inject_head, inject_body, write_file, replace_text)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "export_patch_recipe",
		Description: "Apply a repeatable post-export customization recipe (inject_head, inject_body, write_file, replace_text) to a published HTML5 3DVista tour so customizations survive every re-publish.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in exportRecipeIn) (*mcp.CallToolResult, any, error) {
		res, err := tour.ApplyPostExportRecipe(in.ExportDir, in.Steps)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(res), nil, nil
	})

	type webframeWidgetIn struct {
		OutputPath  string `json:"output_path" jsonschema:"Destination .html file path for the widget"`
		Title       string `json:"title" jsonschema:"Widget heading/title"`
		BodyHTML    string `json:"body_html" jsonschema:"Inner HTML markup for the widget body"`
		ThemeSource string `json:"theme_source,omitempty" jsonschema:"Optional .vtp, .vts, or export directory to auto-match the widget's palette and font"`
		PrimaryHex  string `json:"primary_hex,omitempty" jsonschema:"Background hex color override (#RRGGBB)"`
		AccentHex   string `json:"accent_hex,omitempty" jsonschema:"Accent hex color override (#RRGGBB)"`
		TextHex     string `json:"text_hex,omitempty" jsonschema:"Text hex color override (#RRGGBB)"`
		FontFamily  string `json:"font_family,omitempty" jsonschema:"CSS font-family override"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "export_webframe_widget",
		Description: "Generate a standalone, theme-matched HTML5 widget (with callParentTour TDVH bridge helper) ready to embed inside a 3DVista WebFrame or PopupWebFrame hotspot.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in webframeWidgetIn) (*mcp.CallToolResult, any, error) {
		pHex, aHex, tHex, font := in.PrimaryHex, in.AccentHex, in.TextHex, in.FontFamily
		if in.ThemeSource != "" {
			if th, err := theme.ExtractAuto(in.ThemeSource); err == nil {
				if pHex == "" {
					pHex = th.PrimaryHex
				}
				if aHex == "" {
					aHex = th.AccentHex
				}
				if tHex == "" {
					tHex = th.TextHex
				}
				if font == "" {
					font = th.FontFamily
				}
			}
		}
		saved, err := tour.GenerateWebFrameWidget(in.OutputPath, in.Title, in.BodyHTML, pHex, aHex, tHex, font)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"saved_path":  saved,
			"primary_hex": pHex,
			"accent_hex":  aHex,
			"text_hex":    tHex,
			"font_family": font,
		}), nil, nil
	})

	type previewServerIn struct {
		Action    string `json:"action" jsonschema:"Server action: start, stop, or list"`
		ExportDir string `json:"export_dir,omitempty" jsonschema:"Tour export directory to serve (required for action='start')"`
		Port      int    `json:"port,omitempty" jsonschema:"Local TCP port (0 picks an available port automatically)"`
		ServerID  string `json:"server_id,omitempty" jsonschema:"Preview server ID to stop (or 'all')"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "preview_server",
		Description: "Manage built-in pure-Go HTTP preview servers for HTML5 3DVista tours with CORS + COEP + COOP headers (required for WebXR and 3D Gaussian Splatting SharedArrayBuffer).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in previewServerIn) (*mcp.CallToolResult, any, error) {
		switch strings.ToLower(strings.TrimSpace(in.Action)) {
		case "start":
			res, err := a.Preview.Start(in.ExportDir, in.Port)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(res), nil, nil
		case "stop":
			n := a.Preview.Stop(in.ServerID)
			return jsonResult(map[string]any{"stopped_count": n}), nil, nil
		case "list", "":
			return jsonResult(map[string]any{"servers": a.Preview.List()}), nil, nil
		default:
			return nil, nil, fmt.Errorf("unknown preview_server action %q (use start, stop, list)", in.Action)
		}
	})

	type bridgeServerIn struct {
		Action string `json:"action" jsonschema:"Bridge action: start, stop, or status"`
		Port   int    `json:"port,omitempty" jsonschema:"TCP port for WebSocket hub (default 8765; 0 picks a free port)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_server",
		Description: "Start, stop, or inspect the native Go WebSocket TDVH live RPC hub for real-time communication with open 3DVista browser tours.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in bridgeServerIn) (*mcp.CallToolResult, any, error) {
		switch strings.ToLower(strings.TrimSpace(in.Action)) {
		case "start":
			port := in.Port
			if port < 0 {
				port = 8765
			}
			wsURL, err := a.Hub.Start(port)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(map[string]any{"running": true, "ws_url": wsURL}), nil, nil
		case "stop":
			a.Hub.Stop()
			return jsonResult(map[string]any{"running": false}), nil, nil
		case "status", "":
			return jsonResult(a.Hub.Status()), nil, nil
		default:
			return nil, nil, fmt.Errorf("unknown bridge_server action %q (use start, stop, status)", in.Action)
		}
	})

	type bridgeCallIn struct {
		ClientID string         `json:"client_id,omitempty" jsonschema:"Optional connected browser client ID (defaults to first active session)"`
		Method   string         `json:"method" jsonschema:"Method to call on connected tour: 'status', 'eval', or any window.TDVH method (e.g. setMediaByName, lookAt, listMedias, toggleComponent)"`
		Params   map[string]any `json:"params,omitempty" jsonschema:"Optional params object (e.g. {\"code\": \"...\"} for eval or {\"args\": [...]} for TDVH methods)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_call",
		Description: "Invoke a live RPC command (status, JS eval, or any window.TDVH method such as camera lookAt, switching panoramas, toggling hotspots/skin components) on a connected 3DVista browser tour.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in bridgeCallIn) (*mcp.CallToolResult, any, error) {
		res, err := a.Hub.Call(ctx, in.ClientID, in.Method, in.Params)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"method": in.Method, "result": res}), nil, nil
	})

	type cdpInspectIn struct {
		DebugEndpoint     string `json:"debug_endpoint,omitempty" jsonschema:"Chrome/Edge DevTools HTTP endpoint (default http://127.0.0.1:9222)"`
		ListOnly          bool   `json:"list_only,omitempty" jsonschema:"If true, only list available CDP browser tabs/targets"`
		URLFilter         string `json:"url_filter,omitempty" jsonschema:"Optional substring to select a specific browser tab by URL or title"`
		NavigateURL       string `json:"navigate_url,omitempty" jsonschema:"Optional URL to navigate the tab to before inspecting"`
		EvalJS            string `json:"eval_js,omitempty" jsonschema:"Optional JavaScript expression to evaluate in the live tour page"`
		CaptureScreenshot *bool  `json:"capture_screenshot,omitempty" jsonschema:"Capture a live PNG screenshot and return it visually as ImageContent (default true)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "cdp_inspect",
		Description: "Connect natively to Chrome/Edge via Chrome DevTools Protocol (CDP) to list tabs, navigate to a live 3DVista preview, evaluate JS (including window.TDVH), capture console errors, and return a live screenshot as ImageContent.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in cdpInspectIn) (*mcp.CallToolResult, any, error) {
		if in.ListOnly {
			targets, err := bridge.ListCDPTargets(ctx, in.DebugEndpoint)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(map[string]any{"targets": targets, "count": len(targets)}), nil, nil
		}
		wantShot := in.CaptureScreenshot == nil || *in.CaptureScreenshot
		res, err := bridge.InspectViaCDP(ctx, in.DebugEndpoint, in.URLFilter, in.NavigateURL, in.EvalJS, wantShot)
		if err != nil {
			return nil, nil, err
		}
		meta := map[string]any{
			"target_url":     res.TargetURL,
			"target_title":   res.TargetTitle,
			"eval_result":    res.EvalResult,
			"console_errors": res.ConsoleErrors,
		}
		if len(res.ScreenshotPNG) > 0 {
			return imageAndJSONResult(res.ScreenshotPNG, "image/png", meta), nil, nil
		}
		return jsonResult(meta), nil, nil
	})
}
