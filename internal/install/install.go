package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultInstallDir is the standard Windows installation directory for 3DVista Virtual Tour Pro.
const DefaultInstallDir = `C:\Program Files\3DVista\3DVista Virtual Tour`

// Environment describes the detected 3DVista installation, binaries, skins, library, and user stores.
type Environment struct {
	InstallDir    string            `json:"install_dir"`
	Installed     bool              `json:"installed"`
	AppExe        string            `json:"app_exe"`
	PlayerVersion string            `json:"player_version"`
	AppVersion    string            `json:"app_version"`
	LocalStoreDir string            `json:"local_store_dir"`
	UserConfigDir string            `json:"user_config_dir"`
	ProjectsXML   string            `json:"projects_xml"`
	SettingsXML   string            `json:"settings_xml"`
	SkinsDir      string            `json:"skins_dir"`
	LibraryDir    string            `json:"library_dir"`
	PublishLibDir string            `json:"publish_lib_dir"`
	Binaries      map[string]string `json:"binaries"`
	SkinCount     int               `json:"skin_count"`
	Skins         []string          `json:"skins,omitempty"`
}

// FeatureScreen describes one of the 11 top-level screens in 3DVista Virtual Tour Pro 2026.0.3.
type FeatureScreen struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	VTPClasses   []string `json:"vtp_classes"`
	MCPTools     []string `json:"mcp_tools"`
	Capabilities []string `json:"capabilities"`
}

// Detect inspects the workstation for 3DVista Virtual Tour Pro and all bundled native tools.
func Detect(overrideInstallDir string) Environment {
	dir := strings.TrimSpace(overrideInstallDir)
	if dir == "" {
		if envDir := strings.TrimSpace(os.Getenv("TDV_INSTALL_DIR")); envDir != "" {
			dir = envDir
		} else {
			dir = DefaultInstallDir
		}
	}

	env := Environment{
		InstallDir: dir,
		Binaries:   make(map[string]string),
	}

	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		env.Installed = true
	}

	appExe := filepath.Join(dir, "3DVista Virtual Tour.exe")
	if fileExists(appExe) {
		env.AppExe = appExe
	}

	env.SkinsDir = filepath.Join(dir, "skins")
	env.LibraryDir = filepath.Join(dir, "library")
	env.PublishLibDir = filepath.Join(dir, "assets", "publish", "lib")

	// Read tdvplayer.json for player runtime version (supports string or {"major":0,"minor":2310})
	playerJSON := filepath.Join(env.PublishLibDir, "tdvplayer.json")
	if b, err := os.ReadFile(playerJSON); err == nil {
		var meta map[string]any
		if json.Unmarshal(b, &meta) == nil {
			switch v := meta["version"].(type) {
			case string:
				env.PlayerVersion = v
			case map[string]any:
				maj, _ := v["major"].(float64)
				min, _ := v["minor"].(float64)
				env.PlayerVersion = fmt.Sprintf("%d.%d", int(maj), int(min))
			}
		}
	}

	// Read META-INF/AIR/application.xml for exact 3DVista app version
	appXML := filepath.Join(dir, "META-INF", "AIR", "application.xml")
	if b, err := os.ReadFile(appXML); err == nil {
		txt := string(b)
		if v := extractXMLTag(txt, "versionNumber"); v != "" {
			env.AppVersion = v
		} else if v := extractXMLTag(txt, "versionLabel"); v != "" {
			env.AppVersion = v
		}
	}

	// User Local Store and .VirtualTour system dirs
	if appData := os.Getenv("APPDATA"); appData != "" {
		ls := filepath.Join(appData, "tdv.show", "Local Store")
		if dirExists(ls) {
			env.LocalStoreDir = ls
			sxml := filepath.Join(ls, "settings.xml")
			if fileExists(sxml) {
				env.SettingsXML = sxml
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		vc := filepath.Join(home, ".VirtualTour")
		if dirExists(vc) {
			env.UserConfigDir = vc
			pxml := filepath.Join(vc, "system", "projects.xml")
			if fileExists(pxml) {
				env.ProjectsXML = pxml
			}
		}
	}

	// Discover bundled native binaries
	candidates := map[string][]string{
		"three-d-tools":      {filepath.Join(dir, "bin", "win64", "three-d-tools.exe")},
		"tdvtools_v2":        {filepath.Join(dir, "bin", "win64", "TDVTools_v2.exe"), filepath.Join(dir, "bin", "win64", "tdvtools_v2.exe")},
		"tdvserver":          {filepath.Join(dir, "bin", "win64", "TDVServer.exe")},
		"ffmpeg":             {filepath.Join(dir, "bin", "win64", "ffmpeg", "ffmpeg.exe")},
		"ffprobe":            {filepath.Join(dir, "bin", "win64", "ffmpeg", "ffprobe.exe")},
		"magick":             {filepath.Join(dir, "bin", "win64", "im", "magick.exe")},
		"im_tdvtools":        {filepath.Join(dir, "bin", "win64", "im", "TDVTools.exe")},
		"gltfpack":           {filepath.Join(dir, "bin", "win64", "gltfpack", "gltfpack.exe")},
		"exiftool":           {filepath.Join(dir, "bin", "win64", "exiftool.exe")},
		"jpegtran":           {filepath.Join(dir, "bin", "win64", "mozjpeg", "jpegtran.exe")},
		"pngquant":           {filepath.Join(dir, "bin", "win64", "pngquant", "pngquant.exe")},
		"woff":               {filepath.Join(dir, "bin", "win64", "woff", "woff.exe")},
		"7z":                 {filepath.Join(dir, "bin", "win64", "7z", "7z.exe")},
		"colmap":             {filepath.Join(dir, "bin", "win64", "colmap", "bin", "colmap.exe")},
		"video360_metadata":  {filepath.Join(dir, "bin", "win", "Video360Metadata.exe")},
		"tour_viewer":        {filepath.Join(dir, "bin", "win64", "tourlauncher_win", "3DVista Tour Viewer.exe"), filepath.Join(dir, "bin", "tourlauncher_win", "3DVista Tour Viewer.exe")},
	}
	for name, paths := range candidates {
		for _, p := range paths {
			if fileExists(p) {
				env.Binaries[name] = p
				break
			}
		}
	}

	// List bundled skins
	if entries, err := os.ReadDir(env.SkinsDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".vts") {
				env.Skins = append(env.Skins, e.Name())
			}
		}
		sort.Strings(env.Skins)
		env.SkinCount = len(env.Skins)
	}

	return env
}

// Binary returns the absolute path for a bundled 3DVista native executable if installed.
func (e Environment) Binary(name string) (string, bool) {
	if p, ok := e.Binaries[name]; ok && p != "" {
		return p, true
	}
	if alt := strings.ReplaceAll(name, "_", "-"); alt != name {
		if p, ok := e.Binaries[alt]; ok && p != "" {
			return p, true
		}
	}
	if alt := strings.ReplaceAll(name, "-", "_"); alt != name {
		if p, ok := e.Binaries[alt]; ok && p != "" {
			return p, true
		}
	}
	return "", false
}

// ResolveSkinPath locates a .vts skin by absolute path or bundled skin name (with or without .vts).
func (e Environment) ResolveSkinPath(nameOrPath string) string {
	if fileExists(nameOrPath) {
		return nameOrPath
	}
	candidate := filepath.Join(e.SkinsDir, nameOrPath)
	if fileExists(candidate) {
		return candidate
	}
	if !strings.HasSuffix(strings.ToLower(nameOrPath), ".vts") {
		candidate = filepath.Join(e.SkinsDir, nameOrPath+".vts")
		if fileExists(candidate) {
			return candidate
		}
	}
	return nameOrPath
}

// FeatureCatalog returns the complete 3DVista Virtual Tour Pro 2026.0.3 feature matrix mapped to MCP tools.
func FeatureCatalog() []FeatureScreen {
	return []FeatureScreen{
		{
			ID:          "mytours",
			Name:        "My Tours & Project Manager",
			Description: "Create, inspect, clone, backup, register, and open .vtp projects and Local Store tours.",
			VTPClasses:  []string{"ShowProject", "PlayList", "Tag", "Locale", "SkinInfo"},
			MCPTools:    []string{"vtp_inspect", "vtp_create_from_footage", "vtp_register_project", "install_status", "app_open_project"},
			Capabilities: []string{
				"Read/write both modern player.definitions and preloadPlayer.definitions .vtp layouts",
				"Register projects directly into ~/.VirtualTour/system/projects.xml",
				"Discover user saved tours and Local Store working copies",
			},
		},
		{
			ID:          "panorama",
			Name:        "Panoramas, 360 Vision & Hotspots",
			Description: "Inspect 360 equirectangular footage visually, manage scenes, cameras, hotspots, overlays, caps, effects, and 3D transitions.",
			VTPClasses:  []string{"PanoramaEditable", "CubicPanoramaFrame", "PanoramaCamera", "PanoramaCameraLoopSequence", "PanoramaCameraPathSequence", "LittlePlanetAnimation", "HotspotPanoramaOverlayEditable", "HotspotPanoramaOverlayArea", "HotspotPanoramaOverlayAnimatedBitmapImage", "HotspotPanoramaOverlayBitmapImage", "HotspotPanoramaOverlayPolygonProjectedImage", "HotspotPanoramaOverlayTextImage", "PopupPanoramaOverlayEditable", "QuadVideoPanoramaOverlayEditable", "TripodCapPanoramaOverlayEditable", "CeilingCapPanoramaOverlayEditable", "LensFlarePanoramaOverlay", "DustPanoramaOverlay", "RainPanoramaOverlay", "SnowPanoramaOverlay"},
			MCPTools:    []string{"vision_inspect_360", "vision_overview_360", "vision_pixel_to_yaw_pitch", "vision_scan_footage", "vtp_add_panorama", "vtp_edit_panorama", "vtp_set_hotspot", "vtp_delete_hotspot", "vtp_add_effect", "vtp_set_tripod_cap", "audit_tour_consistency", "audit_autofix_tour"},
			Capabilities: []string{
				"Render rectilinear pinhole crops at any (yaw, pitch, fov) + 6-face annotated overview with existing hotspots",
				"Convert clicked/identified pixel coordinates back to exact 3DVista (yaw, pitch)",
				"Create/edit navigation links (with optional reciprocal return link), info/text, popup image/video/PDF/webframe, quad video, polygon hotspots",
				"Add tripod/ceiling caps, lens flares, dust/rain/snow, color filters, camera sequences, and 3D transitions",
				"Run 14-point consistency & connection graph audit + automated repair",
			},
		},
		{
			ID:          "video360",
			Name:        "360° Videos",
			Description: "Add and configure 360 equirectangular videos, rotational cameras, metadata injection, and frame extraction.",
			VTPClasses:  []string{"Video360Editable", "Video360Resource", "Video360Behaviour", "RotationalCamera", "VideoCue"},
			MCPTools:    []string{"vtp_add_video360", "media_probe", "media_ffmpeg", "media_video360_metadata"},
			Capabilities: []string{
				"Probe 360 video streams, extract frames for visual inspection, inject spherical metadata, add Video360 scenes to .vtp",
			},
		},
		{
			ID:          "model3D",
			Name:        "3D Models & Gaussian Splatting",
			Description: "Inspect, optimize, convert, tile, and embed glTF/GLB 3D models and Gaussian Splats (.ply/.splat).",
			VTPClasses:  []string{"Model3D", "Model3DResource", "TDTilesModel3DResource", "GoogleMaps3DTilesModel3DResource", "Model3DCamera", "Model3DAnimation", "Model3DPostprocessing", "TDV.GS.GaussianSplattingGroup"},
			MCPTools:    []string{"vtp_add_model3d", "model3d_analyze_glb", "model3d_three_d_tools", "model3d_gltfpack"},
			Capabilities: []string{
				"Analyze glTF/GLB meshes/materials/extensions/textures in pure Go",
				"Run three-d-tools.exe (info-gaussian, convert-gaussian, optimizer, split, tiler) and gltfpack.exe",
				"Embed Model3D and Gaussian Splat scenes into .vtp projects",
			},
		},
		{
			ID:          "floorplan",
			Name:        "Floor Plans & Maps",
			Description: "Add floorplan images, radar views, and panorama map location pins linked to scenes.",
			VTPClasses:  []string{"MapPlayer", "PanoramaMapLocationEditable", "HotspotMapOverlayEditable", "IconHotspotMapOverlay", "AreaHotspotMapOverlay"},
			MCPTools:    []string{"vtp_add_floorplan", "vtp_add_floorplan_pin", "library_search"},
			Capabilities: []string{
				"Add floorplan media and interactive radar pins linked to panoramas using built-in floorplan hotspot library",
			},
		},
		{
			ID:          "album",
			Name:        "Photo Albums & Galleries",
			Description: "Create photo albums and photo playlists with image optimization.",
			VTPClasses:  []string{"PhotoAlbumEditable", "PhotoEditable", "PhotoPlayList", "PhotoAlbumAudioEditable"},
			MCPTools:    []string{"vtp_add_photo_album", "media_optimize_image"},
			Capabilities: []string{
				"Create photo album galleries and optimize gallery images with jpegtran/pngquant/magick",
			},
		},
		{
			ID:          "video",
			Name:        "2D Videos & Embedded Quad Videos",
			Description: "Add standalone 2D videos, popup videos, and perspective-projected quad videos inside panoramas.",
			VTPClasses:  []string{"VideoEditable", "VideoResource", "VideoResourceLevel", "QuadVideoPanoramaOverlayEditable", "VideoPanoramaOverlayEditable"},
			MCPTools:    []string{"vtp_set_hotspot", "media_probe", "media_ffmpeg"},
			Capabilities: []string{
				"Transcode videos with bundled FFmpeg and embed as popup or 3D perspective quad overlays",
			},
		},
		{
			ID:          "audio",
			Name:        "Audio, Spatial Sound & Text-to-Speech",
			Description: "Add global background audio, panorama ambient audio, directional 3D audio, and configure TTS.",
			VTPClasses:  []string{"MediaAudio", "PanoramaAudio", "DirectionalPanoramaAudio", "AudioResource", "AudioBehaviour", "TextToSpeechConfig"},
			MCPTools:    []string{"vtp_add_audio", "vtp_configure_tour"},
			Capabilities: []string{
				"Attach ambient and directional 3D audio sources to panoramas and configure TTS speech settings",
			},
		},
		{
			ID:          "skin",
			Name:        "Skin Editor, Theme Engine & AI Custom Buttons",
			Description: "Extract tour visual themes, generate AI/custom buttons matching the room & theme, browse 872 library items & 51 skins, create/patch .vts and .vtp skins.",
			VTPClasses:  []string{"Player", "Container", "GridContainer", "ScrollableContainer", "ViewerAreaLabeled", "Button", "IconButton", "CloseButton", "DropDownButton", "Menu", "HTMLText", "Label", "Image", "ZoomImage", "WebFrame", "ThumbnailGrid", "ThumbnailList", "XRPanel", "XRWindow"},
			MCPTools:    []string{"theme_extract", "ai_generate_button", "vtp_set_skin_button", "vtp_apply_skin", "vts_read", "vts_create", "vts_patch", "vts_diff", "vts_validate", "library_search", "library_preview"},
			Capabilities: []string{
				"Extract colors, typography, radius, glass/opacity, and hotspot norms from any .vtp, .vts, or HTML5 export",
				"Use GPT/OpenAI, Gemini, Anthropic, any OpenAI-compatible model, or pure-Go renderer to generate custom room-aware themed buttons",
				"Browse/preview/instantiate all 872 LZMA library assets and 51 bundled .vts skins",
			},
		},
		{
			ID:          "gsv",
			Name:        "Google Street View & SfM Alignment",
			Description: "Configure GPS/pose metadata, GSV publishing flags, and COLMAP/tdvtools SfM panorama alignment.",
			VTPClasses:  []string{"GPSData", "PanoramaPose", "AdjacentPanorama"},
			MCPTools:    []string{"vtp_edit_panorama", "vtp_configure_tour", "tools_sfm_erect"},
			Capabilities: []string{
				"Read/write GPS coordinates & yaw/pitch/roll poses and run tdvtools_v2.exe sfm-erect for panorama alignment",
			},
		},
		{
			ID:          "publish",
			Name:        "Publish, HTML5 Exports, Live Bridge, CDP & Native App Control",
			Description: "Configure Web/Autoexecutable/Kiosk/SCORM/VR/TDVCloud publish targets, inspect/patch HTML5 exports, preview via HTTP/WS/CDP, and control 3DVista desktop app via native Win32 APIs.",
			VTPClasses:  []string{"ShowProject", "StandardImageEncoderConfig", "TDVHostingCredentials", "QuizCountToScoreBehaviour", "QuizFinishBehaviour"},
			MCPTools:    []string{"vtp_configure_tour", "export_analyze", "export_patch_recipe", "export_inject_tdvh", "export_webframe_widget", "preview_serve", "bridge_start", "bridge_eval", "cdp_inspect", "tools_pack_exe", "app_status", "app_launch", "app_screenshot", "app_input"},
			Capabilities: []string{
				"Analyze & patch published HTML5 exports with repeatable recipes and offline audits",
				"Serve tours locally with CORS/COEP/COOP headers and control live tours via WebSocket window.TDVH bridge or Chrome DevTools Protocol",
				"Control 3DVista Virtual Tour.exe natively with Win32 PrintWindow screenshots & SendInput automation",
			},
		},
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func extractXMLTag(xmlText, tag string) string {
	open := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	i := strings.Index(xmlText, open)
	if i < 0 {
		return ""
	}
	i += len(open)
	j := strings.Index(xmlText[i:], closeTag)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(xmlText[i : i+j])
}
