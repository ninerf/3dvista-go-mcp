package theme

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
	"github.com/ninerf/3dvista-go-mcp/internal/vts"
)

// TourTheme captures the full visual DNA of a 3DVista tour (.vtp, .vts, or HTML5 export)
// so newly created buttons, hotspots, overlays, and AI-generated graphics match seamlessly.
type TourTheme struct {
	SourcePath          string         `json:"source_path"`
	SourceKind          string         `json:"source_kind"` // vtp, vts, export
	Title               string         `json:"title"`
	Polarity            string         `json:"polarity"` // dark or light
	PrimaryHex          string         `json:"primary_hex"`
	SecondaryHex        string         `json:"secondary_hex"`
	AccentHex           string         `json:"accent_hex"`
	TextHex             string         `json:"text_hex"`
	BorderHex           string         `json:"border_hex"`
	TooltipBgHex        string         `json:"tooltip_bg_hex"`
	TooltipTextHex      string         `json:"tooltip_text_hex"`
	FontFamily          string         `json:"font_family"`
	TooltipFontSize     float64        `json:"tooltip_font_size"`
	BorderRadius        float64        `json:"border_radius"`
	BackgroundOpacity   float64        `json:"background_opacity"`
	ButtonStyle         string         `json:"button_style"` // glass, solid, outline, pill
	DominantHotspotFam  string         `json:"dominant_hotspot_family,omitempty"`
	DominantHotspotType string         `json:"dominant_hotspot_type,omitempty"`
	MedianHotspotHFOV   float64        `json:"median_hotspot_hfov"`
	ObservedPaletteHex  []string       `json:"observed_palette_hex"`
	AssetSampledHex     []string       `json:"asset_sampled_hex,omitempty"`
	DesignPrompt        string         `json:"design_prompt"`
}

// ExtractAuto detects whether targetPath is a .vtp, .vts, or HTML5 export directory and extracts its TourTheme.
func ExtractAuto(targetPath string) (TourTheme, error) {
	st, err := os.Stat(targetPath)
	if err != nil {
		return TourTheme{}, err
	}
	if st.IsDir() {
		return ExtractFromExport(targetPath)
	}
	switch strings.ToLower(filepath.Ext(targetPath)) {
	case ".vtp":
		proj, err := vtp.Load(targetPath)
		if err != nil {
			return TourTheme{}, err
		}
		return ExtractFromVTP(proj), nil
	case ".vts":
		sk, err := vts.Load(targetPath)
		if err != nil {
			return TourTheme{}, err
		}
		return ExtractFromVTS(sk), nil
	default:
		return TourTheme{}, fmt.Errorf("unsupported theme source %s (expected .vtp, .vts, or export directory)", targetPath)
	}
}

// ExtractFromVTP extracts visual DNA from a loaded .vtp project (skin colors, fonts, tooltip style,
// hotspot library family/hfov norms, and pixel-sampled dominant colors from embedded hotspots/* and skin/* PNGs).
func ExtractFromVTP(proj *vtp.Project) TourTheme {
	th := defaultTheme(proj.Path, "vtp")
	th.Title = proj.GetLocaleText("tour.name", "en")
	if th.Title == "" {
		th.Title = vtp.StringVal(proj.Info, "title")
	}

	colorFreq := map[int]int{}
	fontFreq := map[string]int{}
	var radii []float64
	var opacities []float64
	var hfovs []float64
	famFreq := map[string]int{}
	typeFreq := map[string]int{}

	if player, ok := proj.Root["player"].(map[string]any); ok {
		collectStyleFromMap(player, colorFreq, fontFreq, &radii, &opacities, &th)
	}
	for _, d := range proj.AllDefinitions() {
		collectStyleFromMap(d, colorFreq, fontFreq, &radii, &opacities, &th)
		if items, ok := d["items"].([]any); ok {
			for _, it := range items {
				if im, ok := it.(map[string]any); ok {
					if h := vtp.FloatVal(im, "hfov", 0); h > 1 && h < 90 {
						hfovs = append(hfovs, h)
					}
					if ld, ok := im["libraryData"].(map[string]any); ok {
						if f := vtp.StringVal(ld, "family"); f != "" {
							famFreq[f]++
						}
						if t := vtp.StringVal(ld, "type"); t != "" {
							typeFreq[t]++
						}
					}
				}
			}
		}
	}

	// Sample dominant colors directly from embedded hotspot & skin PNGs!
	assetColors := map[int]int{}
	for name, data := range proj.Assets {
		low := strings.ToLower(name)
		if (strings.HasPrefix(low, "hotspots/") || strings.HasPrefix(low, "skin/")) &&
			(strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".jpg")) {
			sampleImageColors(data, assetColors)
		}
	}

	finalizeTheme(&th, colorFreq, assetColors, fontFreq, radii, opacities, hfovs, famFreq, typeFreq)
	return th
}

// ExtractFromVTS extracts visual DNA from a loaded .vts skin archive.
func ExtractFromVTS(sk *vts.Skin) TourTheme {
	th := defaultTheme(sk.Path, "vts")
	th.Title = vtp.StringVal(sk.Info, "title")

	colorFreq := map[int]int{}
	fontFreq := map[string]int{}
	var radii, opacities []float64

	var walk func(m map[string]any)
	walk = func(m map[string]any) {
		collectStyleFromMap(m, colorFreq, fontFreq, &radii, &opacities, &th)
		if children, ok := m["children"].([]any); ok {
			for _, c := range children {
				if cm, ok := c.(map[string]any); ok {
					walk(cm)
				}
			}
		}
	}
	walk(sk.Script)
	if defs, ok := sk.Script["definitions"].([]any); ok {
		for _, d := range defs {
			if dm, ok := d.(map[string]any); ok {
				walk(dm)
			}
		}
	}

	assetColors := map[int]int{}
	for name, data := range sk.Assets {
		low := strings.ToLower(name)
		if strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".jpg") {
			sampleImageColors(data, assetColors)
		}
	}

	finalizeTheme(&th, colorFreq, assetColors, fontFreq, radii, opacities, nil, nil, nil)
	return th
}

// ExtractFromExport extracts visual DNA from a published HTML5 3DVista tour directory.
func ExtractFromExport(exportDir string) (TourTheme, error) {
	th := defaultTheme(exportDir, "export")
	th.Title = filepath.Base(exportDir)

	colorFreq := map[int]int{}
	fontFreq := map[string]int{}
	var radii, opacities []float64

	reColor := regexp.MustCompile(`"(?:backgroundColor|borderColor|toolTipBackgroundColor|fontColor)"\s*:\s*(?:\[\s*)?(\d+)`)
	reFont := regexp.MustCompile(`"(?:fontFamily|toolTipFontFamily)"\s*:\s*"([^"]+)"`)
	reRad := regexp.MustCompile(`"borderRadius"\s*:\s*(\d+(?:\.\d+)?)`)

	for _, name := range []string{"script_general.js", "script.js"} {
		p := filepath.Join(exportDir, name)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		txt := string(b)
		for _, m := range reColor.FindAllStringSubmatch(txt, 500) {
			if v, err := strconv.Atoi(m[1]); err == nil && v >= 0 && v <= 0xFFFFFF {
				colorFreq[v]++
			}
		}
		for _, m := range reFont.FindAllStringSubmatch(txt, 200) {
			fontFreq[m[1]]++
		}
		for _, m := range reRad.FindAllStringSubmatch(txt, 200) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				radii = append(radii, v)
			}
		}
	}

	assetColors := map[int]int{}
	skinDir := filepath.Join(exportDir, "skin")
	if entries, err := os.ReadDir(skinDir); err == nil {
		count := 0
		for _, e := range entries {
			if e.IsDir() || count >= 20 {
				continue
			}
			low := strings.ToLower(e.Name())
			if strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".jpg") {
				if data, err := os.ReadFile(filepath.Join(skinDir, e.Name())); err == nil {
					sampleImageColors(data, assetColors)
					count++
				}
			}
		}
	}

	finalizeTheme(&th, colorFreq, assetColors, fontFreq, radii, opacities, nil, nil, nil)
	return th, nil
}

func defaultTheme(path, kind string) TourTheme {
	return TourTheme{
		SourcePath:        path,
		SourceKind:        kind,
		Polarity:          "dark",
		PrimaryHex:        "#0F172A",
		SecondaryHex:      "#1E293B",
		AccentHex:         "#38BDF8",
		TextHex:           "#F8FAFC",
		BorderHex:         "#38BDF8",
		TooltipBgHex:      "#0F172A",
		TooltipTextHex:    "#F8FAFC",
		FontFamily:        "Montserrat",
		TooltipFontSize:   13,
		BorderRadius:      12,
		BackgroundOpacity: 0.86,
		ButtonStyle:       "glass",
		MedianHotspotHFOV: 14,
	}
}

func collectStyleFromMap(m map[string]any, colorFreq map[int]int, fontFreq map[string]int, radii, opacities *[]float64, th *TourTheme) {
	addColor := func(v any) {
		switch c := v.(type) {
		case float64:
			ci := int(c)
			if ci >= 0 && ci <= 0xFFFFFF {
				colorFreq[ci]++
			}
		case []any:
			for _, x := range c {
				if xf, ok := x.(float64); ok {
					ci := int(xf)
					if ci >= 0 && ci <= 0xFFFFFF {
						colorFreq[ci]++
					}
				}
			}
		}
	}
	if v, ok := m["backgroundColor"]; ok {
		addColor(v)
	}
	if v, ok := m["borderColor"]; ok {
		addColor(v)
	}
	if v, ok := m["toolTipBackgroundColor"].(float64); ok && v > 0 {
		th.TooltipBgHex = vts.HexFromRGB24(int(v))
		colorFreq[int(v)]++
	}
	if v, ok := m["toolTipFontColor"].(float64); ok {
		th.TooltipTextHex = vts.HexFromRGB24(int(v))
	}
	if v, ok := m["toolTipFontSize"].(float64); ok && v > 0 {
		th.TooltipFontSize = v
	}
	if f := vtp.StringVal(m, "fontFamily"); f != "" {
		fontFreq[f]++
	}
	if f := vtp.StringVal(m, "toolTipFontFamily"); f != "" {
		fontFreq[f]++
	}
	if r, ok := m["borderRadius"].(float64); ok && r > 0 {
		*radii = append(*radii, r)
	}
	if op, ok := m["backgroundOpacity"].(float64); ok && op > 0 && op <= 1 {
		*opacities = append(*opacities, op)
	}
}

func sampleImageColors(raw []byte, freq map[int]int) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	b := img.Bounds()
	stepX := maxInt(1, b.Dx()/32)
	stepY := maxInt(1, b.Dy()/32)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, a := img.At(x, y).RGBA()
			if a < 0x8000 {
				continue // ignore transparent pixels
			}
			// Quantize to 16-level buckets to cluster vibrant brand colors cleanly
			rq := (r >> 12) << 4
			gq := (g >> 12) << 4
			bq := (bl >> 12) << 4
			rgb := int((rq << 16) | (gq << 8) | bq)
			freq[rgb]++
		}
	}
}

func finalizeTheme(th *TourTheme, colorFreq, assetColors map[int]int, fontFreq map[string]int, radii, opacities, hfovs []float64, famFreq, typeFreq map[string]int) {
	// Observed palette sorted by frequency
	topStruct := topKeysByCount(colorFreq, 8)
	topAssets := topKeysByCount(assetColors, 8)
	for _, c := range topStruct {
		th.ObservedPaletteHex = append(th.ObservedPaletteHex, vts.HexFromRGB24(c))
	}
	for _, c := range topAssets {
		th.AssetSampledHex = append(th.AssetSampledHex, vts.HexFromRGB24(c))
	}

	// Pick Primary (non-pure-black/white preferred, or most frequent structural color)
	allCandidates := append([]int{}, topStruct...)
	allCandidates = append(allCandidates, topAssets...)
	for _, c := range allCandidates {
		if c != 0x000000 && c != 0xFFFFFF && c != 0xF6F6F6 {
			th.PrimaryHex = vts.HexFromRGB24(c)
			break
		}
	}
	// Pick Accent: most saturated color from assets or structural colors
	bestSat := -1.0
	bestAcc := -1
	for _, c := range allCandidates {
		sat := colorSaturation(c)
		if sat > bestSat && sat > 0.22 {
			bestSat = sat
			bestAcc = c
		}
	}
	if bestAcc >= 0 {
		th.AccentHex = vts.HexFromRGB24(bestAcc)
		th.BorderHex = th.AccentHex
	}

	// Polarity & legible foreground text based on primary luminance
	lum := colorLuminance(vts.RGB24(th.PrimaryHex))
	if lum > 0.55 {
		th.Polarity = "light"
		th.TextHex = "#0F172A"
		th.SecondaryHex = "#E2E8F0"
	} else {
		th.Polarity = "dark"
		th.TextHex = "#F8FAFC"
		th.SecondaryHex = "#1E293B"
	}

	// Font
	if f := topStringByCount(fontFreq); f != "" {
		th.FontFamily = f
	}
	if len(radii) > 0 {
		th.BorderRadius = medianFloat(radii)
	}
	if len(opacities) > 0 {
		th.BackgroundOpacity = medianFloat(opacities)
	}
	if len(hfovs) > 0 {
		th.MedianHotspotHFOV = math.Round(medianFloat(hfovs)*10) / 10
	}
	if th.BackgroundOpacity < 0.94 {
		th.ButtonStyle = "glass"
	} else if th.BorderRadius >= 16 {
		th.ButtonStyle = "pill"
	} else {
		th.ButtonStyle = "solid"
	}
	if fam := topStringByCount(famFreq); fam != "" {
		th.DominantHotspotFam = fam
	}
	if typ := topStringByCount(typeFreq); typ != "" {
		th.DominantHotspotType = typ
	}

	th.DesignPrompt = fmt.Sprintf(
		"Match the 3DVista virtual tour %q visual theme: %s mode, primary surface %s (opacity %.2f), accent/highlight %s, text/icon color %s, font %q, corner radius %.0fpx, %s UI style, hotspot angular scale ~%.1f deg HFOV.",
		th.Title, th.Polarity, th.PrimaryHex, th.BackgroundOpacity, th.AccentHex, th.TextHex, th.FontFamily, th.BorderRadius, th.ButtonStyle, th.MedianHotspotHFOV,
	)
}

func colorLuminance(rgb int) float64 {
	r := float64((rgb>>16)&0xFF) / 255.0
	g := float64((rgb>>8)&0xFF) / 255.0
	b := float64(rgb&0xFF) / 255.0
	return 0.2126*r + 0.7152*g + 0.0722*b
}

func colorSaturation(rgb int) float64 {
	r := float64((rgb>>16)&0xFF) / 255.0
	g := float64((rgb>>8)&0xFF) / 255.0
	b := float64(rgb&0xFF) / 255.0
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	if mx == 0 {
		return 0
	}
	return (mx - mn) / mx
}

func topKeysByCount(m map[int]int, limit int) []int {
	type kv struct {
		k int
		v int
	}
	list := make([]kv, 0, len(m))
	for k, v := range m {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]int, len(list))
	for i, x := range list {
		out[i] = x.k
	}
	return out
}

func topStringByCount(m map[string]int) string {
	best := ""
	bestN := 0
	for k, v := range m {
		if v > bestN || (v == bestN && k < best) {
			best = k
			bestN = v
		}
	}
	return best
}

func medianFloat(vals []float64) float64 {
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	n := len(cp)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return cp[n/2]
	}
	return (cp[n/2-1] + cp[n/2]) / 2.0
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
