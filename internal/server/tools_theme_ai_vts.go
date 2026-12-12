package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/ai"
	"github.com/ninerf/3dvista-go-mcp/internal/theme"
	"github.com/ninerf/3dvista-go-mcp/internal/vision360"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
	"github.com/ninerf/3dvista-go-mcp/internal/vts"
)

func (a *App) registerThemeAIVTSTools(srv *mcp.Server) {
	type themeExtractIn struct {
		Path string `json:"path" jsonschema:"Path to a .vtp project, .vts skin, or published HTML5 export directory"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "theme_extract",
		Description: "Extract the complete visual DNA (polarity, primary/secondary/accent/text/border colors, pixel-sampled embedded button colors, font family, border radius, opacity, button style, dominant hotspot library family, median hotspot HFOV, and AI design prompt) from any .vtp tour, .vts skin, or HTML5 export.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in themeExtractIn) (*mcp.CallToolResult, any, error) {
		resolved := in.Path
		if !strings.ContainsAny(resolved, `/\`) && !strings.HasSuffix(strings.ToLower(resolved), ".vtp") {
			if candidate := a.Env.ResolveSkinPath(resolved); candidate != "" {
				resolved = candidate
			}
		}
		th, err := theme.ExtractAuto(resolved)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(th), nil, nil
	})

	type aiGenerateButtonIn struct {
		// Theme sources (optional: auto-extracted from vtp_path / vts_path / export_dir)
		VTPPath   string `json:"vtp_path,omitempty" jsonschema:"Path to a .vtp project to extract the tour's visual theme (and optionally inspect a scene or inject the generated button directly)"`
		VTSPath   string `json:"vts_path,omitempty" jsonschema:"Alternative theme source: path or bundled name of a .vts skin"`
		ExportDir string `json:"export_dir,omitempty" jsonschema:"Alternative theme source: path to a published HTML5 tour export directory"`

		// Optional 360° room visual context so vision LLMs (GPT/Gemini/Claude/OpenAI-compatible) see the actual place
		Scene            string  `json:"scene,omitempty" jsonschema:"Scene label or ID inside vtp_path to inspect visually and/or inject the generated hotspot into"`
		ImagePath        string  `json:"image_path,omitempty" jsonschema:"Optional standalone 360° equirectangular photo/video path for visual room context"`
		Yaw              float64 `json:"yaw,omitempty" jsonschema:"Yaw in degrees where the button sits (used both for extracting the 360° room view and optional hotspot injection)"`
		Pitch            float64 `json:"pitch,omitempty" jsonschema:"Pitch in degrees where the button sits"`
		HFOV             float64 `json:"hfov,omitempty" jsonschema:"Horizontal FOV for room crop inspection (default 90) or hotspot HFOV override"`
		HotspotHFOV      float64 `json:"hotspot_hfov,omitempty" jsonschema:"Angular size (HFOV degrees) when injecting as a panorama hotspot (defaults to tour's median_hotspot_hfov)"`
		PlaceDescription string  `json:"place_description,omitempty" jsonschema:"Description of the room, doorway, landmark, or feature this button represents"`
		ButtonPurpose    string  `json:"button_purpose,omitempty" jsonschema:"Button purpose: navigation, info, video, audio, gallery, floorplan, model3d, url, custom"`
		CustomLabel string `json:"custom_label,omitempty" jsonschema:"Optional preferred button label (1-3 words)"`

		// Direct host AI subscription design (ZERO API keys needed — your current AI inspects 360° image + theme and passes these directly!)
		CustomSVG string `json:"custom_svg,omitempty" jsonschema:"Zero-API-key: custom <svg>...</svg> icon/button artwork crafted by your existing subscription AI, rendered cleanly to transparent normal/hover/pressed PNGs"`
		Icon      string `json:"icon,omitempty" jsonschema:"Zero-API-key host design icon key (arrow, door, home, info, map, gallery, video, audio, vr, fullscreen, share, menu, bed, pool, cafe, star, camera, compass, cube3d, shop, play)"`
		BgHex     string `json:"bg_hex,omitempty" jsonschema:"Zero-API-key background color override (#RRGGBB) harmonized with tour theme"`
		AccentHex string `json:"accent_hex,omitempty" jsonschema:"Zero-API-key accent/border color override (#RRGGBB) harmonized with tour theme"`
		TextHex   string `json:"text_hex,omitempty" jsonschema:"Zero-API-key text/icon color override (#RRGGBB)"`
		Tooltip   string `json:"tooltip,omitempty" jsonschema:"Hover tooltip text override"`
		Style     string `json:"style,omitempty" jsonschema:"Button visual style: glass, pill, solid, or outline"`

		// AI model configuration: supports existing subscriptions (no API keys) OR optional API keys
		Provider    string `json:"provider,omitempty" jsonschema:"AI source: auto, subscription (host -> mcp-sampling -> codex/claude/gemini CLIs -> local), host, mcp-sampling, codex-cli, claude-cli, gemini-cli, local, openai, gemini, anthropic, or openai-compatible"`
		Model       string `json:"model,omitempty" jsonschema:"Optional model ID (e.g. gpt-5, gpt-4o, gemini-2.5-flash, claude-sonnet-4-5, or local Ollama/OpenRouter model)"`
		ImageModel  string `json:"image_model,omitempty" jsonschema:"Optional raster image model when use_image_gen=true with OpenAI key (e.g. gpt-image-1, dall-e-3)"`
		BaseURL     string `json:"base_url,omitempty" jsonschema:"Custom OpenAI-compatible API base URL (e.g. OpenRouter, Azure, vLLM, Ollama)"`
		APIKey      string `json:"api_key,omitempty" jsonschema:"Optional API key override (not required for host, mcp-sampling, codex-cli, claude-cli, gemini-cli, subscription, or local)"`
		UseImageGen bool   `json:"use_image_gen,omitempty" jsonschema:"If true with OpenAI/OpenAI-compatible API key, call /images/generations for raster icon art"`

		// Output sizing & saving
		Width     int    `json:"width,omitempty" jsonschema:"Rendered button PNG width in pixels (default 240 with label, 128 icon-only)"`
		Height    int    `json:"height,omitempty" jsonschema:"Rendered button PNG height in pixels (default 72 with label, 128 icon-only)"`
		OutputDir string `json:"output_dir,omitempty" jsonschema:"Optional folder to save *_normal.png, *_hover.png, and *_pressed.png"`
		FileStem  string `json:"file_stem,omitempty" jsonschema:"Optional base filename stem when saving PNGs"`

		// Optional direct injection into vtp_path
		InjectAs        string `json:"inject_as,omitempty" jsonschema:"Optional direct injection into vtp_path: 'hotspot' or 'skin_button'"`
		ActionType      string `json:"action_type,omitempty" jsonschema:"Action when injecting (e.g. openPanorama, text, popupImage, openURL, mediaControl, showHide, executeJS)"`
		TargetScene     string `json:"target_scene,omitempty" jsonschema:"Target scene label or ID when injecting an openPanorama hotspot/button"`
		TargetComponent string `json:"target_component,omitempty" jsonschema:"Target skin component ID for showHide actions"`
		URL             string `json:"url,omitempty" jsonschema:"URL for openURL/popupWebFrame actions"`
		JSCode          string `json:"js_code,omitempty" jsonschema:"JavaScript code for executeJS actions"`
		MediaControl    string `json:"media_control,omitempty" jsonschema:"Media control name for skin_button mediaControl actions"`
		Reciprocal      bool   `json:"reciprocal,omitempty" jsonschema:"When injecting an openPanorama hotspot, also create a reciprocal return hotspot in target_scene"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ai_generate_button",
		Description: "Generate a custom, room-aware, theme-matched 3DVista button/hotspot PNG (normal/hover/pressed states) by extracting the tour's TourTheme + optional rectilinear 360° room view. Works WITHOUT API keys via your existing AI subscription (provider='host' with custom_svg/icon/colors, provider='mcp-sampling', provider='subscription' using host/sampling/codex-cli/claude-cli/gemini-cli, or built-in pure-Go SDF+Montserrat renderer), and also supports optional OpenAI/Gemini/Claude/OpenAI-compatible API keys. Returns PNG ImageContent and can inject directly into a .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in aiGenerateButtonIn) (*mcp.CallToolResult, any, error) {
		var th theme.TourTheme
		var loadedProj *vtp.Project
		var err error

		switch {
		case in.VTPPath != "":
			loadedProj, err = vtp.Load(in.VTPPath)
			if err != nil {
				return nil, nil, err
			}
			th = theme.ExtractFromVTP(loadedProj)
		case in.VTSPath != "":
			skPath := a.Env.ResolveSkinPath(in.VTSPath)
			th, err = theme.ExtractAuto(skPath)
			if err != nil {
				return nil, nil, err
			}
		case in.ExportDir != "":
			th, err = theme.ExtractFromExport(in.ExportDir)
			if err != nil {
				return nil, nil, err
			}
		default:
			th = theme.TourTheme{
				Title:             "Custom Tour",
				Polarity:          "dark",
				PrimaryHex:        "#0F172A",
				SecondaryHex:      "#1E293B",
				AccentHex:         "#38BDF8",
				TextHex:           "#F8FAFC",
				BorderHex:         "#38BDF8",
				FontFamily:        "Montserrat",
				BorderRadius:      12,
				BackgroundOpacity: 0.88,
				ButtonStyle:       "glass",
				MedianHotspotHFOV: 14,
				DesignPrompt:      "Clean dark glass UI with #0F172A surface, #38BDF8 cyan accent, #F8FAFC text, Montserrat typography, 12px radius.",
			}
		}

		// Optionally extract a distortion-free 360° rectilinear crop of the actual room at (yaw, pitch)
		var cropJPEG []byte
		var cropSource string
		if in.ImagePath != "" || (in.VTPPath != "" && in.Scene != "") {
			imgPath, _, _, cleanup, rerr := a.resolve360Target(ctx, in.ImagePath, in.VTPPath, in.Scene, false, 1.0)
			if rerr == nil && imgPath != "" {
				if cleanup != nil {
					defer cleanup()
				}
				if src, lerr := vision360.LoadEquirectImage(imgPath); lerr == nil {
					hfov := in.HFOV
					if hfov <= 0 {
						hfov = 90
					}
					_, projRes := vision360.ProjectRectilinear(src, in.Yaw, in.Pitch, hfov, 640, 420, false, nil)
					cropJPEG = projRes.ImageBytes
					cropSource = imgPath
				}
			}
		}

		placeDesc := strings.TrimSpace(in.PlaceDescription)
		if placeDesc == "" && in.Scene != "" {
			placeDesc = in.Scene
		}
		purpose := strings.TrimSpace(in.ButtonPurpose)
		if purpose == "" {
			purpose = "navigation"
		}

		var specOverride *ai.ButtonDesignSpec
		if in.Icon != "" || in.BgHex != "" || in.AccentHex != "" || in.TextHex != "" || in.Tooltip != "" || in.Style != "" || in.CustomSVG != "" || in.CustomLabel != "" {
			specOverride = &ai.ButtonDesignSpec{
				PlaceSummary: placeDesc,
				Label:        in.CustomLabel,
				Tooltip:      in.Tooltip,
				Icon:         in.Icon,
				BgHex:        in.BgHex,
				AccentHex:    in.AccentHex,
				TextHex:      in.TextHex,
				Style:        in.Style,
				SVG:          in.CustomSVG,
			}
		}

		// Wire zero-API-key MCP sampling when host client supports sampling/createMessage
		var samplingFn ai.SamplingFunc
		if req != nil && req.Session != nil {
			initParams := req.Session.InitializeParams()
			if initParams != nil && initParams.Capabilities != nil && initParams.Capabilities.Sampling != nil {
				sess := req.Session
				samplingFn = func(sctx context.Context, prompt string, imageJPEG []byte) (string, string, error) {
					msgs := []*mcp.SamplingMessage{
						{Role: "user", Content: &mcp.TextContent{Text: prompt}},
					}
					if len(imageJPEG) > 0 {
						msgs = append(msgs, &mcp.SamplingMessage{
							Role:    "user",
							Content: &mcp.ImageContent{Data: imageJPEG, MIMEType: "image/jpeg"},
						})
					}
					res, serr := sess.CreateMessage(sctx, &mcp.CreateMessageParams{
						MaxTokens:    900,
						Messages:     msgs,
						SystemPrompt: "You are a 3DVista virtual tour UI designer. Return ONLY valid JSON matching the requested schema.",
					})
					if serr != nil {
						return "", "", serr
					}
					if tc, ok := res.Content.(*mcp.TextContent); ok {
						return tc.Text, res.Model, nil
					}
					return "", res.Model, fmt.Errorf("sampling response did not return TextContent")
				}
			}
		}

		magickPath, _ := a.Env.Binary("magick")

		genRes, err := ai.GenerateSceneAwareButton(ctx, ai.GenerateButtonRequest{
			PlaceDescription: placeDesc,
			ButtonPurpose:    purpose,
			CustomLabel:      in.CustomLabel,
			SceneCropJPEG:    cropJPEG,
			TourTheme:        th,
			Width:            in.Width,
			Height:           in.Height,
			OutputDir:        in.OutputDir,
			FileStem:         in.FileStem,
			SpecOverride:     specOverride,
			CustomSVG:        in.CustomSVG,
			SamplingFn:       samplingFn,
			MagickPath:       magickPath,
			Provider: ai.ProviderConfig{
				Provider:    in.Provider,
				Model:       in.Model,
				ImageModel:  in.ImageModel,
				BaseURL:     in.BaseURL,
				APIKey:      in.APIKey,
				UseImageGen: in.UseImageGen,
			},
		})
		if err != nil {
			return nil, nil, err
		}

		// Optional direct injection into the .vtp project
		var injection map[string]any
		if in.InjectAs != "" {
			if loadedProj == nil {
				return nil, nil, fmt.Errorf("inject_as=%q requires vtp_path", in.InjectAs)
			}
			switch strings.ToLower(strings.TrimSpace(in.InjectAs)) {
			case "hotspot":
				if in.Scene == "" {
					return nil, nil, fmt.Errorf("inject_as='hotspot' requires scene")
				}
				actionType := in.ActionType
				if actionType == "" {
					if in.TargetScene != "" {
						actionType = "openPanorama"
					} else if in.URL != "" {
						actionType = "openURL"
					} else {
						actionType = "text"
					}
				}
				hsHFOV := in.HotspotHFOV
				if hsHFOV <= 0 {
					hsHFOV = th.MedianHotspotHFOV
				}
				if hsHFOV <= 0 {
					hsHFOV = 14
				}
				hsRes, herr := loadedProj.SetHotspot(vtp.SetHotspotParams{
					SceneSelector:   in.Scene,
					ActionType:      actionType,
					TargetScene:     in.TargetScene,
					TargetComponent: in.TargetComponent,
					URL:             in.URL,
					JSCode:          in.JSCode,
					Yaw:             in.Yaw,
					Pitch:           in.Pitch,
					HFOV:            hsHFOV,
					Label:           genRes.Spec.Label,
					Tooltip:         genRes.Spec.Tooltip,
					IconPNGBytes:    genRes.NormalPNG,
					Reciprocal:      in.Reciprocal,
				})
				if herr != nil {
					return nil, nil, fmt.Errorf("inject hotspot: %w", herr)
				}
				saved, bak, serr := loadedProj.Save("", true)
				if serr != nil {
					return nil, nil, serr
				}
				injection = map[string]any{
					"type":        "hotspot",
					"result":      hsRes,
					"saved_path":  saved,
					"backup_path": bak,
				}
			case "skin_button":
				btnID, berr := loadedProj.SetSkinButton(vtp.SkinButtonParams{
					Name:            genRes.Spec.Label,
					Class:           "IconButton",
					Tooltip:         genRes.Spec.Tooltip,
					Width:           float64(maxIntServer(48, in.Width/2)),
					Height:          float64(maxIntServer(48, in.Height/2)),
					BorderRadius:    th.BorderRadius,
					IconPNGBytes:    genRes.NormalPNG,
					ActionType:      in.ActionType,
					TargetScene:     in.TargetScene,
					TargetComponent: in.TargetComponent,
					URL:             in.URL,
					JSCode:          in.JSCode,
					MediaControl:    in.MediaControl,
				})
				if berr != nil {
					return nil, nil, fmt.Errorf("inject skin_button: %w", berr)
				}
				saved, bak, serr := loadedProj.Save("", true)
				if serr != nil {
					return nil, nil, serr
				}
				injection = map[string]any{
					"type":         "skin_button",
					"component_id": btnID,
					"saved_path":   saved,
					"backup_path":  bak,
				}
			default:
				return nil, nil, fmt.Errorf("unsupported inject_as %q (use 'hotspot' or 'skin_button')", in.InjectAs)
			}
		}

		meta := map[string]any{
			"provider_used":       genRes.ProviderUsed,
			"model_used":          genRes.ModelUsed,
			"mode":                genRes.Mode,
			"spec":                genRes.Spec,
			"normal_path":         genRes.NormalPath,
			"hover_path":          genRes.HoverPath,
			"pressed_path":        genRes.PressedPath,
			"notes":               genRes.Notes,
			"used_360_room_crop":  len(cropJPEG) > 0,
			"room_crop_source":    cropSource,
			"extracted_theme":     th,
			"vtp_injection":       injection,
		}
		return imageAndJSONResult(genRes.NormalPNG, "image/png", meta), nil, nil
	})

	type vtsReadIn struct {
		VTSPath string `json:"vts_path" jsonschema:"Path to a .vts skin file or name of any of the 51 bundled 3DVista skins (e.g. 3DEcommerceProduct1, bottomThumbnail)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vts_read",
		Description: "Read and inspect any 3DVista .vts skin archive (supports both modern definitions-format and legacy inline-children skins, plus all 51 bundled skins).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in vtsReadIn) (*mcp.CallToolResult, any, error) {
		sk, err := vts.Load(a.Env.ResolveSkinPath(in.VTSPath))
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(sk.Inspect()), nil, nil
	})

	type vtsCreateIn struct {
		OutputPath string `json:"output_path" jsonschema:"Destination .vts file path"`
		vts.CreateSkinOptions
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vts_create",
		Description: "Generate a brand-new modern 3DVista 2026.0.3 .vts skin archive with crisp antialiased PNG buttons, responsive general/mobile layouts, custom palette, and embedded Montserrat fonts.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in vtsCreateIn) (*mcp.CallToolResult, any, error) {
		sk := vts.CreateModernSkin(in.CreateSkinOptions)
		saved, err := sk.Save(in.OutputPath)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"saved_path": saved,
			"validation": sk.Validate(),
			"summary":    sk.Inspect(),
		}), nil, nil
	})

	type vtsPatchIn struct {
		VTSPath      string   `json:"vts_path" jsonschema:"Path or bundled name of source .vts skin"`
		OutputPath   string   `json:"output_path,omitempty" jsonschema:"Optional output .vts path (defaults to overwriting vts_path)"`
		PrimaryHex   string   `json:"primary_hex,omitempty" jsonschema:"New primary background color (#RRGGBB)"`
		AccentHex    string   `json:"accent_hex,omitempty" jsonschema:"New border/accent color (#RRGGBB)"`
		TextHex      string   `json:"text_hex,omitempty" jsonschema:"New font/tooltip text color (#RRGGBB)"`
		FontFamily   string   `json:"font_family,omitempty" jsonschema:"New font family name"`
		BorderRadius *float64 `json:"border_radius,omitempty" jsonschema:"New border radius in pixels"`
		NewTitle     string   `json:"new_title,omitempty" jsonschema:"Optional new skin title"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vts_patch",
		Description: "Re-theme an existing .vts skin (colors converted automatically to 3DVista 24-bit RGB ints, fonts, border radius, title) and save as a valid .vts archive.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in vtsPatchIn) (*mcp.CallToolResult, any, error) {
		sk, err := vts.Load(a.Env.ResolveSkinPath(in.VTSPath))
		if err != nil {
			return nil, nil, err
		}
		changes := sk.PatchStyle(in.PrimaryHex, in.AccentHex, in.TextHex, in.FontFamily, in.BorderRadius)
		if in.NewTitle != "" {
			sk.Info["title"] = in.NewTitle
		}
		saved, err := sk.Save(in.OutputPath)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"saved_path":      saved,
			"patched_fields":  changes,
			"validation":      sk.Validate(),
			"component_count": sk.Inspect().ComponentCount,
		}), nil, nil
	})

	type vtsDiffIn struct {
		PathA string `json:"path_a" jsonschema:"First .vts skin path or bundled skin name"`
		PathB string `json:"path_b" jsonschema:"Second .vts skin path or bundled skin name"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vts_diff",
		Description: "Compare two .vts skin archives and report added, removed, and visually modified components.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in vtsDiffIn) (*mcp.CallToolResult, any, error) {
		skA, err := vts.Load(a.Env.ResolveSkinPath(in.PathA))
		if err != nil {
			return nil, nil, err
		}
		skB, err := vts.Load(a.Env.ResolveSkinPath(in.PathB))
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(vts.Diff(skA, skB)), nil, nil
	})

	type vtsValidateIn struct {
		VTSPath string `json:"vts_path" jsonschema:"Path or bundled name of .vts skin to validate"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vts_validate",
		Description: "Validate a .vts skin archive against the ground-truth 3DVista 2026.0.3 schema (classes, Player root, 24-bit integer RGB color checks).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in vtsValidateIn) (*mcp.CallToolResult, any, error) {
		sk, err := vts.Load(a.Env.ResolveSkinPath(in.VTSPath))
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(sk.Validate()), nil, nil
	})
}

func maxIntServer(a, b int) int {
	if a > b {
		return a
	}
	return b
}
