package vts

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ninerf/3dvista-go-mcp/assets"
)

// Skin represents a loaded 3DVista .vts skin archive.
type Skin struct {
	Path      string
	Version   string
	Format    string            // "definitions" or "inline-children"
	Info      map[string]any
	Script    map[string]any
	Thumbnail []byte
	Assets    map[string][]byte // skin/*, fonts/*, etc.
}

// SkinReport summarizes a .vts skin's structure, components, devices, and palette.
type SkinReport struct {
	Path          string              `json:"path"`
	Title         string              `json:"title"`
	Version       string              `json:"version"`
	Format        string              `json:"format"`
	Devices       []string            `json:"devices"`
	ComponentCount int                `json:"component_count"`
	ClassCounts   map[string]int      `json:"class_counts"`
	AssetNames    []string            `json:"asset_names"`
	Components    []SkinComponentInfo `json:"components"`
}

// SkinComponentInfo summarizes a single component in a .vts skin.
type SkinComponentInfo struct {
	ID              string   `json:"id"`
	Class           string   `json:"class"`
	Name            string   `json:"name,omitempty"`
	Visible         bool     `json:"visible"`
	Width           float64  `json:"width,omitempty"`
	Height          float64  `json:"height,omitempty"`
	BorderRadius    float64  `json:"border_radius,omitempty"`
	BackgroundHex   string   `json:"background_hex,omitempty"`
	Actions         []string `json:"actions,omitempty"`
}

// ValidationResult reports schema checks on a .vts skin against 3DVista 2026.0.3 schema.
type ValidationResult struct {
	Valid    bool     `json:"valid"`
	Format   string   `json:"format"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

// RGB24 converts #RRGGBB hex string into 3DVista's 24-bit integer color (r<<16)|(g<<8)|b.
func RGB24(hexStr string) int {
	s := strings.TrimPrefix(strings.TrimSpace(hexStr), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return 0x1F2937
	}
	v, err := strconv.ParseInt(s, 16, 32)
	if err != nil {
		return 0x1F2937
	}
	return int(v)
}

// HexFromRGB24 converts a 3DVista 24-bit integer color into "#RRGGBB".
func HexFromRGB24(c int) string {
	c &= 0xFFFFFF
	return fmt.Sprintf("#%06X", c)
}

// ColorFromRGB24 converts a 24-bit integer and alpha byte into color.NRGBA.
func ColorFromRGB24(c int, alpha uint8) color.NRGBA {
	return color.NRGBA{
		R: uint8((c >> 16) & 0xFF),
		G: uint8((c >> 8) & 0xFF),
		B: uint8(c & 0xFF),
		A: alpha,
	}
}

// Load parses a .vts ZIP archive (supporting both definitions and inline-children formats).
func Load(vtsPath string) (*Skin, error) {
	abs, err := filepath.Abs(vtsPath)
	if err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(abs)
	if err != nil {
		return nil, fmt.Errorf("open vts %s: %w", abs, err)
	}
	defer zr.Close()

	sk := &Skin{
		Path:    abs,
		Version: "2026.0.3",
		Info:    map[string]any{"class": "SkinInfo", "title": "Untitled", "isAdaptableSize": true},
		Assets:  make(map[string][]byte),
	}

	var scriptRaw []byte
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
		case "version":
			sk.Version = strings.TrimSpace(string(data))
		case "info":
			var info map[string]any
			if json.Unmarshal(data, &info) == nil {
				sk.Info = info
			}
		case "script.js":
			scriptRaw = data
		case "thumbnail.jpg":
			sk.Thumbnail = data
		default:
			sk.Assets[f.Name] = data
		}
	}

	if len(scriptRaw) == 0 {
		return nil, fmt.Errorf("invalid vts %s: missing script.js", abs)
	}
	if err := json.Unmarshal(scriptRaw, &sk.Script); err != nil {
		return nil, fmt.Errorf("parse vts script.js: %w", err)
	}

	// Detect format carefully (remember bottomThumbnail.vts has empty definitions: [] alongside children: [...])
	if defs, ok := sk.Script["definitions"].([]any); ok && len(defs) > 0 {
		sk.Format = "definitions"
	} else {
		sk.Format = "inline-children"
	}

	return sk, nil
}

// Save writes the .vts ZIP archive cleanly to disk.
func (s *Skin) Save(outPath string) (string, error) {
	target := outPath
	if target == "" {
		target = s.Path
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}

	infoBytes, err := json.MarshalIndent(s.Info, "", "    ")
	if err != nil {
		return "", err
	}
	scriptBytes, err := json.Marshal(s.Script)
	if err != nil {
		return "", err
	}
	thumb := s.Thumbnail
	if len(thumb) == 0 {
		thumb = generateDefaultThumbnail(RGB24("#0F172A"))
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, b []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}
	if err := writeEntry("info", infoBytes); err != nil {
		return "", err
	}
	if err := writeEntry("script.js", scriptBytes); err != nil {
		return "", err
	}
	if err := writeEntry("version", []byte(s.Version)); err != nil {
		return "", err
	}
	if err := writeEntry("thumbnail.jpg", thumb); err != nil {
		return "", err
	}
	keys := make([]string, 0, len(s.Assets))
	for k := range s.Assets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := writeEntry(strings.ReplaceAll(k, "\\", "/"), s.Assets[k]); err != nil {
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := os.WriteFile(abs, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	s.Path = abs
	return abs, nil
}

// Inspect returns a structured report of the .vts skin.
func (s *Skin) Inspect() SkinReport {
	rep := SkinReport{
		Path:        s.Path,
		Version:     s.Version,
		Format:      s.Format,
		ClassCounts: make(map[string]int),
	}
	if t, ok := s.Info["title"].(string); ok {
		rep.Title = t
	}
	if d2c, ok := s.Script["device2Children"].(map[string]any); ok {
		for k := range d2c {
			rep.Devices = append(rep.Devices, k)
		}
		sort.Strings(rep.Devices)
	}
	for k := range s.Assets {
		rep.AssetNames = append(rep.AssetNames, k)
	}
	sort.Strings(rep.AssetNames)

	var visit func(m map[string]any)
	visit = func(m map[string]any) {
		cls, _ := m["class"].(string)
		if cls != "" && cls != "Player" {
			rep.ClassCounts[cls]++
			ci := SkinComponentInfo{
				ID:      str(m["id"]),
				Class:   cls,
				Name:    str(m["name"]),
				Visible: boolOr(m["visible"], true),
				Width:   num(m["width"]),
				Height:  num(m["height"]),
				BorderRadius: num(m["borderRadius"]),
			}
			if bg, ok := m["backgroundColor"].([]any); ok && len(bg) > 0 {
				if v, ok := bg[0].(float64); ok {
					ci.BackgroundHex = HexFromRGB24(int(v))
				}
			} else if v, ok := m["backgroundColor"].(float64); ok {
				ci.BackgroundHex = HexFromRGB24(int(v))
			}
			if behs, ok := m["behaviours"].([]any); ok {
				for _, b := range behs {
					if bm, ok := b.(map[string]any); ok {
						if a := str(bm["action"]); a != "" {
							ci.Actions = append(ci.Actions, a)
						}
					}
				}
			}
			rep.Components = append(rep.Components, ci)
		}
		if children, ok := m["children"].([]any); ok {
			for _, c := range children {
				if cm, ok := c.(map[string]any); ok {
					visit(cm)
				}
			}
		}
	}

	if defs, ok := s.Script["definitions"].([]any); ok && len(defs) > 0 {
		for _, d := range defs {
			if dm, ok := d.(map[string]any); ok {
				visit(dm)
			}
		}
	} else {
		visit(s.Script)
	}
	rep.ComponentCount = len(rep.Components)
	return rep
}

// Validate checks a .vts skin against the embedded 3DVista 2026.0.3 schema.
func (s *Skin) Validate() ValidationResult {
	res := ValidationResult{
		Valid:  true,
		Format: s.Format,
	}
	var schema struct {
		Classes []string `json:"classes"`
	}
	_ = json.Unmarshal(assets.Schema2026JSON, &schema)
	knownClasses := make(map[string]bool, len(schema.Classes))
	for _, c := range schema.Classes {
		knownClasses[c] = true
	}

	if str(s.Script["class"]) != "Player" {
		res.Valid = false
		res.Errors = append(res.Errors, "root script.js class must be 'Player'")
	}
	rep := s.Inspect()
	if rep.ComponentCount == 0 {
		res.Warnings = append(res.Warnings, "skin contains zero UI components")
	}
	for cls := range rep.ClassCounts {
		if len(knownClasses) > 0 && !knownClasses[cls] {
			res.Warnings = append(res.Warnings, fmt.Sprintf("class %q not in bundled 2026.0.3 skin schema (may be custom/project class)", cls))
		}
	}
	// Check color fields are 24-bit ints, not hex strings
	var checkColors func(any, string)
	checkColors = func(node any, path string) {
		switch v := node.(type) {
		case map[string]any:
			for k, val := range v {
				if strings.Contains(strings.ToLower(k), "color") {
					if sv, ok := val.(string); ok && strings.HasPrefix(sv, "#") {
						res.Valid = false
						res.Errors = append(res.Errors, fmt.Sprintf("%s.%s uses hex string %q instead of 24-bit integer RGB", path, k, sv))
					}
				}
				checkColors(val, path+"."+k)
			}
		case []any:
			for i, val := range v {
				checkColors(val, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	checkColors(s.Script, "root")
	return res
}

// Diff compares two .vts skins and returns added, removed, and modified component IDs plus metadata diffs.
func Diff(a, b *Skin) map[string]any {
	ra, rb := a.Inspect(), b.Inspect()
	mapA := make(map[string]SkinComponentInfo, len(ra.Components))
	mapB := make(map[string]SkinComponentInfo, len(rb.Components))
	for _, c := range ra.Components {
		key := c.ID
		if key == "" {
			key = c.Class + ":" + c.Name
		}
		mapA[key] = c
	}
	for _, c := range rb.Components {
		key := c.ID
		if key == "" {
			key = c.Class + ":" + c.Name
		}
		mapB[key] = c
	}

	var added, removed, changed []string
	for k, cb := range mapB {
		ca, ok := mapA[k]
		if !ok {
			added = append(added, k)
		} else if ca.BackgroundHex != cb.BackgroundHex || ca.Width != cb.Width || ca.Height != cb.Height || ca.Visible != cb.Visible || ca.BorderRadius != cb.BorderRadius {
			changed = append(changed, k)
		}
	}
	for k := range mapA {
		if _, ok := mapB[k]; !ok {
			removed = append(removed, k)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	return map[string]any{
		"a_title":            ra.Title,
		"b_title":            rb.Title,
		"a_component_count":  ra.ComponentCount,
		"b_component_count":  rb.ComponentCount,
		"added_components":   added,
		"removed_components": removed,
		"changed_components": changed,
	}
}

// ButtonSpec describes a button to include when creating or patching a .vts skin.
type ButtonSpec struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Label        string `json:"label,omitempty"`
	Icon         string `json:"icon,omitempty"` // arrow, home, info, map, gallery, video, audio, vr, fullscreen, share, menu, close, etc.
	Tooltip      string `json:"tooltip,omitempty"`
	Action       string `json:"action,omitempty"`       // mediaControl, openURL, executeJS, showHide, previousMedia, nextMedia
	MediaControl string `json:"media_control,omitempty"` // fullscreen, zoomIn, zoomOut, autoRotate, gyro, vr, sound
	URL          string `json:"url,omitempty"`
	JSCode       string `json:"js_code,omitempty"`
	CustomPNG    []byte `json:"-"`
}

// CreateSkinOptions configures generating a brand-new modern 3DVista 2026.0.3 .vts skin.
type CreateSkinOptions struct {
	Title           string       `json:"title"`
	PrimaryHex      string       `json:"primary_hex"`
	AccentHex       string       `json:"accent_hex"`
	TextHex         string       `json:"text_hex"`
	BackgroundAlpha float64      `json:"background_alpha"`
	BorderRadius    float64      `json:"border_radius"`
	BarPosition     string       `json:"bar_position"` // bottom, top, left, right
	ButtonSize      int          `json:"button_size"`
	Buttons         []ButtonSpec `json:"buttons"`
	IncludeFonts    bool         `json:"include_fonts"`
}

// CreateModernSkin builds a complete modern definitions-format .vts skin with rendered antialiased PNG buttons.
func CreateModernSkin(opts CreateSkinOptions) *Skin {
	if opts.Title == "" {
		opts.Title = "Custom 3DVista Skin"
	}
	if opts.PrimaryHex == "" {
		opts.PrimaryHex = "#0F172A"
	}
	if opts.AccentHex == "" {
		opts.AccentHex = "#38BDF8"
	}
	if opts.TextHex == "" {
		opts.TextHex = "#F8FAFC"
	}
	if opts.BackgroundAlpha <= 0 || opts.BackgroundAlpha > 1 {
		opts.BackgroundAlpha = 0.84
	}
	if opts.BorderRadius <= 0 {
		opts.BorderRadius = 14
	}
	if opts.ButtonSize <= 0 {
		opts.ButtonSize = 48
	}
	if opts.BarPosition == "" {
		opts.BarPosition = "bottom"
	}
	if len(opts.Buttons) == 0 {
		opts.Buttons = []ButtonSpec{
			{Name: "btn_prev", Icon: "prev", Tooltip: "Previous Scene", Action: "previousMedia"},
			{Name: "btn_next", Icon: "next", Tooltip: "Next Scene", Action: "nextMedia"},
			{Name: "btn_zoom_in", Icon: "zoom_in", Tooltip: "Zoom In", Action: "mediaControl", MediaControl: "zoomIn"},
			{Name: "btn_zoom_out", Icon: "zoom_out", Tooltip: "Zoom Out", Action: "mediaControl", MediaControl: "zoomOut"},
			{Name: "btn_autorotate", Icon: "rotate", Tooltip: "Auto Rotate", Action: "mediaControl", MediaControl: "autoRotate"},
			{Name: "btn_audio", Icon: "audio", Tooltip: "Toggle Audio", Action: "mediaControl", MediaControl: "sound"},
			{Name: "btn_vr", Icon: "vr", Tooltip: "Enter VR", Action: "mediaControl", MediaControl: "vr"},
			{Name: "btn_fullscreen", Icon: "fullscreen", Tooltip: "Fullscreen", Action: "mediaControl", MediaControl: "fullscreen"},
		}
	}

	primaryRGB := RGB24(opts.PrimaryHex)
	accentRGB := RGB24(opts.AccentHex)
	textRGB := RGB24(opts.TextHex)

	sk := &Skin{
		Version: "2026.0.3",
		Format:  "definitions",
		Info: map[string]any{
			"class":           "SkinInfo",
			"title":           opts.Title,
			"isAdaptableSize": true,
		},
		Assets:    make(map[string][]byte),
		Thumbnail: generateDefaultThumbnail(primaryRGB),
	}
	if opts.IncludeFonts {
		sk.Assets["fonts/Montserrat-Regular.ttf"] = assets.MontserratRegularTTF
		sk.Assets["fonts/Montserrat-Bold.ttf"] = assets.MontserratBoldTTF
	}

	defs := []any{}
	barChildren := []any{}

	for i, b := range opts.Buttons {
		bid := b.ID
		if bid == "" {
			bid = fmt.Sprintf("IconButton_%02d_%s", i+1, sanitizeID(b.Name))
		}
		pngBytes := b.CustomPNG
		if len(pngBytes) == 0 {
			pngBytes = RenderButtonPNG(ButtonRenderStyle{
				Width:        opts.ButtonSize * 2,
				Height:       opts.ButtonSize * 2,
				Icon:         b.Icon,
				Label:        b.Label,
				BgHex:        opts.PrimaryHex,
				AccentHex:    opts.AccentHex,
				TextHex:      opts.TextHex,
				BgAlpha:      opts.BackgroundAlpha,
				BorderRadius: opts.BorderRadius,
				BorderWidth:  2,
				Style:        "glass",
			})
		}
		assetName := fmt.Sprintf("skin/%s.png", bid)
		sk.Assets[assetName] = pngBytes

		lvlID := bid + "_lvl"
		resID := bid + "_res"
		defs = append(defs,
			map[string]any{"class": "ImageResourceLevel", "id": lvlID, "url": assetName},
			map[string]any{"class": "ImageResource", "id": resID, "levels": []any{"this." + lvlID}},
		)

		var behs []any
		switch b.Action {
		case "previousMedia":
			behs = append(behs, map[string]any{"class": "PreviousPlayListBehaviour", "event": "click", "action": "previousMedia", "playList": "this.mainPlayList"})
		case "nextMedia":
			behs = append(behs, map[string]any{"class": "NextPlayListBehaviour", "event": "click", "action": "nextMedia", "playList": "this.mainPlayList"})
		case "openURL":
			behs = append(behs, map[string]any{"class": "LinkBehaviour", "event": "click", "action": "openURL", "url": b.URL, "target": "_blank"})
		case "executeJS":
			behs = append(behs, map[string]any{"class": "ExecuteJavascriptBehaviour", "event": "click", "action": "executeJavascript", "script": b.JSCode})
		case "mediaControl":
			behs = append(behs, map[string]any{"class": "MediaControlBehaviour", "event": "click", "action": "mediaControl", "control": b.MediaControl})
		}

		defs = append(defs, map[string]any{
			"class":          "IconButton",
			"id":             bid,
			"name":           b.Name,
			"visible":        true,
			"width":          opts.ButtonSize,
			"height":         opts.ButtonSize,
			"borderRadius":   opts.BorderRadius,
			"useHandCursor":  true,
			"icon":           "this." + resID,
			"path":           assetName,
			"toolTip":        b.Tooltip,
			"behaviours":     behs,
		})
		barChildren = append(barChildren, "this."+bid)
	}

	layout := "horizontal"
	hAlign, vAlign := "center", "bottom"
	switch opts.BarPosition {
	case "top":
		vAlign = "top"
	case "left":
		layout, hAlign, vAlign = "vertical", "left", "middle"
	case "right":
		layout, hAlign, vAlign = "vertical", "right", "middle"
	}

	barID := "Container_ControlBar"
	defs = append(defs, map[string]any{
		"class":                 "Container",
		"id":                    barID,
		"name":                  "ControlBar",
		"visible":               true,
		"arrangement":           layout,
		"horizontalAlign":       hAlign,
		"verticalAlign":         vAlign,
		"bottom":                20,
		"paddingTop":            8,
		"paddingBottom":         8,
		"paddingLeft":           12,
		"paddingRight":          12,
		"gap":                   8,
		"borderRadius":          opts.BorderRadius + 4,
		"backgroundColor":       []any{primaryRGB},
		"backgroundColorAlphas": []any{opts.BackgroundAlpha},
		"backgroundColorRatios": []any{0},
		"borderSize":            1,
		"borderColor":           accentRGB,
		"children":              barChildren,
	})

	sk.Script = map[string]any{
		"class":                      "Player",
		"id":                         "rootPlayer",
		"visible":                    true,
		"backgroundColor":            []any{primaryRGB},
		"backgroundColorAlphas":      []any{1},
		"backgroundColorRatios":      []any{0},
		"toolTipBackgroundColor":     primaryRGB,
		"toolTipFontColor":           textRGB,
		"toolTipFontFamily":          "Montserrat",
		"toolTipFontSize":            13,
		"toolTipBorderRadius":        8,
		"toolTipBorderSize":          1,
		"toolTipBorderColor":         accentRGB,
		"toolTipOpacity":             0.95,
		"definitions":                defs,
		"device2Children": map[string]any{
			"general": []any{"this." + barID},
			"mobile":  []any{"this." + barID},
		},
	}
	return sk
}

// PatchColorsAndStyle patches palette, borderRadius, fontFamily, or opacity across a loaded .vts skin.
func (s *Skin) PatchStyle(primaryHex, accentHex, textHex, fontFamily string, borderRadius *float64) int {
	changes := 0
	var primaryRGB, accentRGB, textRGB int
	if primaryHex != "" {
		primaryRGB = RGB24(primaryHex)
	}
	if accentHex != "" {
		accentRGB = RGB24(accentHex)
	}
	if textHex != "" {
		textRGB = RGB24(textHex)
	}

	var walk func(m map[string]any)
	walk = func(m map[string]any) {
		if primaryHex != "" {
			if _, ok := m["backgroundColor"]; ok {
				if _, isArr := m["backgroundColor"].([]any); isArr {
					m["backgroundColor"] = []any{primaryRGB}
				} else {
					m["backgroundColor"] = primaryRGB
				}
				changes++
			}
			if _, ok := m["toolTipBackgroundColor"]; ok {
				m["toolTipBackgroundColor"] = primaryRGB
				changes++
			}
		}
		if accentHex != "" {
			if _, ok := m["borderColor"]; ok {
				m["borderColor"] = accentRGB
				changes++
			}
			if _, ok := m["toolTipBorderColor"]; ok {
				m["toolTipBorderColor"] = accentRGB
				changes++
			}
		}
		if textHex != "" {
			if _, ok := m["fontColor"]; ok {
				m["fontColor"] = textRGB
				changes++
			}
			if _, ok := m["toolTipFontColor"]; ok {
				m["toolTipFontColor"] = textRGB
				changes++
			}
		}
		if fontFamily != "" {
			if _, ok := m["fontFamily"]; ok {
				m["fontFamily"] = fontFamily
				changes++
			}
			if _, ok := m["toolTipFontFamily"]; ok {
				m["toolTipFontFamily"] = fontFamily
				changes++
			}
		}
		if borderRadius != nil {
			if _, ok := m["borderRadius"]; ok {
				m["borderRadius"] = *borderRadius
				changes++
			}
		}
		if children, ok := m["children"].([]any); ok {
			for _, c := range children {
				if cm, ok := c.(map[string]any); ok {
					walk(cm)
				}
			}
		}
	}

	walk(s.Script)
	if defs, ok := s.Script["definitions"].([]any); ok {
		for _, d := range defs {
			if dm, ok := d.(map[string]any); ok {
				walk(dm)
			}
		}
	}
	return changes
}

func generateDefaultThumbnail(bgRGB int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 240, 140))
	c := ColorFromRGB24(bgRGB, 255)
	for y := 0; y < 140; y++ {
		for x := 0; x < 240; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	return buf.Bytes()
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "btn"
	}
	return b.String()
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func boolOr(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}
