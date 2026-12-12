package vtp

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// AddPanoramaParams configures adding a new PanoramaEditable scene to a .vtp project.
type AddPanoramaParams struct {
	Label        string   `json:"label"`
	SourcePath   string   `json:"source_path"`
	AbsSource    string   `json:"-"`
	Width        int      `json:"width,omitempty"`
	Height       int      `json:"height,omitempty"`
	InitialYaw   float64  `json:"initial_yaw"`
	InitialPitch float64  `json:"initial_pitch"`
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
	Altitude     *float64 `json:"altitude,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Language     string   `json:"language,omitempty"`
}

// AddPanorama creates a PanoramaEditable, its PanoramaCamera, PanoramaCameraLoopSequence,
// tags, locale label, and appends it to ShowProject.medias.
func (p *Project) AddPanorama(params AddPanoramaParams) (string, error) {
	if params.SourcePath == "" {
		return "", fmt.Errorf("source_path is required")
	}
	if params.Language == "" {
		params.Language = "en"
	}

	w, h := params.Width, params.Height
	probePath := params.AbsSource
	if probePath == "" {
		probePath, _ = p.ResolveMediaSourcePath(params.SourcePath)
	}
	if (w <= 0 || h <= 0) && probePath != "" {
		if pw, ph, ok := probeImageDims(probePath); ok {
			w, h = pw, ph
		}
	}
	if w <= 0 {
		w = 8192
	}
	if h <= 0 {
		h = 4096
	}

	panoID := NewID("panorama")
	camID := panoID + "_camera"
	seqID := NewID("sequence")

	// Upsert tags
	var tagRefs []any
	for _, tName := range params.Tags {
		tName = strings.TrimSpace(tName)
		if tName == "" {
			continue
		}
		tagRefs = append(tagRefs, WithThis(p.EnsureTag(tName)))
	}

	panoDef := map[string]any{
		"class":           "PanoramaEditable",
		"id":              panoID,
		"sourceType":      "erect",
		"paths":           []any{filepath.ToSlash(params.SourcePath)},
		"width":           w,
		"height":          h,
		"exportWidth":     w,
		"exportHeight":    h,
		"hfov":            360,
		"vfov":            180,
		"hfovMax":         130,
		"pitch":           0,
		"quality":         95,
		"stopGlobalMusic": false,
		"hasChanges":      true,
		"publishedForVR":  []any{},
		"camera":          WithThis(camID),
		"thumbnailUrl":    fmt.Sprintf("media/%s_t.jpg", panoID),
		"pose": map[string]any{
			"class": "PanoramaPose",
			"yaw":   0,
			"pitch": 0,
			"roll":  0,
		},
		"frames": []any{
			map[string]any{
				"class":        "CubicPanoramaFrame",
				"thumbnailUrl": fmt.Sprintf("media/%s_t.jpg", panoID),
			},
		},
		"overlays": []any{},
		"tags":     tagRefs,
	}
	if params.Latitude != nil && params.Longitude != nil {
		alt := 0.0
		if params.Altitude != nil {
			alt = *params.Altitude
		}
		panoDef["gpsData"] = map[string]any{
			"class":     "GPSData",
			"latitude":  *params.Latitude,
			"longitude": *params.Longitude,
			"altitude":  alt,
		}
	}

	camDef := map[string]any{
		"class":                           "PanoramaCamera",
		"id":                              camID,
		"enterPointingToHorizon":          true,
		"keepInitialPositionOnTranslation": false,
		"manualRotationSpeed":             1800,
		"manualZoomSpeed":                 1,
		"automaticRotationSpeed":          10,
		"automaticZoomSpeed":              10,
		"initialSequence":                 WithThis(seqID),
		"initialPosition": map[string]any{
			"class": "PanoramaCameraPosition",
			"yaw":   params.InitialYaw,
			"pitch": params.InitialPitch,
		},
	}

	seqDef := map[string]any{
		"class": "PanoramaCameraLoopSequence",
		"id":    seqID,
	}

	p.UpsertDef(panoDef)
	p.UpsertDef(camDef)
	p.UpsertDef(seqDef)

	medias, _ := p.Root["medias"].([]any)
	medias = append(medias, WithThis(panoID))
	p.Root["medias"] = medias

	lbl := strings.TrimSpace(params.Label)
	if lbl == "" {
		lbl = strings.TrimSuffix(filepath.Base(params.SourcePath), filepath.Ext(params.SourcePath))
	}
	p.SetLocaleText(panoID+".label", lbl, params.Language)
	return panoID, nil
}

// EditPanoramaParams configures updating an existing panorama's metadata, camera, GPS, or color filter.
type EditPanoramaParams struct {
	SceneSelector string   `json:"scene"`
	Label         string   `json:"label,omitempty"`
	InitialYaw    *float64 `json:"initial_yaw,omitempty"`
	InitialPitch  *float64 `json:"initial_pitch,omitempty"`
	Latitude      *float64 `json:"latitude,omitempty"`
	Longitude     *float64 `json:"longitude,omitempty"`
	Altitude      *float64 `json:"altitude,omitempty"`
	Brightness    *float64 `json:"brightness,omitempty"`
	Contrast      *float64 `json:"contrast,omitempty"`
	Saturation    *float64 `json:"saturation,omitempty"`
	Gamma         *float64 `json:"gamma,omitempty"`
	Language      string   `json:"language,omitempty"`
}

// EditPanorama updates an existing panorama's label, camera initial view, GPS, and image filter.
func (p *Project) EditPanorama(params EditPanoramaParams) (string, error) {
	scene, err := p.FindScene(params.SceneSelector)
	if err != nil {
		return "", err
	}
	id := StringVal(scene, "id")
	lang := params.Language
	if lang == "" {
		lang = "en"
	}

	if params.Label != "" {
		p.SetLocaleText(id+".label", params.Label, lang)
	}
	if params.InitialYaw != nil || params.InitialPitch != nil {
		camRef := StringVal(scene, "camera")
		cam := p.DefByRef(camRef)
		if cam == nil {
			camID := id + "_camera"
			cam = map[string]any{
				"class": "PanoramaCamera",
				"id":    camID,
			}
			scene["camera"] = WithThis(camID)
			p.UpsertDef(cam)
		}
		initPos, ok := cam["initialPosition"].(map[string]any)
		if !ok {
			initPos = map[string]any{"class": "PanoramaCameraPosition"}
			cam["initialPosition"] = initPos
		}
		if params.InitialYaw != nil {
			initPos["yaw"] = *params.InitialYaw
		}
		if params.InitialPitch != nil {
			initPos["pitch"] = *params.InitialPitch
		}
	}
	if params.Latitude != nil && params.Longitude != nil {
		alt := 0.0
		if params.Altitude != nil {
			alt = *params.Altitude
		}
		scene["gpsData"] = map[string]any{
			"class":     "GPSData",
			"latitude":  *params.Latitude,
			"longitude": *params.Longitude,
			"altitude":  alt,
		}
	}
	if params.Brightness != nil || params.Contrast != nil || params.Saturation != nil || params.Gamma != nil {
		frames, _ := scene["frames"].([]any)
		if len(frames) == 0 {
			frames = []any{map[string]any{"class": "CubicPanoramaFrame"}}
			scene["frames"] = frames
		}
		if f0, ok := frames[0].(map[string]any); ok {
			flt, ok := f0["filter"].(map[string]any)
			if !ok {
				flt = map[string]any{
					"class":           "ImageFilters",
					"brightness":      1.0,
					"contrast":        1.0,
					"saturation":      1.0,
					"gamma":           1.0,
					"hue":             0.0,
					"redMultiplier":   1.0,
					"greenMultiplier": 1.0,
					"blueMultiplier":  1.0,
				}
				f0["filter"] = flt
			}
			if params.Brightness != nil {
				flt["brightness"] = *params.Brightness
			}
			if params.Contrast != nil {
				flt["contrast"] = *params.Contrast
			}
			if params.Saturation != nil {
				flt["saturation"] = *params.Saturation
			}
			if params.Gamma != nil {
				flt["gamma"] = *params.Gamma
			}
		}
	}
	scene["hasChanges"] = true
	return id, nil
}

// SetHotspotParams defines creating or updating a panorama hotspot (navigation, text, popup, quad video, polygon, audio, JS, etc.).
type SetHotspotParams struct {
	SceneSelector     string     `json:"scene"`
	HotspotID         string     `json:"hotspot_id,omitempty"` // If set and exists, updates in place
	ActionType        string     `json:"action_type"`          // openPanorama, text, popupImage, popupVideo, popupPDF, popupWebFrame, quadVideo, openURL, showHide, executeJS, audio, openModel3D, openFloorPlan, quiz
	TargetScene       string     `json:"target_scene,omitempty"`
	TargetComponent   string     `json:"target_component,omitempty"`
	URL               string     `json:"url,omitempty"`
	MediaPath         string     `json:"media_path,omitempty"`
	JSCode            string     `json:"js_code,omitempty"`
	Yaw               float64    `json:"yaw"`
	Pitch             float64    `json:"pitch"`
	HFOV              float64    `json:"hfov,omitempty"`
	VFOV              float64    `json:"vfov,omitempty"`
	Roll              float64    `json:"roll,omitempty"`
	RotationX         float64    `json:"rotation_x,omitempty"`
	RotationY         float64    `json:"rotation_y,omitempty"`
	Opacity           float64    `json:"opacity,omitempty"`
	Label             string     `json:"label,omitempty"`
	Tooltip           string     `json:"tooltip,omitempty"`
	Text              string     `json:"text,omitempty"`
	FontFamily        string     `json:"font_family,omitempty"`
	FontColor         *int       `json:"font_color,omitempty"`
	BackgroundColor   *int       `json:"background_color,omitempty"`
	FontSize          float64    `json:"font_size,omitempty"`
	PolygonPoints     [][2]float64 `json:"polygon_points,omitempty"` // Optional [[yaw,pitch], ...] for polygon hotspots
	IconPNGPath       string     `json:"icon_png_path,omitempty"`
	IconPNGBytes      []byte     `json:"-"`
	EmbeddedAssetName string     `json:"-"`
	LibraryData       map[string]string `json:"library_data,omitempty"`
	StartViewYaw      *float64   `json:"start_view_yaw,omitempty"`
	StartViewPitch    *float64   `json:"start_view_pitch,omitempty"`
	Reciprocal        bool       `json:"reciprocal,omitempty"`
	ReturnYaw         *float64   `json:"return_yaw,omitempty"`
	ReturnPitch       *float64   `json:"return_pitch,omitempty"`
	Language          string     `json:"language,omitempty"`
}

// SetHotspotResult describes the created/updated hotspot (and optional reciprocal return hotspot).
type SetHotspotResult struct {
	SceneID             string `json:"scene_id"`
	HotspotID           string `json:"hotspot_id"`
	AreaID              string `json:"area_id"`
	TargetSceneID       string `json:"target_scene_id,omitempty"`
	ReciprocalHotspotID string `json:"reciprocal_hotspot_id,omitempty"`
	AssetPath           string `json:"asset_path,omitempty"`
}

// SetHotspot creates or updates a panorama hotspot with full 3DVista 2025/2026 structure
// (HotspotPanoramaOverlayEditable + HotspotPanoramaOverlayArea + Behaviour + Visual item).
func (p *Project) SetHotspot(params SetHotspotParams) (SetHotspotResult, error) {
	scene, err := p.FindScene(params.SceneSelector)
	if err != nil {
		return SetHotspotResult{}, err
	}
	sceneID := StringVal(scene, "id")
	lang := params.Language
	if lang == "" {
		lang = "en"
	}
	if params.ActionType == "" {
		if params.TargetScene != "" {
			params.ActionType = "openPanorama"
		} else if params.Text != "" {
			params.ActionType = "text"
		} else if params.URL != "" {
			params.ActionType = "openURL"
		} else {
			params.ActionType = "text"
		}
	}
	if params.HFOV <= 0 {
		params.HFOV = 12
	}
	if params.Opacity <= 0 || params.Opacity > 1 {
		params.Opacity = 0.95
	}

	// Handle embedded PNG asset (from bytes, file path, or already-embedded asset name)
	assetFile := params.EmbeddedAssetName
	if len(params.IconPNGBytes) > 0 {
		if assetFile == "" {
			assetFile = NewID("Hotspot") + ".png"
		}
		p.Assets["hotspots/"+assetFile] = params.IconPNGBytes
	} else if params.IconPNGPath != "" {
		raw, err := os.ReadFile(params.IconPNGPath)
		if err != nil {
			return SetHotspotResult{}, fmt.Errorf("read icon_png_path %s: %w", params.IconPNGPath, err)
		}
		assetFile = filepath.Base(params.IconPNGPath)
		if !strings.HasPrefix(strings.ToLower(assetFile), "hotspot_") {
			assetFile = NewID("Hotspot") + filepath.Ext(assetFile)
		}
		p.Assets["hotspots/"+assetFile] = raw
	}

	// Special case: QuadVideoPanoramaOverlayEditable (3D perspective video embedded inside panorama)
	if params.ActionType == "quadVideo" {
		ovID := params.HotspotID
		if ovID == "" {
			ovID = NewID("overlay")
		}
		vidID := NewID("video")
		vResID := NewID("vidres")
		vLvlID := NewID("videolevel")
		p.UpsertDef(map[string]any{
			"class": "VideoResourceLevel",
			"id":    vLvlID,
		})
		p.UpsertDef(map[string]any{
			"class":  "VideoResource",
			"id":     vResID,
			"levels": []any{WithThis(vLvlID)},
		})
		p.UpsertDef(map[string]any{
			"class":    "VideoEditable",
			"id":       vidID,
			"video":    WithThis(vResID),
			"autoplay": true,
			"loop":     true,
		})
		if params.MediaPath != "" {
			p.SetLocaleText(vidID+".path", params.MediaPath, lang)
		}
		if params.Label != "" {
			p.SetLocaleText(vidID+".label", params.Label, lang)
		}
		ovDef := map[string]any{
			"class":      "QuadVideoPanoramaOverlayEditable",
			"id":         ovID,
			"video":      WithThis(vidID),
			"yaw":        params.Yaw,
			"pitch":      params.Pitch,
			"hfov":       params.HFOV,
			"vfov":       math.Max(params.VFOV, params.HFOV*0.5625),
			"roll":       params.Roll,
			"rotationX":  params.RotationX,
			"rotationY":  params.RotationY,
			"opacity":    params.Opacity,
			"hasChanges": true,
		}
		p.UpsertDef(ovDef)
		p.attachOverlayToScene(scene, ovID)
		return SetHotspotResult{SceneID: sceneID, HotspotID: ovID}, nil
	}

	// Resolve target scene if needed
	var targetID string
	var targetIdx int = -1
	if params.TargetScene != "" {
		tgt, err := p.FindScene(params.TargetScene)
		if err != nil {
			return SetHotspotResult{}, fmt.Errorf("target_scene: %w", err)
		}
		targetID = StringVal(tgt, "id")
		targetIdx = p.MediaIndex(targetID)
	}

	// Build behaviour object
	var behaviours []any
	switch params.ActionType {
	case "openPanorama":
		if targetID == "" {
			return SetHotspotResult{}, fmt.Errorf("openPanorama hotspot requires target_scene")
		}
		spv := map[string]any{"class": "StartPointView", "type": "smartPoint"}
		if params.StartViewYaw != nil || params.StartViewPitch != nil {
			sy := 0.0
			sp := 0.0
			if params.StartViewYaw != nil {
				sy = *params.StartViewYaw
			}
			if params.StartViewPitch != nil {
				sp = *params.StartViewPitch
			}
			spv = map[string]any{
				"class": "StartPointView",
				"type":  "custom",
				"data":  map[string]any{"yaw": sy, "pitch": sp},
			}
		}
		var sentences []any
		if targetIdx >= 0 {
			sentences = []any{fmt.Sprintf("this.setPlayListSelectedIndex(this.mainPlayList, %d)", targetIdx)}
		}
		behaviours = append(behaviours, map[string]any{
			"class":          "PanoramaBehaviour",
			"event":          "click",
			"action":         "openPanorama",
			"where":          "inViewer",
			"inComponent":    "this.MainViewer",
			"playList":       "this.mainPlayList",
			"media":          WithThis(targetID),
			"startPointView": spv,
			"sentences":      sentences,
		})
	case "popupImage":
		behaviours = append(behaviours, map[string]any{
			"class":  "PopupImageBehaviour",
			"event":  "click",
			"action": "openPopupImage",
			"path":   params.MediaPath,
		})
	case "popupVideo":
		behaviours = append(behaviours, map[string]any{
			"class":  "PopupPanoramaVideoOverlayBehaviour",
			"event":  "click",
			"action": "openPopupPanoramaVideoOverlay",
			"path":   params.MediaPath,
		})
	case "popupPDF":
		behaviours = append(behaviours, map[string]any{
			"class":  "PopupPDFBehaviour",
			"event":  "click",
			"action": "openPopupPDF",
			"path":   params.MediaPath,
			"url":    params.URL,
		})
	case "popupWebFrame":
		behaviours = append(behaviours, map[string]any{
			"class":  "PopupWebFrameBehaviour",
			"event":  "click",
			"action": "openPopupWebFrame",
			"url":    params.URL,
		})
	case "openURL":
		behaviours = append(behaviours, map[string]any{
			"class":  "LinkBehaviour",
			"event":  "click",
			"action": "openURL",
			"url":    params.URL,
			"target": "_blank",
		})
	case "showHide":
		behaviours = append(behaviours, map[string]any{
			"class":     "ShowHideBehaviour",
			"event":     "click",
			"action":    "toggle",
			"component": WithThis(params.TargetComponent),
		})
	case "executeJS":
		behaviours = append(behaviours, map[string]any{
			"class":  "ExecuteJavascriptBehaviour",
			"event":  "click",
			"action": "executeJavascript",
			"script": params.JSCode,
		})
	case "audio":
		behaviours = append(behaviours, map[string]any{
			"class":  "AudioBehaviour",
			"event":  "click",
			"action": "audio",
			"path":   params.MediaPath,
		})
	case "openModel3D":
		behaviours = append(behaviours, map[string]any{
			"class":       "Model3DBehaviour",
			"event":       "click",
			"action":      "openModel3D",
			"inComponent": "this.MainViewer",
			"media":       WithThis(targetID),
		})
	case "openFloorPlan":
		behaviours = append(behaviours, map[string]any{
			"class":       "MapLocationBehaviour",
			"event":       "click",
			"action":      "openMap",
			"inComponent": "this.MainViewer",
			"media":       WithThis(targetID),
		})
	case "quiz":
		behaviours = append(behaviours, map[string]any{
			"class":  "QuestionBehaviour",
			"event":  "click",
			"action": "openQuizQuestion",
			"title":  params.Label,
			"text":   params.Text,
		})
	}

	// Create or update overlay + area
	ovID := params.HotspotID
	if ovID == "" {
		ovID = NewID("overlay")
	}
	areaID := NewID("HotspotPanoramaOverlayArea")
	if existing := p.DefByRef(ovID); existing != nil {
		if areas, ok := existing["areas"].([]any); ok && len(areas) > 0 {
			if s, ok := areas[0].(string); ok {
				areaID = StripThis(s)
			}
		}
	}

	areaDef := map[string]any{
		"class":                        "HotspotPanoramaOverlayArea",
		"id":                           areaID,
		"mapColor":                     "any",
		"displayTooltipInTouchScreens": true,
		"behaviours":                   behaviours,
	}
	if params.Tooltip != "" {
		p.SetLocaleText(areaID+".toolTip", params.Tooltip, lang)
	}
	p.UpsertDef(areaDef)

	// Build visual items (Polygon / Text / Bitmap icon)
	var visualItems []any
	if len(params.PolygonPoints) >= 3 {
		pts := make([]any, 0, len(params.PolygonPoints))
		for _, pt := range params.PolygonPoints {
			pts = append(pts, map[string]any{
				"class": "PanoramaPoint",
				"yaw":   pt[0],
				"pitch": pt[1],
			})
		}
		polyColor := 0x2563EB
		if params.BackgroundColor != nil {
			polyColor = *params.BackgroundColor
		}
		visualItems = append(visualItems, map[string]any{
			"class":           "HotspotPanoramaOverlayPolygonProjectedImage",
			"id":              NewID("HotspotPoly"),
			"label":           firstNonEmpty(params.Label, "Polygon Hotspot"),
			"points":          pts,
			"backgroundColor": polyColor,
			"opacity":         params.Opacity,
			"borderSize":      2,
			"borderColor":     0xFFFFFF,
		})
	} else if assetFile != "" {
		imgItem := map[string]any{
			"class":           "HotspotPanoramaOverlayBitmapImage",
			"id":              NewID("HotspotImg"),
			"label":           firstNonEmpty(params.Label, "Hotspot"),
			"yaw":             params.Yaw,
			"pitch":           params.Pitch,
			"hfov":            params.HFOV,
			"roll":            params.Roll,
			"rotationX":       params.RotationX,
			"rotationY":       params.RotationY,
			"opacity":         params.Opacity,
			"path":            assetFile,
			"horizontalAlign": "center",
			"verticalAlign":   "middle",
			"scaleMode":       "fit_inside",
		}
		if len(params.LibraryData) > 0 {
			imgItem["libraryData"] = params.LibraryData
		}
		visualItems = append(visualItems, imgItem)
	}

	if params.Text != "" || len(visualItems) == 0 {
		txtID := NewID("HotspotPanoramaOverlayTextImage")
		fontColor := 0xFFFFFF
		if params.FontColor != nil {
			fontColor = *params.FontColor
		}
		bgColor := 0x111827
		if params.BackgroundColor != nil {
			bgColor = *params.BackgroundColor
		}
		fontFamily := firstNonEmpty(params.FontFamily, "Montserrat")
		fontSize := params.FontSize
		if fontSize <= 0 {
			fontSize = 20
		}
		txtPitch := params.Pitch
		if len(visualItems) > 0 {
			txtPitch = params.Pitch - (params.HFOV * 0.45)
		}
		txtItem := map[string]any{
			"class":              "HotspotPanoramaOverlayTextImage",
			"id":                 txtID,
			"label":              firstNonEmpty(params.Label, params.Text, "Label"),
			"yaw":                params.Yaw,
			"pitch":              txtPitch,
			"hfov":               math.Max(params.HFOV, 14),
			"vfov":               5.5,
			"distance":           50,
			"fontFamily":         fontFamily,
			"fontSize":           fontSize,
			"fontColor":          fontColor,
			"backgroundColor":    bgColor,
			"transparencyActive": true,
			"borderRadius":       8,
			"borderSize":         0,
			"horizontalAlign":    "center",
			"verticalAlign":      "middle",
			"bold":               true,
		}
		p.UpsertDef(txtItem)
		p.SetLocaleText(txtID+".text", firstNonEmpty(params.Text, params.Label, "Point"), lang)
		visualItems = append(visualItems, txtItem)
	}

	ovDef := map[string]any{
		"class":                     "HotspotPanoramaOverlayEditable",
		"id":                        ovID,
		"items":                     visualItems,
		"areas":                     []any{WithThis(areaID)},
		"useHandCursor":             true,
		"enabledInStandard":         true,
		"enabledInCardboard":        true,
		"enabledInSurfaceSelection": true,
		"excludeClickGoMode":        false,
		"projected":                 false,
		"rollOverDisplay":           false,
		"required":                  false,
		"locked":                    false,
		"hasChanges":                true,
	}
	p.UpsertDef(ovDef)
	p.attachOverlayToScene(scene, ovID)

	res := SetHotspotResult{
		SceneID:       sceneID,
		HotspotID:     ovID,
		AreaID:        areaID,
		TargetSceneID: targetID,
		AssetPath:     assetFile,
	}

	// Optional reciprocal return hotspot in the target scene pointing back to source scene!
	if params.Reciprocal && params.ActionType == "openPanorama" && targetID != "" && targetID != sceneID {
		retYaw := NormalizeYaw(params.Yaw + 180)
		if params.ReturnYaw != nil {
			retYaw = *params.ReturnYaw
		}
		retPitch := params.Pitch
		if params.ReturnPitch != nil {
			retPitch = *params.ReturnPitch
		}
		srcLabel := p.GetLocaleText(sceneID+".label", lang)
		retRes, err := p.SetHotspot(SetHotspotParams{
			SceneSelector:     targetID,
			ActionType:        "openPanorama",
			TargetScene:       sceneID,
			Yaw:               retYaw,
			Pitch:             retPitch,
			HFOV:              params.HFOV,
			Opacity:           params.Opacity,
			Label:             "Back to " + firstNonEmpty(srcLabel, sceneID),
			Tooltip:           firstNonEmpty(srcLabel, sceneID),
			EmbeddedAssetName: assetFile,
			LibraryData:       params.LibraryData,
			Reciprocal:        false,
			Language:          lang,
		})
		if err == nil {
			res.ReciprocalHotspotID = retRes.HotspotID
		}
	}

	return res, nil
}

// DeleteHotspot removes a hotspot overlay (and its areas) from a scene and from the definitions pool.
func (p *Project) DeleteHotspot(sceneSelector, hotspotID string) error {
	scene, err := p.FindScene(sceneSelector)
	if err != nil {
		return err
	}
	target := StripThis(hotspotID)
	overlays, _ := scene["overlays"].([]any)
	filtered := make([]any, 0, len(overlays))
	found := false
	for _, item := range overlays {
		if s, ok := item.(string); ok && StripThis(s) == target {
			found = true
			continue
		}
		filtered = append(filtered, item)
	}
	scene["overlays"] = filtered

	if ov := p.DefByRef(target); ov != nil {
		if areas, ok := ov["areas"].([]any); ok {
			for _, a := range areas {
				if s, ok := a.(string); ok {
					p.RemoveDef(s)
				}
			}
		}
		p.RemoveDef(target)
		found = true
	}
	if !found {
		return fmt.Errorf("hotspot %q not found in scene %q", hotspotID, sceneSelector)
	}
	return nil
}

// SetTripodCap attaches or updates a TripodCapPanoramaOverlayEditable on a panorama.
func (p *Project) SetTripodCap(sceneSelector, capPNGPath string, hfov, angle float64) error {
	scene, err := p.FindScene(sceneSelector)
	if err != nil {
		return err
	}
	if hfov <= 0 {
		hfov = 32
	}
	capID := NewID("tripodcap")
	storedPath := capPNGPath
	if raw, err := os.ReadFile(capPNGPath); err == nil {
		fname := filepath.Base(capPNGPath)
		p.Assets["caps/"+fname] = raw
		storedPath = fname
	}
	capDef := map[string]any{
		"class":         "TripodCapPanoramaOverlayEditable",
		"id":            capID,
		"path":          storedPath,
		"hfov":          hfov,
		"angle":         angle,
		"distance":      50,
		"rotate":        false,
		"inertia":       false,
		"locked":        false,
		"useHandCursor": false,
		"hasChanges":    true,
	}
	p.UpsertDef(capDef)
	p.attachOverlayToScene(scene, capID)
	return nil
}

// AddEffect attaches a visual effect overlay (lensFlare, dust, rain, snow) to a panorama.
func (p *Project) AddEffect(sceneSelector, effectType string, yaw, pitch, intensity float64) (string, error) {
	scene, err := p.FindScene(sceneSelector)
	if err != nil {
		return "", err
	}
	if intensity <= 0 {
		intensity = 0.7
	}
	var cls string
	switch strings.ToLower(strings.TrimSpace(effectType)) {
	case "lensflare", "lens_flare", "flare":
		cls = "LensFlarePanoramaOverlay"
	case "dust":
		cls = "DustPanoramaOverlay"
	case "rain":
		cls = "RainPanoramaOverlay"
	case "snow":
		cls = "SnowPanoramaOverlay"
	default:
		return "", fmt.Errorf("unsupported effect_type %q (use lensFlare, dust, rain, snow)", effectType)
	}
	id := NewID("effect")
	def := map[string]any{
		"class":     cls,
		"id":        id,
		"yaw":       yaw,
		"pitch":     pitch,
		"intensity": intensity,
	}
	p.UpsertDef(def)
	p.attachOverlayToScene(scene, id)
	return id, nil
}

// AddAudio attaches either ambient (PanoramaAudio) or 3D spatial (DirectionalPanoramaAudio) audio to a panorama.
func (p *Project) AddAudio(sceneSelector, audioPath, label string, directional bool, yaw, pitch, maxAngle float64, autoplay, loop bool) (string, error) {
	scene, err := p.FindScene(sceneSelector)
	if err != nil {
		return "", err
	}
	resID := NewID("audiores")
	audID := NewID("audio")
	p.UpsertDef(map[string]any{
		"class": "AudioResource",
		"id":    resID,
		"path":  audioPath,
	})
	cls := "PanoramaAudio"
	if directional {
		cls = "DirectionalPanoramaAudio"
	}
	if maxAngle <= 0 {
		maxAngle = 140
	}
	audDef := map[string]any{
		"class":        cls,
		"id":           audID,
		"label":        firstNonEmpty(label, filepath.Base(audioPath)),
		"audio":        WithThis(resID),
		"quality":      256,
		"autoplay":     autoplay,
		"loop":         loop,
		"hasChanges":   true,
	}
	if directional {
		audDef["yaw"] = yaw
		audDef["pitch"] = pitch
		audDef["maximumAngle"] = maxAngle
	}
	p.UpsertDef(audDef)
	audios, _ := scene["audios"].([]any)
	audios = append(audios, WithThis(audID))
	scene["audios"] = audios
	return audID, nil
}

// SkinButtonParams configures adding or updating a skin UI button/component directly inside a .vtp project.
type SkinButtonParams struct {
	ID              string  `json:"id,omitempty"`
	Name            string  `json:"name"`
	Class           string  `json:"class,omitempty"` // IconButton, Button, CloseButton, HTMLText, Container, WebFrame
	Device          string  `json:"device,omitempty"` // general or mobile
	HorizontalAlign string  `json:"horizontal_align,omitempty"`
	VerticalAlign   string  `json:"vertical_align,omitempty"`
	Left            *float64 `json:"left,omitempty"`
	Right           *float64 `json:"right,omitempty"`
	Top             *float64 `json:"top,omitempty"`
	Bottom          *float64 `json:"bottom,omitempty"`
	Width           float64 `json:"width,omitempty"`
	Height          float64 `json:"height,omitempty"`
	BorderRadius    float64 `json:"border_radius,omitempty"`
	BackgroundColor *int    `json:"background_color,omitempty"`
	Opacity         float64 `json:"opacity,omitempty"`
	Tooltip         string  `json:"tooltip,omitempty"`
	HTMLContent     string  `json:"html_content,omitempty"`
	WebFrameURL     string  `json:"webframe_url,omitempty"`
	IconPNGPath     string  `json:"icon_png_path,omitempty"`
	IconPNGBytes    []byte  `json:"-"`
	ActionType      string  `json:"action_type,omitempty"` // openPanorama, showHide, executeJS, openURL, mediaControl, previousMedia, nextMedia
	TargetScene     string  `json:"target_scene,omitempty"`
	TargetComponent string  `json:"target_component,omitempty"`
	URL             string  `json:"url,omitempty"`
	JSCode          string  `json:"js_code,omitempty"`
	MediaControl    string  `json:"media_control,omitempty"`
	Language        string  `json:"language,omitempty"`
}

// SetSkinButton creates or updates a skin component in .vtp player.definitions and mounts it in device2Children.
func (p *Project) SetSkinButton(params SkinButtonParams) (string, error) {
	cls := firstNonEmpty(params.Class, "IconButton")
	dev := firstNonEmpty(params.Device, "general")
	lang := firstNonEmpty(params.Language, "en")
	id := params.ID
	if id == "" {
		id = NewID(cls)
	}
	if params.Width <= 0 {
		params.Width = 52
	}
	if params.Height <= 0 {
		params.Height = 52
	}
	if params.Opacity <= 0 {
		params.Opacity = 1
	}

	assetRel := ""
	if len(params.IconPNGBytes) > 0 {
		fname := id + ".png"
		p.Assets["skin/"+fname] = params.IconPNGBytes
		assetRel = "skin/" + fname
	} else if params.IconPNGPath != "" {
		raw, err := os.ReadFile(params.IconPNGPath)
		if err != nil {
			return "", fmt.Errorf("read icon_png_path: %w", err)
		}
		fname := id + filepath.Ext(params.IconPNGPath)
		p.Assets["skin/"+fname] = raw
		assetRel = "skin/" + fname
	}

	var behaviours []any
	switch params.ActionType {
	case "openPanorama":
		if tgt, err := p.FindScene(params.TargetScene); err == nil {
			tid := StringVal(tgt, "id")
			tidx := p.MediaIndex(tid)
			var sents []any
			if tidx >= 0 {
				sents = []any{fmt.Sprintf("this.setPlayListSelectedIndex(this.mainPlayList, %d)", tidx)}
			}
			behaviours = append(behaviours, map[string]any{
				"class":       "PanoramaBehaviour",
				"event":       "click",
				"action":      "openPanorama",
				"where":       "inViewer",
				"inComponent": "this.MainViewer",
				"playList":    "this.mainPlayList",
				"media":       WithThis(tid),
				"sentences":   sents,
			})
		}
	case "showHide":
		behaviours = append(behaviours, map[string]any{
			"class":     "ShowHideBehaviour",
			"event":     "click",
			"action":    "toggle",
			"component": WithThis(params.TargetComponent),
		})
	case "executeJS":
		behaviours = append(behaviours, map[string]any{
			"class":  "ExecuteJavascriptBehaviour",
			"event":  "click",
			"action": "executeJavascript",
			"script": params.JSCode,
		})
	case "openURL":
		behaviours = append(behaviours, map[string]any{
			"class":  "LinkBehaviour",
			"event":  "click",
			"action": "openURL",
			"url":    params.URL,
			"target": "_blank",
		})
	case "mediaControl":
		behaviours = append(behaviours, map[string]any{
			"class":   "MediaControlBehaviour",
			"event":   "click",
			"action":  "mediaControl",
			"control": firstNonEmpty(params.MediaControl, "fullscreen"),
		})
	case "previousMedia":
		behaviours = append(behaviours, map[string]any{
			"class":    "PreviousPlayListBehaviour",
			"event":    "click",
			"action":   "previousMedia",
			"playList": "this.mainPlayList",
		})
	case "nextMedia":
		behaviours = append(behaviours, map[string]any{
			"class":    "NextPlayListBehaviour",
			"event":    "click",
			"action":   "nextMedia",
			"playList": "this.mainPlayList",
		})
	}

	comp := map[string]any{
		"class":           cls,
		"id":              id,
		"name":            firstNonEmpty(params.Name, id),
		"visible":         true,
		"width":           params.Width,
		"height":          params.Height,
		"minWidth":        1,
		"minHeight":       1,
		"borderRadius":    params.BorderRadius,
		"opacity":         params.Opacity,
		"useHandCursor":   true,
		"horizontalAlign": firstNonEmpty(params.HorizontalAlign, "right"),
		"verticalAlign":   firstNonEmpty(params.VerticalAlign, "bottom"),
		"behaviours":      behaviours,
	}
	if params.Left != nil {
		comp["left"] = *params.Left
	}
	if params.Right != nil {
		comp["right"] = *params.Right
	}
	if params.Top != nil {
		comp["top"] = *params.Top
	}
	if params.Bottom != nil {
		comp["bottom"] = *params.Bottom
	}
	if params.BackgroundColor != nil {
		comp["backgroundColor"] = []any{*params.BackgroundColor}
		comp["backgroundColorAlphas"] = []any{params.Opacity}
		comp["backgroundColorRatios"] = []any{0}
	}
	if assetRel != "" {
		comp["path"] = assetRel
		imgResID := NewID("imgres")
		lvlID := NewID("imlevel")
		p.UpsertDef(map[string]any{
			"class": "ImageResourceLevel",
			"id":    lvlID,
			"url":   assetRel,
		})
		p.UpsertDef(map[string]any{
			"class":  "ImageResource",
			"id":     imgResID,
			"levels": []any{WithThis(lvlID)},
		})
		comp["icon"] = WithThis(imgResID)
	}
	if params.WebFrameURL != "" {
		comp["url"] = params.WebFrameURL
	}
	if params.HTMLContent != "" {
		p.SetLocaleText(id+".html", params.HTMLContent, lang)
	}
	if params.Tooltip != "" {
		p.SetLocaleText(id+".toolTip", params.Tooltip, lang)
	}

	p.UpsertDef(comp)

	// Mount in player.device2Children[dev] if not already present
	player, ok := p.Root["player"].(map[string]any)
	if !ok {
		player = map[string]any{"class": "Player", "id": "rootPlayer"}
		p.Root["player"] = player
	}
	d2c, ok := player["device2Children"].(map[string]any)
	if !ok {
		d2c = map[string]any{}
		player["device2Children"] = d2c
	}
	children, _ := d2c[dev].([]any)
	ref := WithThis(id)
	exists := false
	for _, c := range children {
		if s, ok := c.(string); ok && s == ref {
			exists = true
			break
		}
	}
	if !exists {
		children = append(children, ref)
		d2c[dev] = children
	}
	return id, nil
}

// ApplyVTS imports a .vts skin archive (its skin components, theme properties, skin/* images, and fonts/*)
// directly into the .vtp project while preserving all panoramas, hotspots, and MainViewer.
func (p *Project) ApplyVTS(vtsPath string) (map[string]any, error) {
	zr, err := zip.OpenReader(vtsPath)
	if err != nil {
		return nil, fmt.Errorf("open vts %s: %w", vtsPath, err)
	}
	defer zr.Close()

	var scriptBytes []byte
	var skinInfo map[string]any
	copiedAssets := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		switch f.Name {
		case "script.js":
			scriptBytes = data
		case "info":
			_ = json.Unmarshal(data, &skinInfo)
		case "version", "thumbnail.jpg":
			// skip metadata
		default:
			p.Assets[f.Name] = data
			copiedAssets++
		}
	}
	if len(scriptBytes) == 0 {
		return nil, fmt.Errorf("vts %s missing script.js", vtsPath)
	}
	var skinScript map[string]any
	if err := json.Unmarshal(scriptBytes, &skinScript); err != nil {
		return nil, fmt.Errorf("parse vts script.js: %w", err)
	}

	if skinInfo != nil {
		p.Info = skinInfo
		p.Root["skinInfo"] = skinInfo
	}

	// Copy tooltip & theme style properties onto player
	player, _ := p.Root["player"].(map[string]any)
	if player != nil {
		for k, v := range skinScript {
			if strings.HasPrefix(k, "toolTip") || strings.HasPrefix(k, "backgroundColor") || strings.HasPrefix(k, "scrollBar") {
				player[k] = v
			}
		}
	}

	// Merge definitions (skip replacing MainViewer / mainPlayList)
	addedDefs := 0
	if defs, ok := skinScript["definitions"].([]any); ok {
		for _, item := range defs {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id := StringVal(m, "id")
			if id == "" || id == "MainViewer" || id == "mainPlayList" {
				continue
			}
			p.UpsertDef(m)
			addedDefs++
		}
	}
	// Merge device2Children roots while keeping MainViewer first
	if d2c, ok := skinScript["device2Children"].(map[string]any); ok && player != nil {
		targetD2C, ok := player["device2Children"].(map[string]any)
		if !ok {
			targetD2C = map[string]any{}
			player["device2Children"] = targetD2C
		}
		for dev, listRaw := range d2c {
			if arr, ok := listRaw.([]any); ok {
				merged := []any{"this.MainViewer"}
				seen := map[string]bool{"this.MainViewer": true}
				for _, x := range arr {
					if s, ok := x.(string); ok && !seen[s] {
						seen[s] = true
						merged = append(merged, s)
					}
				}
				targetD2C[dev] = merged
			}
		}
	}

	return map[string]any{
		"skin_title":    StringVal(p.Info, "title"),
		"added_defs":    addedDefs,
		"copied_assets": copiedAssets,
	}, nil
}

// AddVideo360Params configures adding a 360° video scene.
type AddVideo360Params struct {
	Label      string `json:"label"`
	SourcePath string `json:"source_path"`
	Language   string `json:"language,omitempty"`
}

// AddVideo360 adds a Video360Editable scene + RotationalCamera to the .vtp project.
func (p *Project) AddVideo360(params AddVideo360Params) (string, error) {
	if params.SourcePath == "" {
		return "", fmt.Errorf("source_path is required")
	}
	lang := firstNonEmpty(params.Language, "en")
	id := NewID("video360")
	camID := id + "_camera"
	resID := NewID("video360res")

	p.UpsertDef(map[string]any{
		"class": "Video360Resource",
		"id":    resID,
		"path":  filepath.ToSlash(params.SourcePath),
	})
	p.UpsertDef(map[string]any{
		"class": "RotationalCamera",
		"id":    camID,
		"initialPosition": map[string]any{
			"class": "RotationalCameraPosition",
			"yaw":   0,
			"pitch": 0,
		},
	})
	p.UpsertDef(map[string]any{
		"class":      "Video360Editable",
		"id":         id,
		"video":      WithThis(resID),
		"camera":     WithThis(camID),
		"overlays":   []any{},
		"hasChanges": true,
	})
	medias, _ := p.Root["medias"].([]any)
	medias = append(medias, WithThis(id))
	p.Root["medias"] = medias
	p.SetLocaleText(id+".label", firstNonEmpty(params.Label, filepath.Base(params.SourcePath)), lang)
	return id, nil
}

// AddFloorPlan adds a Floor Plan / MapPlayer media to the .vtp project.
func (p *Project) AddFloorPlan(label, imagePath, language string) (string, error) {
	lang := firstNonEmpty(language, "en")
	id := NewID("floorplan")
	imgID := NewID("imgres")
	p.UpsertDef(map[string]any{
		"class": "ImageResource",
		"id":    imgID,
		"path":  filepath.ToSlash(imagePath),
	})
	p.UpsertDef(map[string]any{
		"class":      "MapPlayer",
		"id":         id,
		"image":      WithThis(imgID),
		"overlays":   []any{},
		"hasChanges": true,
	})
	medias, _ := p.Root["medias"].([]any)
	medias = append(medias, WithThis(id))
	p.Root["medias"] = medias
	p.SetLocaleText(id+".label", firstNonEmpty(label, "Floor Plan"), lang)
	return id, nil
}

// AddFloorPlanPin places a radar/map pin on a floorplan linking to a panorama scene.
func (p *Project) AddFloorPlanPin(floorPlanSelector, targetSceneSelector string, xPercent, yPercent, radarYaw float64, label, language string) (string, error) {
	fp, err := p.FindScene(floorPlanSelector)
	if err != nil {
		return "", fmt.Errorf("floorplan: %w", err)
	}
	tgt, err := p.FindScene(targetSceneSelector)
	if err != nil {
		return "", fmt.Errorf("target_scene: %w", err)
	}
	lang := firstNonEmpty(language, "en")
	tgtID := StringVal(tgt, "id")
	pinID := NewID("maploc")
	pinDef := map[string]any{
		"class":       "PanoramaMapLocationEditable",
		"id":          pinID,
		"media":       WithThis(tgtID),
		"x":           xPercent,
		"y":           yPercent,
		"radarAngle":  radarYaw,
		"radarVisible": true,
		"label":       firstNonEmpty(label, p.GetLocaleText(tgtID+".label", lang)),
		"behaviours": []any{
			map[string]any{
				"class":       "PanoramaBehaviour",
				"event":       "click",
				"action":      "openPanorama",
				"inComponent": "this.MainViewer",
				"media":       WithThis(tgtID),
			},
		},
	}
	p.UpsertDef(pinDef)
	p.attachOverlayToScene(fp, pinID)
	return pinID, nil
}

// AddModel3D adds a 3D Model (glTF/GLB) or Gaussian Splat (.ply/.splat) scene to the .vtp project.
func (p *Project) AddModel3D(label, modelPath, modelType, cameraMode, language string) (string, error) {
	lang := firstNonEmpty(language, "en")
	id := NewID("model3d")
	resID := NewID("model3dres")
	camID := id + "_camera"

	resCls := "Model3DResource"
	if strings.EqualFold(modelType, "gaussian") || strings.HasSuffix(strings.ToLower(modelPath), ".ply") || strings.HasSuffix(strings.ToLower(modelPath), ".splat") {
		resCls = "GaussianSplattingGroup"
	} else if strings.EqualFold(modelType, "3dtiles") {
		resCls = "TDTilesModel3DResource"
	}
	camCls := "OrbitModel3DCamera"
	switch strings.ToLower(cameraMode) {
	case "flyover":
		camCls = "FlyOverModel3DCamera"
	case "firstperson":
		camCls = "FirstPersonModel3DCamera"
	}

	p.UpsertDef(map[string]any{
		"class": resCls,
		"id":    resID,
		"path":  filepath.ToSlash(modelPath),
	})
	p.UpsertDef(map[string]any{
		"class": camCls,
		"id":    camID,
	})
	p.UpsertDef(map[string]any{
		"class":      "Model3D",
		"id":         id,
		"model":      WithThis(resID),
		"camera":     WithThis(camID),
		"hasChanges": true,
	})
	medias, _ := p.Root["medias"].([]any)
	medias = append(medias, WithThis(id))
	p.Root["medias"] = medias
	p.SetLocaleText(id+".label", firstNonEmpty(label, filepath.Base(modelPath)), lang)
	return id, nil
}

// AddPhotoAlbum adds a PhotoAlbumEditable gallery with photo paths to the .vtp project.
func (p *Project) AddPhotoAlbum(label string, photoPaths []string, language string) (string, error) {
	lang := firstNonEmpty(language, "en")
	id := NewID("album")
	photoRefs := make([]any, 0, len(photoPaths))
	for _, pp := range photoPaths {
		pid := NewID("photo")
		p.UpsertDef(map[string]any{
			"class": "PhotoEditable",
			"id":    pid,
			"path":  filepath.ToSlash(pp),
		})
		photoRefs = append(photoRefs, WithThis(pid))
	}
	p.UpsertDef(map[string]any{
		"class":      "PhotoAlbumEditable",
		"id":         id,
		"photos":     photoRefs,
		"hasChanges": true,
	})
	medias, _ := p.Root["medias"].([]any)
	medias = append(medias, WithThis(id))
	p.Root["medias"] = medias
	p.SetLocaleText(id+".label", firstNonEmpty(label, "Photo Album"), lang)
	return id, nil
}

// ConfigureTour updates global ShowProject settings (publish targets, 3D transitions, VR/gyro/gaze, TTS, SCORM, analytics, locale).
func (p *Project) ConfigureTour(settings map[string]any) {
	allowed := map[string]bool{
		"exportFolderPath":                     true,
		"publishWeb":                           true,
		"publishAutoexecutable":                true,
		"publishAutoexecutableWindows":         true,
		"publishAutoexecutableWindowsFormat":   true,
		"publishAutoexecutableMac":             true,
		"publishAutoexecutableKiosk":           true,
		"publishAutoexecutableFullscreen":      true,
		"publishAutoexecutableWithCompression": true,
		"publishScorm":                         true,
		"publishTDVCloud":                      true,
		"publishGSV":                           true,
		"publishTdvApp":                        true,
		"enablePanorama3DTransition":           true,
		"panorama3DTransitionDuration":         true,
		"gyroscopeEnabled":                     true,
		"gazeModeEnabled":                      true,
		"surfaceSelectionEnabled":              true,
		"enableSubtitles":                      true,
		"optimizeImages":                       true,
		"muteSoundAtStart":                     true,
		"enableTdvTourAnalytics":               true,
		"analyticsAnonymizeIP":                 true,
		"enableLocaleAutodetection":            true,
		"panoramaZoomEnabled":                  true,
		"previewLevel":                         true,
	}
	for k, v := range settings {
		if k == "tourName" {
			if s, ok := v.(string); ok && s != "" {
				p.SetLocaleText("tour.name", s, "en")
			}
			continue
		}
		if k == "textToSpeechConfig" {
			if m, ok := v.(map[string]any); ok {
				tts, _ := p.Root["textToSpeechConfig"].(map[string]any)
				if tts == nil {
					tts = map[string]any{"class": "TextToSpeechConfig"}
					p.Root["textToSpeechConfig"] = tts
				}
				for tk, tv := range m {
					tts[tk] = tv
				}
			}
			continue
		}
		if allowed[k] {
			p.Root[k] = v
		}
	}
}

// EnsureTag returns an existing Tag definition ID matching label, or creates a new Tag definition.
func (p *Project) EnsureTag(label string) string {
	for _, d := range p.AllDefinitions() {
		if StringVal(d, "class") == "Tag" && strings.EqualFold(StringVal(d, "label"), label) {
			return StringVal(d, "id")
		}
	}
	id := NewID("tag")
	p.UpsertDef(map[string]any{
		"class": "Tag",
		"id":    id,
		"label": label,
	})
	return id
}

func (p *Project) attachOverlayToScene(scene map[string]any, overlayID string) {
	ref := WithThis(overlayID)
	overlays, _ := scene["overlays"].([]any)
	for _, x := range overlays {
		if s, ok := x.(string); ok && s == ref {
			return
		}
	}
	overlays = append(overlays, ref)
	scene["overlays"] = overlays
}

// NormalizeYaw wraps any degree angle into (-180, 180].
func NormalizeYaw(deg float64) float64 {
	d := math.Mod(deg, 360)
	if d > 180 {
		d -= 360
	}
	if d <= -180 {
		d += 360
	}
	return d
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
