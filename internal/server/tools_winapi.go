package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/winapi"
)

func (a *App) registerWinAPITools(srv *mcp.Server) {
	type appStatusIn struct {
		IncludeAllWindows bool `json:"include_all_windows,omitempty" jsonschema:"Also list all visible top-level desktop windows (default false)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_status",
		Description: "Inspect running 3DVista Virtual Tour.exe processes and Win32 windows natively via CreateToolhelp32Snapshot + EnumWindows (pure Go syscalls, zero PowerShell subprocess overhead).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in appStatusIn) (*mcp.CallToolResult, any, error) {
		st, err := winapi.Get3DVistaStatus()
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{
			"app_exe":  a.Env.AppExe,
			"running":  st.Running,
			"pids":     st.PIDs,
			"windows":  st.Windows,
		}
		if in.IncludeAllWindows {
			out["visible_desktop_windows"] = winapi.EnumTopWindows(true)
		}
		return jsonResult(out), nil, nil
	})

	type appLaunchIn struct {
		VTPPath       string `json:"vtp_path,omitempty" jsonschema:"Optional .vtp project file to open directly in 3DVista Virtual Tour Pro"`
		FocusExisting bool   `json:"focus_existing,omitempty" jsonschema:"If 3DVista already has a visible window, focus it instead of launching a second instance (default true when vtp_path is empty)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_launch",
		Description: "Launch 3DVista Virtual Tour Pro 2026.0.3 (optionally opening a specific .vtp project) or restore/focus its existing desktop window via native Win32 APIs.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in appLaunchIn) (*mcp.CallToolResult, any, error) {
		st, _ := winapi.Get3DVistaStatus()
		if in.FocusExisting || (in.VTPPath == "" && st.Running) {
			for _, w := range st.Windows {
				if w.Visible && w.Width > 100 && w.Height > 100 {
					winapi.FocusWindow(w.HWND)
					return jsonResult(map[string]any{
						"action": "focused_existing",
						"hwnd":   w.HWND,
						"pid":    w.PID,
						"title":  w.Title,
					}), nil, nil
				}
			}
		}
		pid, err := winapi.LaunchApp(a.Env.AppExe, in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"action":   "launched",
			"pid":      pid,
			"app_exe":  a.Env.AppExe,
			"vtp_path": in.VTPPath,
		}), nil, nil
	})

	type appScreenshotIn struct {
		HWND        uint64 `json:"hwnd,omitempty" jsonschema:"Specific Win32 HWND to capture (0 auto-detects the active 3DVista window; pass full_desktop=true for entire screen)"`
		FullDesktop bool   `json:"full_desktop,omitempty" jsonschema:"Capture the entire primary desktop instead of a single window"`
		AsJPEG      bool   `json:"as_jpeg,omitempty" jsonschema:"Encode as JPEG instead of PNG (smaller payload; default false)"`
		SaveToPath  string `json:"save_to_path,omitempty" jsonschema:"Optional file path to save the captured screenshot"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_screenshot",
		Description: "Capture a DPI-aware native Win32 PrintWindow/BitBlt screenshot of 3DVista Virtual Tour Pro (or any HWND / full desktop) and return it visually as ImageContent.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in appScreenshotIn) (*mcp.CallToolResult, any, error) {
		var targetHWND uintptr
		targetTitle := "Primary Desktop"
		if !in.FullDesktop {
			if in.HWND != 0 {
				targetHWND = uintptr(in.HWND)
				targetTitle = fmt.Sprintf("HWND 0x%X", in.HWND)
			} else {
				st, _ := winapi.Get3DVistaStatus()
				for _, w := range st.Windows {
					if w.Visible && w.Width > 100 && w.Height > 100 {
						targetHWND = w.HWND
						targetTitle = w.Title
						break
					}
				}
				if targetHWND == 0 {
					return nil, nil, fmt.Errorf("no visible 3DVista desktop window found (set full_desktop=true or launch 3DVista with app_launch)")
				}
			}
		}

		imgBytes, w, h, err := winapi.CaptureWindow(targetHWND, in.AsJPEG)
		if err != nil {
			return nil, nil, err
		}
		mime := "image/png"
		if in.AsJPEG {
			mime = "image/jpeg"
		}
		if in.SaveToPath != "" {
			_ = os.MkdirAll(filepath.Dir(in.SaveToPath), 0o755)
			_ = os.WriteFile(in.SaveToPath, imgBytes, 0o644)
		}
		return imageAndJSONResult(imgBytes, mime, map[string]any{
			"hwnd":         uint64(targetHWND),
			"window_title": targetTitle,
			"width":        w,
			"height":       h,
			"mime_type":    mime,
			"saved_path":   in.SaveToPath,
		}), nil, nil
	})

	type appInputIn struct {
		Action     string  `json:"action" jsonschema:"Input action: click, double_click, right_click, scroll, hotkey, type_text, or focus"`
		HWND       uint64  `json:"hwnd,omitempty" jsonschema:"Target window HWND (0 auto-detects the visible 3DVista window)"`
		NormX      float64 `json:"norm_x,omitempty" jsonschema:"Window-relative horizontal coordinate 0..1 (for click/double_click/right_click/scroll)"`
		NormY      float64 `json:"norm_y,omitempty" jsonschema:"Window-relative vertical coordinate 0..1 (for click/double_click/right_click/scroll)"`
		WheelDelta int32   `json:"wheel_delta,omitempty" jsonschema:"Mouse wheel delta for scroll (+120 up, -120 down)"`
		Combo      string  `json:"combo,omitempty" jsonschema:"Keyboard shortcut for hotkey (e.g. Ctrl+S, Ctrl+O, F5, Enter, Escape)"`
		Text       string  `json:"text,omitempty" jsonschema:"Unicode text string to type for type_text"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_input",
		Description: "Send native Win32 input (click, double_click, right_click, scroll, hotkey, type_text, focus) to 3DVista Virtual Tour Pro using DPI-aware normalized window coordinates.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in appInputIn) (*mcp.CallToolResult, any, error) {
		targetHWND := uintptr(in.HWND)
		if targetHWND == 0 {
			st, _ := winapi.Get3DVistaStatus()
			for _, w := range st.Windows {
				if w.Visible && w.Width > 100 && w.Height > 100 {
					targetHWND = w.HWND
					break
				}
			}
		}

		act := strings.ToLower(strings.TrimSpace(in.Action))
		switch act {
		case "focus":
			if targetHWND == 0 {
				return nil, nil, fmt.Errorf("no visible 3DVista window to focus")
			}
			winapi.FocusWindow(targetHWND)
			return jsonResult(map[string]any{"ok": true, "action": act, "hwnd": uint64(targetHWND)}), nil, nil
		case "click", "double_click", "right_click":
			x, y, err := winapi.ClickNormalized(targetHWND, in.NormX, in.NormY, act == "right_click", act == "double_click")
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(map[string]any{"ok": true, "action": act, "hwnd": uint64(targetHWND), "screen_x": x, "screen_y": y}), nil, nil
		case "scroll":
			delta := in.WheelDelta
			if delta == 0 {
				delta = -120
			}
			if err := winapi.ScrollAt(targetHWND, in.NormX, in.NormY, delta); err != nil {
				return nil, nil, err
			}
			return jsonResult(map[string]any{"ok": true, "action": act, "hwnd": uint64(targetHWND), "wheel_delta": delta}), nil, nil
		case "hotkey":
			if in.Combo == "" {
				return nil, nil, fmt.Errorf("combo is required for hotkey")
			}
			if err := winapi.SendHotkey(targetHWND, in.Combo); err != nil {
				return nil, nil, err
			}
			return jsonResult(map[string]any{"ok": true, "action": act, "hwnd": uint64(targetHWND), "combo": in.Combo}), nil, nil
		case "type_text":
			winapi.TypeText(targetHWND, in.Text)
			return jsonResult(map[string]any{"ok": true, "action": act, "hwnd": uint64(targetHWND), "typed_len": len(in.Text)}), nil, nil
		default:
			return nil, nil, fmt.Errorf("unknown app_input action %q (use click, double_click, right_click, scroll, hotkey, type_text, focus)", in.Action)
		}
	})
}
