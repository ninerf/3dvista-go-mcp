package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/install"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
	"github.com/ninerf/3dvista-go-mcp/internal/vts"
)

func (a *App) registerVTPTools(srv *mcp.Server) {
	type vtpInspectIn struct {
		VTPPath string `json:"vtp_path" jsonschema:"Path to the .vtp project file"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_inspect",
		Description: "Inspect any 3DVista .vtp project file in full detail: scenes, panoramas, source paths, initial cameras, GPS, all hotspots & actions, skin components, embedded assets, locales, publish settings, and detected features.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in vtpInspectIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(proj.Inspect()), nil, nil
	})

	type createTourIn struct {
		TourName            string                 `json:"tour_name" jsonschema:"Display title of the virtual tour"`
		OutputPath          string                 `json:"output_path" jsonschema:"Destination .vtp file path"`
		FootageDir          string                 `json:"footage_dir,omitempty" jsonschema:"Optional folder of raw 360° images/videos to auto-discover if scenes is omitted"`
		Scenes              []vtp.FootageSceneSpec `json:"scenes,omitempty" jsonschema:"Explicit ordered list of 360° scenes with label, source_path, initial_yaw/pitch, GPS, tags"`
		Links               []vtp.LinkSpec         `json:"links,omitempty" jsonschema:"Navigation links between scenes (from, to, yaw, pitch, reciprocal, label)"`
		AutoChainSequential bool                   `json:"auto_chain_sequential,omitempty" jsonschema:"If true and links is empty, auto-chain consecutive scenes bidirectionally"`
		SkinPathOrName      string                 `json:"skin,omitempty" jsonschema:"Optional bundled .vts skin name or custom .vts path to apply"`
		TripodCapPNG        string                 `json:"tripod_cap_png,omitempty" jsonschema:"Optional tripod cap PNG to apply to all panoramas"`
		Enable3DTransitions bool                   `json:"enable_3d_transitions,omitempty" jsonschema:"Enable 3DVista 3D panorama transitions (default true)"`
		RelativePaths       bool                   `json:"relative_paths,omitempty" jsonschema:"Store panorama source paths relative to the .vtp directory when possible"`
		RegisterInApp       bool                   `json:"register_in_app,omitempty" jsonschema:"Register the new .vtp directly in ~/.VirtualTour/system/projects.xml"`
		Language            string                 `json:"language,omitempty" jsonschema:"Primary locale code (default en)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_create_from_footage",
		Description: "End-to-end virtual tour creator: builds a complete, valid 3DVista 2025/2026 .vtp project directly from raw 360° footage/scenes, wiring cameras, hotspots (with reciprocal return links), tripod caps, skin, locales, and optional registration in 3DVista's My Tours.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in createTourIn) (*mcp.CallToolResult, any, error) {
		defaultIcon := vts.RenderButtonPNG(vts.ButtonRenderStyle{
			Width: 128, Height: 128, Icon: "arrow", BgHex: "#0F172A", AccentHex: "#38BDF8", TextHex: "#F8FAFC", BgAlpha: 0.88, Style: "glass",
		})
		proj, err := vtp.CreateFromFootage(vtp.CreateTourOptions{
			TourName:            in.TourName,
			OutputPath:          in.OutputPath,
			FootageDir:          in.FootageDir,
			Scenes:              in.Scenes,
			Links:               in.Links,
			AutoChainSequential: in.AutoChainSequential,
			Enable3DTransitions: in.Enable3DTransitions,
			Language:            in.Language,
			TripodCapPNG:        in.TripodCapPNG,
			DefaultHotspotPNG:   defaultIcon,
			DefaultHotspotName:  "Hotspot_Nav_Arrow.png",
			RelativePaths:       in.RelativePaths,
			PublishWeb:          true,
		})
		if err != nil {
			return nil, nil, err
		}
		var skinApplied any
		if in.SkinPathOrName != "" {
			skPath := a.Env.ResolveSkinPath(in.SkinPathOrName)
			if sa, err := proj.ApplyVTS(skPath); err == nil {
				skinApplied = sa
			}
		}
		saved, _, err := proj.Save(in.OutputPath, true)
		if err != nil {
			return nil, nil, err
		}
		var regEntry any
		if in.RegisterInApp {
			if e, err := a.Env.RegisterProject(in.TourName, vtp.StringVal(proj.Root, "uid"), saved, true); err == nil {
				regEntry = e
			}
		}
		return jsonResult(map[string]any{
			"saved_path":   saved,
			"uid":          vtp.StringVal(proj.Root, "uid"),
			"skin_applied": skinApplied,
			"registered":   regEntry,
			"summary":      proj.Inspect(),
		}), nil, nil
	})

	type addPanoIn struct {
		VTPPath string `json:"vtp_path" jsonschema:"Path to existing .vtp file"`
		vtp.AddPanoramaParams
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_add_panorama",
		Description: "Add a new 360° equirectangular panorama scene (with camera, sequence, GPS, tags, and locale label) to an existing .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in addPanoIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		id, err := proj.AddPanorama(in.AddPanoramaParams)
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"panorama_id": id, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type editPanoIn struct {
		VTPPath string `json:"vtp_path" jsonschema:"Path to .vtp file"`
		vtp.EditPanoramaParams
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_edit_panorama",
		Description: "Edit a panorama's display label, initial camera (yaw, pitch), GPS coordinates, or color filters (brightness, contrast, saturation, gamma).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in editPanoIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		id, err := proj.EditPanorama(in.EditPanoramaParams)
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"scene_id": id, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type setHotspotIn struct {
		VTPPath       string `json:"vtp_path" jsonschema:"Path to .vtp project"`
		LibraryItemID string `json:"library_item_id,omitempty" jsonschema:"Optional ID from library_search (hotspotsPanoramas) to use an official built-in 3DVista hotspot icon/asset"`
		vtp.SetHotspotParams
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_set_hotspot",
		Description: "Create or update any 3DVista panorama hotspot (openPanorama with optional automatic reciprocal return link, text/info, popupImage, popupVideo, popupPDF, popupWebFrame, quadVideo, polygon area, openURL, showHide, executeJS, audio, openModel3D, openFloorPlan, quiz). Supports custom PNGs or any of the 339 built-in 3DVista library hotspots.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in setHotspotIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		params := in.SetHotspotParams
		if in.LibraryItemID != "" {
			def, assetFiles, err := a.Env.LoadLibraryDefinition(install.LibHotspotsPanoramas, in.LibraryItemID)
			if err != nil {
				return nil, nil, fmt.Errorf("load library hotspot %s: %w", in.LibraryItemID, err)
			}
			if ld, ok := def["libraryData"].(map[string]any); ok {
				params.LibraryData = map[string]string{}
				for k, v := range ld {
					if s, ok := v.(string); ok {
						params.LibraryData[k] = s
					}
				}
			}
			if len(assetFiles) > 0 && params.IconPNGPath == "" {
				// Prefer non-thumbnail PNG
				chosen := assetFiles[0]
				for _, af := range assetFiles {
					if filepath.Base(af) != "thumbnail.png" {
						chosen = af
						break
					}
				}
				if b, err := os.ReadFile(chosen); err == nil {
					params.IconPNGBytes = b
					params.EmbeddedAssetName = filepath.Base(chosen)
				}
			}
		}
		res, err := proj.SetHotspot(params)
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"hotspot": res, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type deleteHotspotIn struct {
		VTPPath   string `json:"vtp_path" jsonschema:"Path to .vtp project"`
		Scene     string `json:"scene" jsonschema:"Scene label or ID"`
		HotspotID string `json:"hotspot_id" jsonschema:"Hotspot overlay ID to delete"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_delete_hotspot",
		Description: "Delete a hotspot overlay and its clickable areas from a scene in a .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in deleteHotspotIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		if err := proj.DeleteHotspot(in.Scene, in.HotspotID); err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"deleted": in.HotspotID, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type tripodCapIn struct {
		VTPPath    string  `json:"vtp_path" jsonschema:"Path to .vtp project"`
		Scene      string  `json:"scene,omitempty" jsonschema:"Scene label/ID, or 'all' to apply tripod cap to every panorama"`
		CapPNGPath string  `json:"cap_png_path" jsonschema:"Path to tripod cap PNG image"`
		HFOV       float64 `json:"hfov,omitempty" jsonschema:"Angular diameter of cap in degrees (default 32)"`
		Angle      float64 `json:"angle,omitempty" jsonschema:"Rotation angle in degrees"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_set_tripod_cap",
		Description: "Attach a TripodCapPanoramaOverlayEditable nadir cap PNG to one or all panoramas in a .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in tripodCapIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		applied := 0
		if in.Scene == "" || in.Scene == "all" {
			for _, mid := range proj.MediaIDs() {
				if d := proj.DefByRef(mid); d != nil && vtp.StringVal(d, "class") == "PanoramaEditable" {
					if err := proj.SetTripodCap(mid, in.CapPNGPath, in.HFOV, in.Angle); err == nil {
						applied++
					}
				}
			}
		} else {
			if err := proj.SetTripodCap(in.Scene, in.CapPNGPath, in.HFOV, in.Angle); err != nil {
				return nil, nil, err
			}
			applied = 1
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"applied_count": applied, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type addEffectIn struct {
		VTPPath    string  `json:"vtp_path" jsonschema:"Path to .vtp project"`
		Scene      string  `json:"scene" jsonschema:"Scene label or ID"`
		EffectType string  `json:"effect_type" jsonschema:"Effect type: lensFlare, dust, rain, or snow"`
		Yaw        float64 `json:"yaw" jsonschema:"Yaw position in degrees (for lensFlare)"`
		Pitch      float64 `json:"pitch" jsonschema:"Pitch position in degrees (for lensFlare)"`
		Intensity  float64 `json:"intensity,omitempty" jsonschema:"Intensity 0..1 (default 0.7)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_add_effect",
		Description: "Add atmospheric/lighting visual effects (lensFlare, dust, rain, snow) to a panorama in a .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in addEffectIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		id, err := proj.AddEffect(in.Scene, in.EffectType, in.Yaw, in.Pitch, in.Intensity)
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"effect_id": id, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type addAudioIn struct {
		VTPPath     string  `json:"vtp_path" jsonschema:"Path to .vtp project"`
		Scene       string  `json:"scene" jsonschema:"Scene label or ID"`
		AudioPath   string  `json:"audio_path" jsonschema:"Path to audio file (.mp3/.wav/.ogg)"`
		Label       string  `json:"label,omitempty" jsonschema:"Display label for the audio source"`
		Directional bool    `json:"directional,omitempty" jsonschema:"True for 3D DirectionalPanoramaAudio, false for ambient PanoramaAudio"`
		Yaw         float64 `json:"yaw,omitempty" jsonschema:"3D sound yaw angle"`
		Pitch       float64 `json:"pitch,omitempty" jsonschema:"3D sound pitch angle"`
		MaxAngle    float64 `json:"max_angle,omitempty" jsonschema:"Directional sound cone angle in degrees (default 140)"`
		Autoplay    bool    `json:"autoplay,omitempty" jsonschema:"Autoplay on entering panorama"`
		Loop        bool    `json:"loop,omitempty" jsonschema:"Loop audio playback"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_add_audio",
		Description: "Attach ambient (PanoramaAudio) or 3D spatial (DirectionalPanoramaAudio) audio to a panorama in a .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in addAudioIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		id, err := proj.AddAudio(in.Scene, in.AudioPath, in.Label, in.Directional, in.Yaw, in.Pitch, in.MaxAngle, in.Autoplay, in.Loop)
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"audio_id": id, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type addMediaFeatureIn struct {
		VTPPath     string   `json:"vtp_path" jsonschema:"Path to .vtp project"`
		Kind        string   `json:"kind" jsonschema:"Feature type: video360, floorplan, floorplan_pin, model3d, gaussian_splat, or photo_album"`
		Label       string   `json:"label,omitempty" jsonschema:"Title/label of the media or pin"`
		SourcePath  string   `json:"source_path,omitempty" jsonschema:"Path to 360 video, floorplan image, .glb/.gltf model, or .ply/.splat Gaussian splat"`
		PhotoPaths  []string `json:"photo_paths,omitempty" jsonschema:"Photo paths for photo_album"`
		FloorPlan   string   `json:"floorplan,omitempty" jsonschema:"Floorplan scene selector (for floorplan_pin)"`
		TargetScene string   `json:"target_scene,omitempty" jsonschema:"Target panorama selector (for floorplan_pin)"`
		XPercent    float64  `json:"x_percent,omitempty" jsonschema:"Pin X position % on floorplan (0..100)"`
		YPercent    float64  `json:"y_percent,omitempty" jsonschema:"Pin Y position % on floorplan (0..100)"`
		RadarYaw    float64  `json:"radar_yaw,omitempty" jsonschema:"Radar cone initial angle on floorplan"`
		CameraMode  string   `json:"camera_mode,omitempty" jsonschema:"For model3d/gaussian_splat: orbit, flyover, or firstperson"`
		Language    string   `json:"language,omitempty" jsonschema:"Locale code (default en)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_add_media_feature",
		Description: "Add any 3DVista 2026 media type to a .vtp project: 360° Video, Floor Plan, Floor Plan Radar Pin, 3D Model (glTF/GLB/3DTiles), Gaussian Splat (.ply/.splat), or Photo Album.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in addMediaFeatureIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		var id string
		switch in.Kind {
		case "video360":
			id, err = proj.AddVideo360(vtp.AddVideo360Params{Label: in.Label, SourcePath: in.SourcePath, Language: in.Language})
		case "floorplan":
			id, err = proj.AddFloorPlan(in.Label, in.SourcePath, in.Language)
		case "floorplan_pin":
			id, err = proj.AddFloorPlanPin(in.FloorPlan, in.TargetScene, in.XPercent, in.YPercent, in.RadarYaw, in.Label, in.Language)
		case "model3d":
			id, err = proj.AddModel3D(in.Label, in.SourcePath, "model3d", in.CameraMode, in.Language)
		case "gaussian_splat":
			id, err = proj.AddModel3D(in.Label, in.SourcePath, "gaussian", in.CameraMode, in.Language)
		case "photo_album":
			id, err = proj.AddPhotoAlbum(in.Label, in.PhotoPaths, in.Language)
		default:
			return nil, nil, fmt.Errorf("unsupported kind %q", in.Kind)
		}
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"kind": in.Kind, "id": id, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type setSkinBtnIn struct {
		VTPPath string `json:"vtp_path" jsonschema:"Path to .vtp project"`
		vtp.SkinButtonParams
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_set_skin_button",
		Description: "Add or update a skin UI button or component (IconButton, Button, CloseButton, Container, HTMLText, WebFrame) directly in a .vtp project for general or mobile devices.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in setSkinBtnIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		id, err := proj.SetSkinButton(in.SkinButtonParams)
		if err != nil {
			return nil, nil, err
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"component_id": id, "saved_path": saved, "backup_path": bak}), nil, nil
	})

	type configureTourIn struct {
		VTPPath        string            `json:"vtp_path" jsonschema:"Path to .vtp project"`
		Settings       map[string]any    `json:"settings,omitempty" jsonschema:"Global ShowProject settings (publishWeb, publishAutoexecutableWindows, publishScorm, publishTDVCloud, publishGSV, enablePanorama3DTransition, panorama3DTransitionDuration, gyroscopeEnabled, gazeModeEnabled, enableSubtitles, textToSpeechConfig, exportFolderPath, tourName, etc.)"`
		LocaleTexts    map[string]string `json:"locale_texts,omitempty" jsonschema:"Optional locale key->value updates"`
		Language       string            `json:"language,omitempty" jsonschema:"Locale language code (default en)"`
		ApplyVTSSkin   string            `json:"apply_vts_skin,omitempty" jsonschema:"Optional bundled skin name or .vts path to import into this .vtp"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_configure_tour",
		Description: "Configure global 3DVista tour settings (Web/Autoexecutable/Kiosk/SCORM/TDVCloud/GSV publish flags, 3D transitions, VR/gyro/gaze, TTS, subtitles, locales) and/or apply a .vts skin directly into a .vtp project.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in configureTourIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		if len(in.Settings) > 0 {
			proj.ConfigureTour(in.Settings)
		}
		lang := in.Language
		if lang == "" {
			lang = "en"
		}
		for k, v := range in.LocaleTexts {
			proj.SetLocaleText(k, v, lang)
		}
		var skinRes any
		if in.ApplyVTSSkin != "" {
			skPath := a.Env.ResolveSkinPath(in.ApplyVTSSkin)
			skinRes, err = proj.ApplyVTS(skPath)
			if err != nil {
				return nil, nil, err
			}
		}
		saved, bak, err := proj.Save("", true)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"saved_path":   saved,
			"backup_path":  bak,
			"skin_applied": skinRes,
		}), nil, nil
	})
}
