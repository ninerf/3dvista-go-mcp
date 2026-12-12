package vtp

import (
	"fmt"
	"sort"
	"strings"
)

// SceneSummary describes a panorama, 360 video, 3D model, floorplan, or album inside a .vtp project.
type SceneSummary struct {
	Index           int              `json:"index"`
	ID              string           `json:"id"`
	Class           string           `json:"class"`
	Label           string           `json:"label"`
	SourceType      string           `json:"source_type,omitempty"`
	SourcePaths     []string         `json:"source_paths,omitempty"`
	ResolvedSource  string           `json:"resolved_source,omitempty"`
	SourceExists    bool             `json:"source_exists"`
	Width           int              `json:"width,omitempty"`
	Height          int              `json:"height,omitempty"`
	InitialYaw      float64          `json:"initial_yaw"`
	InitialPitch    float64          `json:"initial_pitch"`
	GPS             *GPSCoord        `json:"gps,omitempty"`
	Tags            []string         `json:"tags,omitempty"`
	HasTripodCap    bool             `json:"has_tripod_cap"`
	Effects         []string         `json:"effects,omitempty"`
	AudioCount      int              `json:"audio_count"`
	Hotspots        []HotspotSummary `json:"hotspots"`
}

// GPSCoord stores geographic coordinates from PanoramaEditable.gpsData.
type GPSCoord struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Altitude  float64 `json:"altitude"`
}

// HotspotSummary describes one interactive overlay/button placed inside a panorama.
type HotspotSummary struct {
	ID                string         `json:"id"`
	Class             string         `json:"class"`
	VisualClass       string         `json:"visual_class,omitempty"`
	Label             string         `json:"label,omitempty"`
	Text              string         `json:"text,omitempty"`
	Yaw               float64        `json:"yaw"`
	Pitch             float64        `json:"pitch"`
	HFOV              float64        `json:"hfov,omitempty"`
	VFOV              float64        `json:"vfov,omitempty"`
	Width             float64        `json:"width,omitempty"`
	Height            float64        `json:"height,omitempty"`
	Opacity           float64        `json:"opacity"`
	AssetPath         string         `json:"asset_path,omitempty"`
	LibraryFamily     string         `json:"library_family,omitempty"`
	LibraryType       string         `json:"library_type,omitempty"`
	LibraryName       string         `json:"library_name,omitempty"`
	UseHandCursor     bool           `json:"use_hand_cursor"`
	EnabledStandard   bool           `json:"enabled_in_standard"`
	EnabledCardboard  bool           `json:"enabled_in_cardboard"`
	Actions           []ActionDetail `json:"actions"`
}

// ActionDetail represents one parsed behaviour attached to a hotspot or skin button.
type ActionDetail struct {
	Class             string   `json:"class"`
	Event             string   `json:"event"`
	Action            string   `json:"action"`
	TargetMediaID     string   `json:"target_media_id,omitempty"`
	TargetMediaLabel  string   `json:"target_media_label,omitempty"`
	TargetComponentID string   `json:"target_component_id,omitempty"`
	StartViewType     string   `json:"start_view_type,omitempty"`
	StartViewYaw      *float64 `json:"start_view_yaw,omitempty"`
	StartViewPitch    *float64 `json:"start_view_pitch,omitempty"`
	Sentences         []string `json:"sentences,omitempty"`
	URL               string   `json:"url,omitempty"`
}

// SkinComponentSummary describes a top-level or nested UI element in the .vtp skin.
type SkinComponentSummary struct {
	ID              string         `json:"id"`
	Class           string         `json:"class"`
	Name            string         `json:"name,omitempty"`
	Visible         bool           `json:"visible"`
	Width           float64        `json:"width,omitempty"`
	Height          float64        `json:"height,omitempty"`
	BorderRadius    float64        `json:"border_radius,omitempty"`
	BackgroundColor *int           `json:"background_color,omitempty"`
	AssetPath       string         `json:"asset_path,omitempty"`
	Actions         []ActionDetail `json:"actions,omitempty"`
}

// ProjectReport is the comprehensive structured summary of a .vtp project.
type ProjectReport struct {
	Path                string                 `json:"path"`
	UID                 string                 `json:"uid"`
	TourName            string                 `json:"tour_name"`
	Version             string                 `json:"version"`
	DefinitionsPool     string                 `json:"definitions_pool"`
	SkinTitle           string                 `json:"skin_title"`
	SaveAs              string                 `json:"save_as,omitempty"`
	ExportFolderPath    string                 `json:"export_folder_path,omitempty"`
	Locales             []string               `json:"locales"`
	TotalDefinitions    int                    `json:"total_definitions"`
	TotalAssets         int                    `json:"total_assets"`
	AssetNames          []string               `json:"asset_names,omitempty"`
	ClassCounts         map[string]int         `json:"class_counts"`
	Scenes              []SceneSummary         `json:"scenes"`
	SkinComponents      []SkinComponentSummary `json:"skin_components"`
	DeviceRoots         map[string][]string    `json:"device_roots"`
	PublishConfig       map[string]any         `json:"publish_config"`
	FeaturesDetected    []string               `json:"features_detected"`
}

// Inspect extracts a complete structured view of the .vtp project (scenes, hotspots, actions, skin, assets, publish settings).
func (p *Project) Inspect() ProjectReport {
	report := ProjectReport{
		Path:             p.Path,
		UID:              StringVal(p.Root, "uid"),
		TourName:         p.GetLocaleText("tour.name", "en"),
		Version:          p.Version,
		DefinitionsPool:  p.defPool,
		SaveAs:           StringVal(p.Root, "saveAs"),
		ExportFolderPath: StringVal(p.Root, "exportFolderPath"),
		TotalAssets:      len(p.Assets),
		ClassCounts:      make(map[string]int),
		DeviceRoots:      make(map[string][]string),
		PublishConfig:    make(map[string]any),
	}

	if si, ok := p.Root["skinInfo"].(map[string]any); ok {
		report.SkinTitle = StringVal(si, "title")
	}
	if report.SkinTitle == "" {
		report.SkinTitle = StringVal(p.Info, "title")
	}

	// Locales list
	if locs, ok := p.Root["locales"].([]any); ok {
		for _, l := range locs {
			if lm, ok := l.(map[string]any); ok {
				if code := StringVal(lm, "language"); code != "" {
					report.Locales = append(report.Locales, code)
				}
			}
		}
	}

	// Assets list
	for k := range p.Assets {
		report.AssetNames = append(report.AssetNames, k)
	}
	sort.Strings(report.AssetNames)

	// Count all definition classes
	allDefs := p.AllDefinitions()
	report.TotalDefinitions = len(allDefs)
	featureSet := map[string]bool{}
	for _, d := range allDefs {
		cls := StringVal(d, "class")
		if cls != "" {
			report.ClassCounts[cls]++
		}
		switch cls {
		case "PanoramaEditable":
			featureSet["panoramas"] = true
		case "Video360Editable":
			featureSet["video360"] = true
		case "Model3D", "Model3DEditable":
			featureSet["model3d"] = true
		case "MapPlayer", "FloorPlanEditable":
			featureSet["floorplan"] = true
		case "PhotoAlbumEditable":
			featureSet["photo_album"] = true
		case "QuadVideoPanoramaOverlayEditable", "VideoPanoramaOverlayEditable":
			featureSet["embedded_video"] = true
		case "TripodCapPanoramaOverlayEditable":
			featureSet["tripod_cap"] = true
		case "DirectionalPanoramaAudio", "PanoramaAudio", "MediaAudio":
			featureSet["audio"] = true
		case "LensFlarePanoramaOverlay", "DustPanoramaOverlay", "RainPanoramaOverlay", "SnowPanoramaOverlay":
			featureSet["visual_effects"] = true
		case "PopupPanoramaOverlayEditable", "PopupPanoramaVideoOverlay":
			featureSet["popup_overlays"] = true
		case "HotspotPanoramaOverlayTextImage":
			featureSet["text_hotspots"] = true
		}
	}
	if BoolVal(p.Root, "enablePanorama3DTransition", false) {
		featureSet["3d_transitions"] = true
	}
	if BoolVal(p.Root, "publishScorm", false) {
		featureSet["scorm_elearning"] = true
	}
	if BoolVal(p.Root, "enableSubtitles", false) {
		featureSet["subtitles"] = true
	}
	for f := range featureSet {
		report.FeaturesDetected = append(report.FeaturesDetected, f)
	}
	sort.Strings(report.FeaturesDetected)

	// Extract scenes in medias[] order
	mediaIDs := p.MediaIDs()
	for idx, mid := range mediaIDs {
		def := p.DefByRef(mid)
		if def == nil {
			report.Scenes = append(report.Scenes, SceneSummary{
				Index: idx,
				ID:    mid,
				Class: "MissingDefinition",
				Label: p.GetLocaleText(mid+".label", "en"),
			})
			continue
		}
		report.Scenes = append(report.Scenes, p.summarizeScene(idx, def))
	}

	// Extract device roots & skin components
	if player, ok := p.Root["player"].(map[string]any); ok {
		if d2c, ok := player["device2Children"].(map[string]any); ok {
			for dev, rawList := range d2c {
				if arr, ok := rawList.([]any); ok {
					for _, x := range arr {
						if s, ok := x.(string); ok {
							report.DeviceRoots[dev] = append(report.DeviceRoots[dev], StripThis(s))
						}
					}
				}
			}
		}
	}
	for _, d := range allDefs {
		cls := StringVal(d, "class")
		if isSkinComponentClass(cls) {
			report.SkinComponents = append(report.SkinComponents, p.summarizeSkinComp(d))
		}
	}

	// Publish config flags
	for _, k := range []string{
		"publishWeb", "publishAutoexecutable", "publishAutoexecutableWindows",
		"publishAutoexecutableMac", "publishAutoexecutableKiosk", "publishAutoexecutableFullscreen",
		"publishScorm", "publishTDVCloud", "publishGSV", "publishTdvApp",
		"enablePanorama3DTransition", "panorama3DTransitionDuration",
		"gyroscopeEnabled", "gazeModeEnabled", "surfaceSelectionEnabled",
		"enableSubtitles", "optimizeImages", "muteSoundAtStart",
		"enableTdvTourAnalytics", "previewLevel",
	} {
		if v, ok := p.Root[k]; ok {
			report.PublishConfig[k] = v
		}
	}

	return report
}

func (p *Project) summarizeScene(idx int, def map[string]any) SceneSummary {
	id := StringVal(def, "id")
	cls := StringVal(def, "class")
	label := p.GetLocaleText(id+".label", "en")
	if label == "" {
		label = StringVal(def, "label")
	}
	if label == "" {
		label = id
	}

	sc := SceneSummary{
		Index:      idx,
		ID:         id,
		Class:      cls,
		Label:      label,
		SourceType: StringVal(def, "sourceType"),
		Width:      int(FloatVal(def, "width", 0)),
		Height:     int(FloatVal(def, "height", 0)),
		Hotspots:   []HotspotSummary{},
	}

	if paths, ok := def["paths"].([]any); ok {
		for _, item := range paths {
			if s, ok := item.(string); ok && s != "" {
				sc.SourcePaths = append(sc.SourcePaths, s)
			}
		}
	} else if singlePath := StringVal(def, "path"); singlePath != "" {
		sc.SourcePaths = append(sc.SourcePaths, singlePath)
	}
	if len(sc.SourcePaths) > 0 {
		resolved, ok := p.ResolveMediaSourcePath(sc.SourcePaths[0])
		sc.ResolvedSource = resolved
		sc.SourceExists = ok
	}

	// Initial camera orientation
	if camRef := StringVal(def, "camera"); camRef != "" {
		if cam := p.DefByRef(camRef); cam != nil {
			if initPos, ok := cam["initialPosition"].(map[string]any); ok {
				sc.InitialYaw = FloatVal(initPos, "yaw", 0)
				sc.InitialPitch = FloatVal(initPos, "pitch", 0)
			}
		}
	}

	// GPS
	if gps, ok := def["gpsData"].(map[string]any); ok {
		sc.GPS = &GPSCoord{
			Latitude:  FloatVal(gps, "latitude", 0),
			Longitude: FloatVal(gps, "longitude", 0),
			Altitude:  FloatVal(gps, "altitude", 0),
		}
	}

	// Tags
	if tags, ok := def["tags"].([]any); ok {
		for _, t := range tags {
			if s, ok := t.(string); ok {
				tid := StripThis(s)
				if tdef := p.DefByRef(tid); tdef != nil {
					if tn := StringVal(tdef, "label"); tn != "" {
						sc.Tags = append(sc.Tags, tn)
						continue
					}
				}
				sc.Tags = append(sc.Tags, tid)
			}
		}
	}

	// Audios
	if audios, ok := def["audios"].([]any); ok {
		sc.AudioCount = len(audios)
	}

	// Overlays (hotspots, caps, effects, quad videos, etc.)
	if overlays, ok := def["overlays"].([]any); ok {
		for _, ovItem := range overlays {
			var ov map[string]any
			switch v := ovItem.(type) {
			case string:
				ov = p.DefByRef(v)
			case map[string]any:
				ov = v
			}
			if ov == nil {
				continue
			}
			ovCls := StringVal(ov, "class")
			switch ovCls {
			case "TripodCapPanoramaOverlayEditable", "CeilingCapPanoramaOverlayEditable":
				sc.HasTripodCap = true
				// Tripod caps can also carry behaviours (as seen in JoberAnsari v2.vtp)
				if _, hasB := ov["behaviours"]; hasB {
					sc.Hotspots = append(sc.Hotspots, p.summarizeOverlay(ov))
				}
			case "LensFlarePanoramaOverlay", "DustPanoramaOverlay", "RainPanoramaOverlay", "SnowPanoramaOverlay":
				sc.Effects = append(sc.Effects, ovCls)
			default:
				sc.Hotspots = append(sc.Hotspots, p.summarizeOverlay(ov))
			}
		}
	}

	return sc
}

func (p *Project) summarizeOverlay(ov map[string]any) HotspotSummary {
	id := StringVal(ov, "id")
	cls := StringVal(ov, "class")
	hs := HotspotSummary{
		ID:               id,
		Class:            cls,
		Yaw:              FloatVal(ov, "yaw", 0),
		Pitch:            FloatVal(ov, "pitch", 0),
		HFOV:             FloatVal(ov, "hfov", 0),
		VFOV:             FloatVal(ov, "vfov", 0),
		Width:            FloatVal(ov, "width", 0),
		Height:           FloatVal(ov, "height", 0),
		Opacity:          FloatVal(ov, "opacity", 1),
		AssetPath:        StringVal(ov, "path"),
		UseHandCursor:    BoolVal(ov, "useHandCursor", true),
		EnabledStandard:  BoolVal(ov, "enabledInStandard", true),
		EnabledCardboard: BoolVal(ov, "enabledInCardboard", true),
		Actions:          []ActionDetail{},
	}

	// Inspect visual children inside ov["items"] (HotspotPanoramaOverlayEditable stores visual icons/text in items[])
	if items, ok := ov["items"].([]any); ok {
		for _, rawItem := range items {
			var it map[string]any
			switch v := rawItem.(type) {
			case string:
				it = p.DefByRef(v)
			case map[string]any:
				it = v
			}
			if it == nil {
				continue
			}
			itCls := StringVal(it, "class")
			if hs.VisualClass == "" {
				hs.VisualClass = itCls
			}
			if hs.Label == "" {
				hs.Label = StringVal(it, "label")
			}
			if itID := StringVal(it, "id"); itID != "" {
				if txt := p.GetLocaleText(itID+".text", "en"); txt != "" {
					hs.Text = txt
				}
			}
			if hs.Yaw == 0 && hs.Pitch == 0 {
				if _, ok := it["yaw"]; ok {
					hs.Yaw = FloatVal(it, "yaw", 0)
					hs.Pitch = FloatVal(it, "pitch", 0)
				} else if pts, ok := it["points"].([]any); ok && len(pts) > 0 {
					// Polygon hotspot: compute centroid of points
					var sumY, sumP float64
					n := 0
					for _, ptRaw := range pts {
						if pt, ok := ptRaw.(map[string]any); ok {
							sumY += FloatVal(pt, "yaw", 0)
							sumP += FloatVal(pt, "pitch", 0)
							n++
						}
					}
					if n > 0 {
						hs.Yaw = sumY / float64(n)
						hs.Pitch = sumP / float64(n)
					}
				}
			}
			if hs.HFOV == 0 {
				hs.HFOV = FloatVal(it, "hfov", 0)
			}
			if hs.VFOV == 0 {
				hs.VFOV = FloatVal(it, "vfov", 0)
			}
			if hs.Width == 0 {
				hs.Width = FloatVal(it, "width", 0)
			}
			if hs.Height == 0 {
				hs.Height = FloatVal(it, "height", 0)
			}
			if op, ok := it["opacity"].(float64); ok {
				hs.Opacity = op
			}
			if pth := StringVal(it, "path"); pth != "" && hs.AssetPath == "" {
				hs.AssetPath = pth
			}
			if ld, ok := it["libraryData"].(map[string]any); ok {
				hs.LibraryFamily = StringVal(ld, "family")
				hs.LibraryType = StringVal(ld, "type")
				hs.LibraryName = StringVal(ld, "name")
			}
		}
	}

	// Collect behaviours from ov["areas"][*].behaviours and ov["behaviours"]
	if areas, ok := ov["areas"].([]any); ok {
		for _, aRaw := range areas {
			var area map[string]any
			switch v := aRaw.(type) {
			case string:
				area = p.DefByRef(v)
			case map[string]any:
				area = v
			}
			if area == nil {
				continue
			}
			hs.Actions = append(hs.Actions, p.extractBehaviours(area["behaviours"])...)
		}
	}
	hs.Actions = append(hs.Actions, p.extractBehaviours(ov["behaviours"])...)

	return hs
}

func (p *Project) extractBehaviours(raw any) []ActionDetail {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]ActionDetail, 0, len(arr))
	for _, bRaw := range arr {
		b, ok := bRaw.(map[string]any)
		if !ok {
			continue
		}
		act := ActionDetail{
			Class:             StringVal(b, "class"),
			Event:             StringVal(b, "event"),
			Action:            StringVal(b, "action"),
			TargetMediaID:     StripThis(StringVal(b, "media")),
			TargetComponentID: StripThis(StringVal(b, "component")),
			URL:               StringVal(b, "url"),
		}
		if act.TargetMediaID != "" {
			act.TargetMediaLabel = p.GetLocaleText(act.TargetMediaID+".label", "en")
		}
		if spv, ok := b["startPointView"].(map[string]any); ok {
			act.StartViewType = StringVal(spv, "type")
			if data, ok := spv["data"].(map[string]any); ok {
				if y, ok := data["yaw"].(float64); ok {
					act.StartViewYaw = &y
				}
				if pt, ok := data["pitch"].(float64); ok {
					act.StartViewPitch = &pt
				}
			}
		}
		if sents, ok := b["sentences"].([]any); ok {
			for _, s := range sents {
				if str, ok := s.(string); ok {
					act.Sentences = append(act.Sentences, str)
				}
			}
		}
		out = append(out, act)
	}
	return out
}

func (p *Project) summarizeSkinComp(d map[string]any) SkinComponentSummary {
	sc := SkinComponentSummary{
		ID:           StringVal(d, "id"),
		Class:        StringVal(d, "class"),
		Name:         StringVal(d, "name"),
		Visible:      BoolVal(d, "visible", true),
		Width:        FloatVal(d, "width", 0),
		Height:       FloatVal(d, "height", 0),
		BorderRadius: FloatVal(d, "borderRadius", 0),
		AssetPath:    StringVal(d, "path"),
		Actions:      p.extractBehaviours(d["behaviours"]),
	}
	if bg, ok := d["backgroundColor"].([]any); ok && len(bg) > 0 {
		if c, ok := bg[0].(float64); ok {
			ci := int(c)
			sc.BackgroundColor = &ci
		}
	} else if c, ok := d["backgroundColor"].(float64); ok {
		ci := int(c)
		sc.BackgroundColor = &ci
	}
	return sc
}

func isSkinComponentClass(cls string) bool {
	switch cls {
	case "IconButton", "Button", "CloseButton", "DropDownButton", "MenuButton",
		"Container", "GridContainer", "ScrollableContainer", "ViewerArea", "ViewerAreaLabeled",
		"HTMLText", "Label", "Image", "ZoomImage", "WebFrame", "Menu", "ThumbnailGrid", "ThumbnailList",
		"XRPanel", "XRWindow":
		return true
	}
	return strings.HasSuffix(cls, "Button") || strings.HasSuffix(cls, "Container")
}

// FindScene resolves a scene definition by ID, exact label, or case-insensitive substring match.
func (p *Project) FindScene(idOrLabel string) (map[string]any, error) {
	q := strings.TrimSpace(idOrLabel)
	if q == "" {
		return nil, fmt.Errorf("empty scene selector")
	}
	// Exact ID match
	if d := p.DefByRef(q); d != nil {
		return d, nil
	}
	// Exact or case-insensitive label match across medias
	ql := strings.ToLower(q)
	var partial map[string]any
	for _, mid := range p.MediaIDs() {
		d := p.DefByRef(mid)
		if d == nil {
			continue
		}
		lbl := strings.ToLower(p.GetLocaleText(mid+".label", "en"))
		if lbl == ql || strings.ToLower(mid) == ql {
			return d, nil
		}
		if partial == nil && (strings.Contains(lbl, ql) || strings.Contains(strings.ToLower(mid), ql)) {
			partial = d
		}
	}
	if partial != nil {
		return partial, nil
	}
	return nil, fmt.Errorf("scene %q not found in project", idOrLabel)
}
