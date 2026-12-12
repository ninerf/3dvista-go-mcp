package vts

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/ninerf/3dvista-go-mcp/assets"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// ButtonRenderStyle configures pure-Go antialiased button/hotspot PNG rendering.
type ButtonRenderStyle struct {
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	Icon         string  `json:"icon"`          // arrow, arrow_up, door, home, info, map, gallery, video, audio, vr, fullscreen, share, menu, close, zoom_in, zoom_out, prev, next, rotate, bed, bath, pool, cafe, star, camera, compass, cube3d, floorplan, shop, play, sparkle
	Label        string  `json:"label"`         // Optional pill text label (rendered with Montserrat Bold)
	BgHex        string  `json:"bg_hex"`        // Primary fill color
	AccentHex    string  `json:"accent_hex"`    // Border / glow / icon highlight
	TextHex      string  `json:"text_hex"`      // Foreground icon & label color
	BgAlpha      float64 `json:"bg_alpha"`      // 0..1
	BorderRadius float64 `json:"border_radius"` // px (use >= min(w,h)/2 for circular/pill)
	BorderWidth  float64 `json:"border_width"`  // px
	Style        string  `json:"style"`         // glass, solid, outline, pill, badge, glow
	State        string  `json:"state"`         // normal, hover, pressed
}

var (
	fontOnce     sync.Once
	montserratOT *opentype.Font
)

func loadMontserrat() *opentype.Font {
	fontOnce.Do(func() {
		if f, err := opentype.Parse(assets.MontserratBoldTTF); err == nil {
			montserratOT = f
		}
	})
	return montserratOT
}

// RenderButtonStates generates normal, hover, and pressed PNG variants matching the same visual style.
func RenderButtonStates(base ButtonRenderStyle) (normal, hover, pressed []byte) {
	n := base
	n.State = "normal"
	h := base
	h.State = "hover"
	p := base
	p.State = "pressed"
	return RenderButtonPNG(n), RenderButtonPNG(h), RenderButtonPNG(p)
}

// RenderButtonPNG renders a crisp, SDF-antialiased themed button/hotspot PNG with optional Montserrat label.
func RenderButtonPNG(st ButtonRenderStyle) []byte {
	w, h := st.Width, st.Height
	if w <= 0 {
		if st.Label != "" {
			w = 240
		} else {
			w = 128
		}
	}
	if h <= 0 {
		if st.Label != "" {
			h = 72
		} else {
			h = 128
		}
	}
	if st.BgHex == "" {
		st.BgHex = "#0F172A"
	}
	if st.AccentHex == "" {
		st.AccentHex = "#38BDF8"
	}
	if st.TextHex == "" {
		st.TextHex = "#F8FAFC"
	}
	if st.BgAlpha <= 0 || st.BgAlpha > 1 {
		st.BgAlpha = 0.88
	}
	if st.BorderWidth <= 0 {
		st.BorderWidth = 2.5
	}

	bgC := ColorFromRGB24(RGB24(st.BgHex), uint8(st.BgAlpha*255))
	accC := ColorFromRGB24(RGB24(st.AccentHex), 255)
	txtC := ColorFromRGB24(RGB24(st.TextHex), 255)

	switch strings.ToLower(st.State) {
	case "hover":
		bgC = blendColors(bgC, accC, 0.28)
		bgC.A = uint8(math.Min(255, float64(bgC.A)+24))
	case "pressed":
		bgC = blendColors(bgC, accC, 0.45)
		bgC.A = 255
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	pad := 6.0
	bw := float64(w) - 2*pad
	bh := float64(h) - 2*pad
	cx := float64(w) / 2.0
	cy := float64(h) / 2.0

	radius := st.BorderRadius
	if strings.EqualFold(st.Style, "pill") || radius <= 0 {
		radius = math.Min(bw, bh) / 2.0
	} else {
		radius = math.Min(radius, math.Min(bw, bh)/2.0)
	}

	halfW := bw / 2.0
	halfH := bh / 2.0
	borderW := st.BorderWidth

	// Draw soft shadow + rounded container with SDF antialiasing
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			px := float64(x) + 0.5 - cx
			py := float64(y) + 0.5 - cy

			// Drop shadow SDF shifted down slightly
			sdShadow := roundedBoxSDF(px, py-2.5, halfW, halfH, radius)
			var out color.NRGBA
			if sdShadow < 5.0 {
				shA := clamp01((5.0 - sdShadow) / 7.0)
				out = color.NRGBA{0, 0, 0, uint8(shA * 90)}
			}

			sd := roundedBoxSDF(px, py, halfW, halfH, radius)
			fillCov := clamp01(0.5 - sd)
			if fillCov > 0 {
				fill := bgC
				if strings.EqualFold(st.Style, "outline") {
					fill.A = uint8(float64(fill.A) * 0.25)
				}
				// Subtle glass top highlight gradient
				if strings.EqualFold(st.Style, "glass") || strings.EqualFold(st.Style, "pill") || st.Style == "" {
					t := clamp01((py + halfH) / bh)
					if t < 0.48 {
						sheen := (1.0 - t/0.48) * 0.16
						fill = blendColors(fill, color.NRGBA{255, 255, 255, fill.A}, sheen)
					}
				}
				fill.A = uint8(float64(fill.A) * fillCov)
				out = over(out, fill)
			}

			// Border ring
			if borderW > 0 {
				ring := math.Abs(sd+borderW*0.5) - borderW*0.5
				bCov := clamp01(0.5 - ring)
				if bCov > 0 {
					bc := accC
					if strings.EqualFold(st.Style, "glass") && st.State == "normal" {
						bc = blendColors(accC, color.NRGBA{255, 255, 255, 255}, 0.35)
						bc.A = 200
					}
					bc.A = uint8(float64(bc.A) * bCov)
					out = over(out, bc)
				}
			}

			if out.A > 0 {
				img.SetNRGBA(x, y, out)
			}
		}
	}

	// Determine icon placement (centered if icon-only, left-aligned if paired with label)
	iconName := strings.ToLower(strings.TrimSpace(st.Icon))
	label := strings.TrimSpace(st.Label)

	iconCX := cx
	iconCY := cy
	iconR := math.Min(bw, bh) * 0.27
	if label != "" && iconName != "" {
		iconR = math.Min(bw, bh) * 0.24
		iconCX = pad + bh*0.48
	}

	if iconName != "" {
		drawSemanticIcon(img, iconName, iconCX, iconCY, iconR, txtC, accC)
	}

	if label != "" {
		textLeft := pad + 14.0
		if iconName != "" {
			textLeft = iconCX + iconR + 12.0
		}
		availW := float64(w) - pad - 12.0 - textLeft
		drawCenteredLabel(img, label, textLeft, cy, availW, bh*0.36, txtC)
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func drawCenteredLabel(img *image.NRGBA, text string, leftX, centerY, availW, fontSizePx float64, col color.NRGBA) {
	f := loadMontserrat()
	if f == nil {
		return
	}
	if fontSizePx < 12 {
		fontSizePx = 12
	}
	if fontSizePx > 34 {
		fontSizePx = 34
	}
	// Shrink font slightly if text is wider than available pill width
	var face font.Face
	for sz := fontSizePx; sz >= 11; sz -= 1.5 {
		fc, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    sz,
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			continue
		}
		adv := font.MeasureString(fc, text).Ceil()
		if float64(adv) <= availW || sz <= 12 {
			face = fc
			break
		}
		_ = fc.Close()
	}
	if face == nil {
		return
	}
	defer face.Close()

	metrics := face.Metrics()
	ascent := float64(metrics.Ascent.Ceil())
	descent := float64(metrics.Descent.Ceil())
	adv := float64(font.MeasureString(face, text).Ceil())

	startX := leftX
	if adv < availW {
		startX = leftX + (availW-adv)*0.35
	}
	baseY := centerY + (ascent-descent)*0.45

	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(int(math.Round(startX)), int(math.Round(baseY))),
	}
	d.DrawString(text)
}

func drawSemanticIcon(img *image.NRGBA, name string, cx, cy, r float64, fg, accent color.NRGBA) {
	sw := math.Max(2.2, r*0.16)
	switch name {
	case "arrow", "arrow_up", "nav", "go", "walk":
		// Forward navigation chevron + base dot
		drawSegment(img, cx-r*0.72, cy+r*0.20, cx, cy-r*0.58, sw*1.2, fg)
		drawSegment(img, cx, cy-r*0.58, cx+r*0.72, cy+r*0.20, sw*1.2, fg)
		drawSegment(img, cx-r*0.42, cy+r*0.58, cx, cy+r*0.14, sw, accent)
		drawSegment(img, cx, cy+r*0.14, cx+r*0.42, cy+r*0.58, sw, accent)
	case "next", "right":
		drawSegment(img, cx-r*0.30, cy-r*0.65, cx+r*0.40, cy, sw*1.2, fg)
		drawSegment(img, cx+r*0.40, cy, cx-r*0.30, cy+r*0.65, sw*1.2, fg)
	case "prev", "left", "back":
		drawSegment(img, cx+r*0.30, cy-r*0.65, cx-r*0.40, cy, sw*1.2, fg)
		drawSegment(img, cx-r*0.40, cy, cx+r*0.30, cy+r*0.65, sw*1.2, fg)
	case "door", "entrance", "room":
		drawRectOutline(img, cx-r*0.55, cy-r*0.75, cx+r*0.55, cy+r*0.75, sw, fg)
		drawDisc(img, cx+r*0.26, cy+r*0.05, sw*0.75, accent)
	case "home", "lobby":
		drawSegment(img, cx-r*0.80, cy-r*0.05, cx, cy-r*0.75, sw*1.1, fg)
		drawSegment(img, cx, cy-r*0.75, cx+r*0.80, cy-r*0.05, sw*1.1, fg)
		drawSegment(img, cx-r*0.55, cy-r*0.15, cx-r*0.55, cy+r*0.70, sw, fg)
		drawSegment(img, cx+r*0.55, cy-r*0.15, cx+r*0.55, cy+r*0.70, sw, fg)
		drawSegment(img, cx-r*0.55, cy+r*0.70, cx+r*0.55, cy+r*0.70, sw, fg)
	case "info", "about", "details":
		drawCircleOutline(img, cx, cy, r*0.82, sw, accent)
		drawDisc(img, cx, cy-r*0.36, sw*0.75, fg)
		drawSegment(img, cx, cy-r*0.08, cx, cy+r*0.45, sw*1.1, fg)
	case "map", "floorplan", "pin", "location":
		drawCircleOutline(img, cx, cy-r*0.20, r*0.44, sw, fg)
		drawDisc(img, cx, cy-r*0.20, r*0.14, accent)
		drawSegment(img, cx-r*0.36, cy+r*0.08, cx, cy+r*0.78, sw, fg)
		drawSegment(img, cx+r*0.36, cy+r*0.08, cx, cy+r*0.78, sw, fg)
	case "video", "play", "cinema":
		drawSegment(img, cx-r*0.38, cy-r*0.58, cx+r*0.62, cy, sw*1.15, fg)
		drawSegment(img, cx+r*0.62, cy, cx-r*0.38, cy+r*0.58, sw*1.15, fg)
		drawSegment(img, cx-r*0.38, cy+r*0.58, cx-r*0.38, cy-r*0.58, sw*1.15, fg)
	case "audio", "music", "sound":
		drawSegment(img, cx-r*0.65, cy-r*0.25, cx-r*0.30, cy-r*0.25, sw, fg)
		drawSegment(img, cx-r*0.30, cy-r*0.25, cx+r*0.12, cy-r*0.62, sw, fg)
		drawSegment(img, cx+r*0.12, cy-r*0.62, cx+r*0.12, cy+r*0.62, sw, fg)
		drawSegment(img, cx+r*0.12, cy+r*0.62, cx-r*0.30, cy+r*0.25, sw, fg)
		drawSegment(img, cx-r*0.30, cy+r*0.25, cx-r*0.65, cy+r*0.25, sw, fg)
		drawSegment(img, cx-r*0.65, cy+r*0.25, cx-r*0.65, cy-r*0.25, sw, fg)
		drawArc(img, cx+r*0.20, cy, r*0.35, -0.9, 0.9, sw*0.9, accent)
		drawArc(img, cx+r*0.20, cy, r*0.60, -0.9, 0.9, sw*0.9, accent)
	case "gallery", "photo", "camera":
		drawRectOutline(img, cx-r*0.75, cy-r*0.55, cx+r*0.75, cy+r*0.55, sw, fg)
		drawDisc(img, cx-r*0.35, cy-r*0.20, r*0.14, accent)
		drawSegment(img, cx-r*0.60, cy+r*0.42, cx-r*0.10, cy-r*0.02, sw, fg)
		drawSegment(img, cx-r*0.10, cy-r*0.02, cx+r*0.22, cy+r*0.26, sw, fg)
		drawSegment(img, cx+r*0.22, cy+r*0.26, cx+r*0.52, cy-r*0.12, sw, fg)
		drawSegment(img, cx+r*0.52, cy-r*0.12, cx+r*0.70, cy+r*0.42, sw, fg)
	case "vr", "cardboard", "webxr":
		drawRectOutline(img, cx-r*0.80, cy-r*0.42, cx+r*0.80, cy+r*0.42, sw, fg)
		drawCircleOutline(img, cx-r*0.34, cy, r*0.20, sw*0.9, accent)
		drawCircleOutline(img, cx+r*0.34, cy, r*0.20, sw*0.9, accent)
	case "fullscreen", "expand":
		c := r * 0.68
		l := r * 0.34
		drawSegment(img, cx-c, cy-c, cx-c+l, cy-c, sw, fg)
		drawSegment(img, cx-c, cy-c, cx-c, cy-c+l, sw, fg)
		drawSegment(img, cx+c, cy-c, cx+c-l, cy-c, sw, fg)
		drawSegment(img, cx+c, cy-c, cx+c, cy-c+l, sw, fg)
		drawSegment(img, cx-c, cy+c, cx-c+l, cy+c, sw, fg)
		drawSegment(img, cx-c, cy+c, cx-c, cy+c-l, sw, fg)
		drawSegment(img, cx+c, cy+c, cx+c-l, cy+c, sw, fg)
		drawSegment(img, cx+c, cy+c, cx+c, cy+c-l, sw, fg)
	case "zoom_in", "plus":
		drawCircleOutline(img, cx-r*0.10, cy-r*0.10, r*0.52, sw, fg)
		drawSegment(img, cx+r*0.26, cy+r*0.26, cx+r*0.72, cy+r*0.72, sw*1.15, fg)
		drawSegment(img, cx-r*0.32, cy-r*0.10, cx+r*0.12, cy-r*0.10, sw*0.9, accent)
		drawSegment(img, cx-r*0.10, cy-r*0.32, cx-r*0.10, cy+r*0.12, sw*0.9, accent)
	case "zoom_out", "minus":
		drawCircleOutline(img, cx-r*0.10, cy-r*0.10, r*0.52, sw, fg)
		drawSegment(img, cx+r*0.26, cy+r*0.26, cx+r*0.72, cy+r*0.72, sw*1.15, fg)
		drawSegment(img, cx-r*0.32, cy-r*0.10, cx+r*0.12, cy-r*0.10, sw*0.9, accent)
	case "rotate", "compass", "360":
		drawArc(img, cx, cy, r*0.64, -2.3, 2.1, sw, fg)
		drawSegment(img, cx+r*0.38, cy-r*0.52, cx+r*0.68, cy-r*0.25, sw, accent)
		drawSegment(img, cx+r*0.38, cy-r*0.52, cx+r*0.35, cy-r*0.15, sw, accent)
	case "close", "x":
		drawSegment(img, cx-r*0.55, cy-r*0.55, cx+r*0.55, cy+r*0.55, sw*1.15, fg)
		drawSegment(img, cx+r*0.55, cy-r*0.55, cx-r*0.55, cy+r*0.55, sw*1.15, fg)
	case "menu", "list":
		drawSegment(img, cx-r*0.65, cy-r*0.44, cx+r*0.65, cy-r*0.44, sw, fg)
		drawSegment(img, cx-r*0.65, cy, cx+r*0.65, cy, sw, accent)
		drawSegment(img, cx-r*0.65, cy+r*0.44, cx+r*0.65, cy+r*0.44, sw, fg)
	case "share":
		drawDisc(img, cx-r*0.52, cy, r*0.18, fg)
		drawDisc(img, cx+r*0.46, cy-r*0.48, r*0.18, accent)
		drawDisc(img, cx+r*0.46, cy+r*0.48, r*0.18, accent)
		drawSegment(img, cx-r*0.36, cy-r*0.08, cx+r*0.30, cy-r*0.40, sw*0.9, fg)
		drawSegment(img, cx-r*0.36, cy+r*0.08, cx+r*0.30, cy+r*0.40, sw*0.9, fg)
	case "bed", "suite", "bedroom", "hotel":
		drawSegment(img, cx-r*0.75, cy-r*0.35, cx-r*0.75, cy+r*0.55, sw, fg)
		drawSegment(img, cx-r*0.75, cy+r*0.20, cx+r*0.75, cy+r*0.20, sw, fg)
		drawSegment(img, cx+r*0.75, cy-r*0.10, cx+r*0.75, cy+r*0.55, sw, fg)
		drawDisc(img, cx-r*0.42, cy-r*0.08, r*0.16, accent)
		drawSegment(img, cx-r*0.15, cy-r*0.08, cx+r*0.65, cy-r*0.08, sw, fg)
	case "pool", "bath", "spa", "water":
		for row := -1; row <= 1; row++ {
			yy := cy + float64(row)*r*0.40
			col := fg
			if row == 0 {
				col = accent
			}
			drawSegment(img, cx-r*0.72, yy, cx-r*0.36, yy-r*0.14, sw, col)
			drawSegment(img, cx-r*0.36, yy-r*0.14, cx, yy+r*0.10, sw, col)
			drawSegment(img, cx, yy+r*0.10, cx+r*0.36, yy-r*0.14, sw, col)
			drawSegment(img, cx+r*0.36, yy-r*0.14, cx+r*0.72, yy, sw, col)
		}
	case "cafe", "restaurant", "dining", "coffee":
		drawRectOutline(img, cx-r*0.58, cy-r*0.20, cx+r*0.34, cy+r*0.56, sw, fg)
		drawArc(img, cx+r*0.36, cy+r*0.16, r*0.24, -1.5, 1.5, sw*0.9, accent)
		drawSegment(img, cx-r*0.30, cy-r*0.66, cx-r*0.30, cy-r*0.38, sw*0.8, accent)
		drawSegment(img, cx+r*0.05, cy-r*0.66, cx+r*0.05, cy-r*0.38, sw*0.8, accent)
	case "star", "stargazing", "vip", "sparkle":
		drawSegment(img, cx, cy-r*0.75, cx, cy+r*0.75, sw, fg)
		drawSegment(img, cx-r*0.75, cy, cx+r*0.75, cy, sw, fg)
		drawSegment(img, cx-r*0.48, cy-r*0.48, cx+r*0.48, cy+r*0.48, sw*0.85, accent)
		drawSegment(img, cx+r*0.48, cy-r*0.48, cx-r*0.48, cy+r*0.48, sw*0.85, accent)
	case "cube3d", "3d", "model3d", "splat":
		// Isometric hexagon cube
		pts := [6][2]float64{
			{cx, cy - r*0.76},
			{cx + r*0.68, cy - r*0.38},
			{cx + r*0.68, cy + r*0.38},
			{cx, cy + r*0.76},
			{cx - r*0.68, cy + r*0.38},
			{cx - r*0.68, cy - r*0.38},
		}
		for i := 0; i < 6; i++ {
			n := (i + 1) % 6
			drawSegment(img, pts[i][0], pts[i][1], pts[n][0], pts[n][1], sw, fg)
		}
		drawSegment(img, cx, cy, pts[1][0], pts[1][1], sw*0.9, accent)
		drawSegment(img, cx, cy, pts[5][0], pts[5][1], sw*0.9, accent)
		drawSegment(img, cx, cy, pts[3][0], pts[3][1], sw*0.9, accent)
	case "shop", "mall", "store":
		drawRectOutline(img, cx-r*0.62, cy-r*0.25, cx+r*0.62, cy+r*0.68, sw, fg)
		drawArc(img, cx, cy-r*0.25, r*0.32, math.Pi, 2*math.Pi, sw, accent)
	default:
		// Crisp target ring with accent core
		drawCircleOutline(img, cx, cy, r*0.68, sw, fg)
		drawDisc(img, cx, cy, r*0.24, accent)
	}
}

func roundedBoxSDF(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	mx := math.Max(qx, 0)
	my := math.Max(qy, 0)
	return math.Hypot(mx, my) + math.Min(math.Max(qx, qy), 0) - r
}

func drawSegment(img *image.NRGBA, x1, y1, x2, y2, width float64, col color.NRGBA) {
	b := img.Bounds()
	minX := int(math.Max(float64(b.Min.X), math.Floor(math.Min(x1, x2)-width-2)))
	maxX := int(math.Min(float64(b.Max.X-1), math.Ceil(math.Max(x1, x2)+width+2)))
	minY := int(math.Max(float64(b.Min.Y), math.Floor(math.Min(y1, y2)-width-2)))
	maxY := int(math.Min(float64(b.Max.Y-1), math.Ceil(math.Max(y1, y2)+width+2)))
	dx, dy := x2-x1, y2-y1
	lenSq := dx*dx + dy*dy
	halfW := width * 0.5
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			t := 0.0
			if lenSq > 0 {
				t = clamp01(((px-x1)*dx + (py-y1)*dy) / lenSq)
			}
			d := math.Hypot(px-(x1+t*dx), py-(y1+t*dy)) - halfW
			cov := clamp01(0.5 - d)
			if cov > 0 {
				c := col
				c.A = uint8(float64(c.A) * cov)
				img.SetNRGBA(x, y, over(img.NRGBAAt(x, y), c))
			}
		}
	}
}

func drawDisc(img *image.NRGBA, cx, cy, r float64, col color.NRGBA) {
	b := img.Bounds()
	minX := int(math.Max(float64(b.Min.X), math.Floor(cx-r-2)))
	maxX := int(math.Min(float64(b.Max.X-1), math.Ceil(cx+r+2)))
	minY := int(math.Max(float64(b.Min.Y), math.Floor(cy-r-2)))
	maxY := int(math.Min(float64(b.Max.Y-1), math.Ceil(cy+r+2)))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) - r
			cov := clamp01(0.5 - d)
			if cov > 0 {
				c := col
				c.A = uint8(float64(c.A) * cov)
				img.SetNRGBA(x, y, over(img.NRGBAAt(x, y), c))
			}
		}
	}
}

func drawCircleOutline(img *image.NRGBA, cx, cy, r, width float64, col color.NRGBA) {
	b := img.Bounds()
	halfW := width * 0.5
	minX := int(math.Max(float64(b.Min.X), math.Floor(cx-r-halfW-2)))
	maxX := int(math.Min(float64(b.Max.X-1), math.Ceil(cx+r+halfW+2)))
	minY := int(math.Max(float64(b.Min.Y), math.Floor(cy-r-halfW-2)))
	maxY := int(math.Min(float64(b.Max.Y-1), math.Ceil(cy+r+halfW+2)))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Abs(math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)-r) - halfW
			cov := clamp01(0.5 - d)
			if cov > 0 {
				c := col
				c.A = uint8(float64(c.A) * cov)
				img.SetNRGBA(x, y, over(img.NRGBAAt(x, y), c))
			}
		}
	}
}

func drawArc(img *image.NRGBA, cx, cy, r, a0, a1, width float64, col color.NRGBA) {
	steps := 24
	for i := 0; i < steps; i++ {
		t0 := a0 + (a1-a0)*float64(i)/float64(steps)
		t1 := a0 + (a1-a0)*float64(i+1)/float64(steps)
		drawSegment(img, cx+r*math.Cos(t0), cy+r*math.Sin(t0), cx+r*math.Cos(t1), cy+r*math.Sin(t1), width, col)
	}
}

func drawRectOutline(img *image.NRGBA, x1, y1, x2, y2, width float64, col color.NRGBA) {
	drawSegment(img, x1, y1, x2, y1, width, col)
	drawSegment(img, x2, y1, x2, y2, width, col)
	drawSegment(img, x2, y2, x1, y2, width, col)
	drawSegment(img, x1, y2, x1, y1, width, col)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func over(dst, src color.NRGBA) color.NRGBA {
	sa := float64(src.A) / 255.0
	da := float64(dst.A) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{
		R: uint8((float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / outA),
		G: uint8((float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / outA),
		B: uint8((float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / outA),
		A: uint8(math.Round(outA * 255)),
	}
}

func blendColors(a, b color.NRGBA, t float64) color.NRGBA {
	t = clamp01(t)
	return color.NRGBA{
		R: uint8(float64(a.R)*(1-t) + float64(b.R)*t),
		G: uint8(float64(a.G)*(1-t) + float64(b.G)*t),
		B: uint8(float64(a.B)*(1-t) + float64(b.B)*t),
		A: a.A,
	}
}
