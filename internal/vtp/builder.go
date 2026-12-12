package vtp

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FootageSceneSpec defines one 360° image or video scene to include when creating a tour from footage.
type FootageSceneSpec struct {
	Label        string   `json:"label"`
	SourcePath   string   `json:"source_path"`
	InitialYaw   float64  `json:"initial_yaw"`
	InitialPitch float64  `json:"initial_pitch"`
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
	Altitude     *float64 `json:"altitude,omitempty"`
	Tags         []string `json:"tags,omitempty"`
}

// LinkSpec defines a navigation link between two scenes (by label, index, or ID).
type LinkSpec struct {
	From            string  `json:"from"`
	To              string  `json:"to"`
	Yaw             float64 `json:"yaw"`
	Pitch           float64 `json:"pitch"`
	ReturnYaw       *float64 `json:"return_yaw,omitempty"`
	ReturnPitch     *float64 `json:"return_pitch,omitempty"`
	Reciprocal      bool    `json:"reciprocal"`
	Label           string  `json:"label,omitempty"`
	HFOV            float64 `json:"hfov,omitempty"`
	StartViewYaw    *float64 `json:"start_view_yaw,omitempty"`
	StartViewPitch  *float64 `json:"start_view_pitch,omitempty"`
	IconPNGPath     string  `json:"icon_png_path,omitempty"`
}

// CreateTourOptions configures end-to-end .vtp virtual tour creation from raw 360° footage.
type CreateTourOptions struct {
	TourName              string             `json:"tour_name"`
	OutputPath            string             `json:"output_path"`
	FootageDir            string             `json:"footage_dir,omitempty"`
	Scenes                []FootageSceneSpec `json:"scenes,omitempty"`
	Links                 []LinkSpec         `json:"links,omitempty"`
	AutoChainSequential   bool               `json:"auto_chain_sequential"`
	Enable3DTransitions   bool               `json:"enable_3d_transitions"`
	TransitionDurationMs  int                `json:"transition_duration_ms"`
	Language              string             `json:"language"`
	TripodCapPNG          string             `json:"tripod_cap_png,omitempty"`
	DefaultHotspotPNG     []byte             `json:"-"`
	DefaultHotspotName    string             `json:"-"`
	RelativePaths         bool               `json:"relative_paths"`
	PublishWeb            bool               `json:"publish_web"`
	PublishAutoexecWin    bool               `json:"publish_autoexec_win"`
}

// CreateFromFootage builds a complete, valid 3DVista 2025/2026 .vtp project from 360° photos/videos,
// wiring panoramas, cameras, playlists, locales, navigation hotspots (including optional reciprocal links),
// tripod caps, and publish settings.
func CreateFromFootage(opts CreateTourOptions) (*Project, error) {
	if opts.TourName == "" {
		opts.TourName = "Untitled 3DVista Tour"
	}
	if opts.Language == "" {
		opts.Language = "en"
	}
	if opts.TransitionDurationMs <= 0 {
		opts.TransitionDurationMs = 1000
	}

	scenes := append([]FootageSceneSpec(nil), opts.Scenes...)
	if len(scenes) == 0 && opts.FootageDir != "" {
		discovered, err := discoverFootageScenes(opts.FootageDir)
		if err != nil {
			return nil, fmt.Errorf("scan footage dir %s: %w", opts.FootageDir, err)
		}
		scenes = discovered
	}
	if len(scenes) == 0 {
		return nil, fmt.Errorf("no 360 footage scenes provided or discovered")
	}

	absOut := ""
	if opts.OutputPath != "" {
		var err error
		absOut, err = filepath.Abs(opts.OutputPath)
		if err != nil {
			return nil, err
		}
	}

	uid := NewUID()
	loadingTextID := NewID("HTMLText")

	proj := &Project{
		Path:    absOut,
		Version: "2025.2.10",
		Info: map[string]any{
			"class":           "SkinInfo",
			"title":           "Empty",
			"isAdaptableSize": true,
		},
		Assets:   make(map[string][]byte),
		defPool:  "player",
		defIndex: make(map[string]map[string]any),
		Root: map[string]any{
			"class":                                "ShowProject",
			"uid":                                  uid,
			"saveAs":                               absOut,
			"exportFolderPath":                     "",
			"initializationMode":                   "onReady",
			"initialScale":                         0.5,
			"enablePanorama3DTransition":           opts.Enable3DTransitions,
			"panorama3DTransitionDuration":         opts.TransitionDurationMs,
			"panoramaMouseControlMode":             "drag",
			"panoramaTouchControlMode":             "drag",
			"panoramaZoomEnabled":                  true,
			"gyroscopeEnabled":                     false,
			"gyroscopeVerticalDraggingEnabled":     true,
			"gazeModeEnabled":                      false,
			"surfaceSelectionEnabled":              false,
			"surfaceSelectionHotspotMode":          "circleEnabled",
			"surfaceSelectionSensitivity":          50,
			"displayTooltipInSurfaceSelection":     true,
			"displayTooltipInTouchScreens":         true,
			"include360SocialIcon":                 true,
			"includeNotchAreaInMobile":             true,
			"forceGeneralSkinIPad":                 false,
			"muteSoundAtStart":                     false,
			"enableSubtitles":                      true,
			"enableLocaleAutodetection":            false,
			"enableTdvTourAnalytics":               false,
			"analyticsAnonymizeIP":                 true,
			"optimizeImages":                       false,
			"exportStereoVideoAsMono":              true,
			"exportVideoToAdaptive":                false,
			"loadingVisible":                       true,
			"loadingMinimumDisplayTime":            0,
			"mainPlayListSameSpotForPanoramas":     false,
			"cameraHoverEffectFactor":              0,
			"arrowKeysAction":                      "rotate",
			"previewLevel":                         "yes",
			"useOldTdvApp":                         false,
			"publishWeb":                           opts.PublishWeb,
			"publishAutoexecutable":                opts.PublishAutoexecWin,
			"publishAutoexecutableWindows":         opts.PublishAutoexecWin,
			"publishAutoexecutableWindowsFormat":   "exe",
			"publishAutoexecutableMac":             false,
			"publishAutoexecutableKiosk":           false,
			"publishAutoexecutableFullscreen":      false,
			"publishAutoexecutableWithCompression": true,
			"publishScorm":                         false,
			"publishTDVCloud":                      false,
			"publishGSV":                           false,
			"publishTdvApp":                        false,
			"publishTdvAppProperties":              map[string]any{},
			"publishVideo360Properties":            map[string]any{},
			"tdvHostingCredentials":                map[string]any{"class": "TDVHostingCredentials"},
			"imageEncoderConfig":                   map[string]any{"class": "StandardImageEncoderConfig"},
			"textToSpeechConfig": map[string]any{
				"class":               "TextToSpeechConfig",
				"pitch":               1,
				"rate":                1,
				"volume":              1,
				"speechOnTooltip":     false,
				"speechOnInfoWindow":  false,
				"speechOnQuizQuestion": false,
				"stopBackgroundAudio": false,
			},
			"skinInfo": map[string]any{
				"class":           "SkinInfo",
				"title":           "Empty",
				"isAdaptableSize": true,
			},
			"medias":           []any{},
			"additionalMedias": []any{},
			"macs":             []any{},
			"locales":          []any{},
			"player": map[string]any{
				"class":                          "Player",
				"id":                             "rootPlayer",
				"visible":                        true,
				"width":                          "100%",
				"height":                         "100%",
				"percentWidth":                   100,
				"percentHeight":                  100,
				"backgroundOpacity":              1,
				"backgroundColor":                []any{0},
				"backgroundColorRatios":          []any{0},
				"backgroundColorAlphas":          []any{1},
				"backgroundColorDirection":       "vertical",
				"backgroundPreloadEnabled":       true,
				"overflow":                       "hidden",
				"horizontalAlign":                "left",
				"verticalAlign":                  "top",
				"scrollBarWidth":                 10,
				"toolTipBackgroundColor":         16185078,
				"toolTipFontColor":               0,
				"toolTipFontFamily":              "Montserrat",
				"toolTipFontSize":                13,
				"toolTipFontWeight":              "normal",
				"toolTipBorderRadius":            6,
				"toolTipOpacity":                 0.95,
				"toolTipBackgroundTransparent":   false,
				"toolTipPaddingTop":              4,
				"toolTipPaddingBottom":           4,
				"toolTipPaddingLeft":             8,
				"toolTipPaddingRight":            8,
				"definitions":                    []any{},
				"device2Children": map[string]any{
					"general": []any{"this.MainViewer"},
				},
			},
			"preloadPlayer": map[string]any{
				"class":           "Player",
				"id":              "preloadPlayer",
				"visible":         true,
				"backgroundColor": []any{16777215},
				"definitions":     []any{},
				"device2Children": map[string]any{
					"general": []any{WithThis(loadingTextID)},
				},
			},
		},
	}

	// Core required definitions: mainPlayList, MainViewer, loading HTMLText
	proj.UpsertDef(map[string]any{
		"class":                "PlayList",
		"id":                   "mainPlayList",
		"type":                 "allMedias",
		"sameSpotForPanoramas": false,
	})
	proj.UpsertDef(map[string]any{
		"class":         "ViewerAreaLabeled",
		"id":            "MainViewer",
		"visible":       true,
		"percentWidth":  100,
		"percentHeight": 100,
		"playList":      "this.mainPlayList",
	})
	proj.UpsertDef(map[string]any{
		"class":           "HTMLText",
		"id":              loadingTextID,
		"visible":         true,
		"horizontalAlign": "center",
		"verticalAlign":   "middle",
		"percentWidth":    100,
		"percentHeight":   100,
	})

	proj.SetLocaleText("tour.name", opts.TourName, opts.Language)
	proj.SetLocaleText(loadingTextID+".html", `<P ALIGN="center"><FONT FACE="Montserrat" SIZE="1.7vmin" COLOR="#666666">Loading virtual tour. Please wait...</FONT></P>`, opts.Language)

	// Add every scene
	sceneIDs := make([]string, 0, len(scenes))
	labelToID := make(map[string]string, len(scenes))
	for i, s := range scenes {
		lbl := strings.TrimSpace(s.Label)
		if lbl == "" {
			base := filepath.Base(s.SourcePath)
			lbl = strings.TrimSuffix(base, filepath.Ext(base))
		}
		if lbl == "" {
			lbl = fmt.Sprintf("Scene %d", i+1)
		}
		storedPath := s.SourcePath
		if opts.RelativePaths && absOut != "" && filepath.IsAbs(s.SourcePath) {
			if rel, err := filepath.Rel(filepath.Dir(absOut), s.SourcePath); err == nil && !strings.HasPrefix(rel, ".."+string(filepath.Separator)+"..") {
				storedPath = filepath.ToSlash(rel)
			}
		}

		ext := strings.ToLower(filepath.Ext(s.SourcePath))
		var id string
		var err error
		if ext == ".mp4" || ext == ".mov" || ext == ".webm" {
			id, err = proj.AddVideo360(AddVideo360Params{
				Label:      lbl,
				SourcePath: storedPath,
				Language:   opts.Language,
			})
		} else {
			id, err = proj.AddPanorama(AddPanoramaParams{
				Label:        lbl,
				SourcePath:   storedPath,
				AbsSource:    s.SourcePath,
				InitialYaw:   s.InitialYaw,
				InitialPitch: s.InitialPitch,
				Latitude:     s.Latitude,
				Longitude:    s.Longitude,
				Altitude:     s.Altitude,
				Tags:         s.Tags,
				Language:     opts.Language,
			})
		}
		if err != nil {
			return nil, fmt.Errorf("add scene %q: %w", lbl, err)
		}
		sceneIDs = append(sceneIDs, id)
		labelToID[strings.ToLower(lbl)] = id
		labelToID[fmt.Sprintf("%d", i)] = id

		if opts.TripodCapPNG != "" && ext != ".mp4" && ext != ".mov" && ext != ".webm" {
			_ = proj.SetTripodCap(id, opts.TripodCapPNG, 32, 0)
		}
	}

	// Embed default hotspot icon if provided
	defaultHotspotRel := ""
	if len(opts.DefaultHotspotPNG) > 0 {
		fname := opts.DefaultHotspotName
		if fname == "" {
			fname = "Hotspot_Nav_Default.png"
		}
		proj.Assets["hotspots/"+fname] = opts.DefaultHotspotPNG
		defaultHotspotRel = fname
	}

	// Wire explicit links
	resolveSceneID := func(sel string) string {
		if d := proj.DefByRef(sel); d != nil {
			return StringVal(d, "id")
		}
		if id, ok := labelToID[strings.ToLower(strings.TrimSpace(sel))]; ok {
			return id
		}
		if d, err := proj.FindScene(sel); err == nil {
			return StringVal(d, "id")
		}
		return ""
	}

	for _, lk := range opts.Links {
		fromID := resolveSceneID(lk.From)
		toID := resolveSceneID(lk.To)
		if fromID == "" || toID == "" {
			continue
		}
		_, err := proj.SetHotspot(SetHotspotParams{
			SceneSelector:     fromID,
			ActionType:        "openPanorama",
			TargetScene:       toID,
			Yaw:               lk.Yaw,
			Pitch:             lk.Pitch,
			HFOV:              lk.HFOV,
			Label:             lk.Label,
			StartViewYaw:      lk.StartViewYaw,
			StartViewPitch:    lk.StartViewPitch,
			IconPNGPath:       lk.IconPNGPath,
			EmbeddedAssetName: defaultHotspotRel,
			Reciprocal:        lk.Reciprocal,
			ReturnYaw:         lk.ReturnYaw,
			ReturnPitch:       lk.ReturnPitch,
			Language:          opts.Language,
		})
		if err != nil {
			return nil, fmt.Errorf("wire link %s->%s: %w", lk.From, lk.To, err)
		}
	}

	// Optional automatic sequential bidirectional chaining (A <-> B <-> C)
	if opts.AutoChainSequential && len(opts.Links) == 0 && len(sceneIDs) > 1 {
		for i := 0; i < len(sceneIDs)-1; i++ {
			retYaw := 180.0
			retPitch := -12.0
			_, _ = proj.SetHotspot(SetHotspotParams{
				SceneSelector:     sceneIDs[i],
				ActionType:        "openPanorama",
				TargetScene:       sceneIDs[i+1],
				Yaw:               0,
				Pitch:             -12,
				HFOV:              12,
				Label:             "Go to " + proj.GetLocaleText(sceneIDs[i+1]+".label", opts.Language),
				EmbeddedAssetName: defaultHotspotRel,
				Reciprocal:        true,
				ReturnYaw:         &retYaw,
				ReturnPitch:       &retPitch,
				Language:          opts.Language,
			})
		}
	}

	return proj, nil
}

func discoverFootageScenes(dir string) ([]FootageSceneSpec, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if name == "raw" || name == "export" || name == "tmp" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".tif" || ext == ".tiff" || ext == ".mp4" {
			// Skip tiny thumbnails or obvious hotspot icons
			if info, err := d.Info(); err == nil && info.Size() < 40_000 {
				return nil
			}
			// Check equirectangular aspect ratio for images (roughly 2:1, allow 1.8..2.2)
			if ext == ".jpg" || ext == ".jpeg" || ext == ".png" {
				if w, h, ok := probeImageDims(p); ok {
					ratio := float64(w) / float64(h)
					if ratio < 1.8 || ratio > 2.2 {
						return nil
					}
				}
			}
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	out := make([]FootageSceneSpec, 0, len(files))
	for _, f := range files {
		rel, _ := filepath.Rel(dir, f)
		parent := filepath.Dir(rel)
		base := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
		label := base
		var tags []string
		if parent != "." && parent != "" {
			tags = append(tags, filepath.Base(parent))
		}
		out = append(out, FootageSceneSpec{
			Label:      label,
			SourcePath: f,
			Tags:       tags,
		})
	}
	return out, nil
}

func probeImageDims(path string) (int, int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}
