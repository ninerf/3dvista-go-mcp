package vision360

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"runtime"
	"sync"

	"github.com/ninerf/3dvista-go-mcp/assets"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// HotspotMarker is an optional existing hotspot to overlay on rectilinear crops / overview sheets.
type HotspotMarker struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Yaw   float64 `json:"yaw"`
	Pitch float64 `json:"pitch"`
	Kind  string  `json:"kind,omitempty"` // nav, info, video, custom
}

// ProjectedMarker reports where an existing HotspotMarker landed inside a rendered rectilinear crop.
type ProjectedMarker struct {
	HotspotMarker
	PixelX  float64 `json:"pixel_x"`
	PixelY  float64 `json:"pixel_y"`
	NormX   float64 `json:"norm_x"`
	NormY   float64 `json:"norm_y"`
	Visible bool    `json:"visible"`
}

// RectilinearResult holds the encoded rectilinear JPEG image and exact projection metadata.
type RectilinearResult struct {
	ImageBytes     []byte            `json:"-"`
	MIMEType       string            `json:"mime_type"`
	Width          int               `json:"width"`
	Height         int               `json:"height"`
	SourceWidth    int               `json:"source_width"`
	SourceHeight   int               `json:"source_height"`
	CenterYaw      float64           `json:"center_yaw"`
	CenterPitch    float64           `json:"center_pitch"`
	HFOV           float64           `json:"hfov"`
	VFOV           float64           `json:"vfov"`
	VisibleMarkers []ProjectedMarker `json:"visible_markers,omitempty"`
}

// LoadEquirectImage decodes a JPEG or PNG equirectangular image from disk into an RGBA/image.Image.
func LoadEquirectImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open equirect image %s: %w", path, err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode image %s: %w", path, err)
	}
	return img, nil
}

// ProjectRectilinear extracts a distortion-free pinhole rectilinear view from a 360° equirectangular
// image at (centerYaw, centerPitch, hfovDeg) using parallel goroutines and bilinear sampling.
//
// 3DVista coordinate convention:
//   - yaw = 0° looks at center of equirectangular image (u = 0.5)
//   - yaw = +90° looks right (u = 0.75), yaw = -90° looks left (u = 0.25), yaw = ±180° looks back (u = 0 or 1)
//   - pitch = +90° looks straight up (v = 0), pitch = 0° horizon (v = 0.5), pitch = -90° straight down (v = 1)
func ProjectRectilinear(src image.Image, centerYawDeg, centerPitchDeg, hfovDeg float64, outW, outH int, drawGrid bool, markers []HotspotMarker) (*image.RGBA, RectilinearResult) {
	if outW <= 0 {
		outW = 800
	}
	if outH <= 0 {
		outH = 540
	}
	if hfovDeg <= 10 || hfovDeg >= 150 {
		hfovDeg = 90
	}

	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()

	// Convert source into contiguous *image.RGBA once for ultra-fast lock-free parallel pixel reads
	rgbaSrc := toRGBA(src)

	yaw0 := centerYawDeg * math.Pi / 180.0
	pitch0 := centerPitchDeg * math.Pi / 180.0
	hfovRad := hfovDeg * math.Pi / 180.0

	// Focal length in pixels
	f := (float64(outW) * 0.5) / math.Tan(hfovRad*0.5)
	vfovDeg := 2.0 * math.Atan((float64(outH)*0.5)/f) * 180.0 / math.Pi

	// Camera orthonormal basis vectors in world space:
	// World: +Z forward (yaw=0,pitch=0), +X right (yaw=+90), +Y up (pitch=+90)
	fwd := vec3{
		x: math.Cos(pitch0) * math.Sin(yaw0),
		y: math.Sin(pitch0),
		z: math.Cos(pitch0) * math.Cos(yaw0),
	}
	right := vec3{
		x: math.Cos(yaw0),
		y: 0,
		z: -math.Sin(yaw0),
	}
	up := vec3{
		x: -math.Sin(pitch0) * math.Sin(yaw0),
		y: math.Cos(pitch0),
		z: -math.Sin(pitch0) * math.Cos(yaw0),
	}

	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
	workers := runtime.NumCPU()
	if workers > outH {
		workers = outH
	}
	if workers < 1 {
		workers = 1
	}

	halfW := float64(outW) * 0.5
	halfH := float64(outH) * 0.5
	invTwoPi := 1.0 / (2.0 * math.Pi)
	invPi := 1.0 / math.Pi
	srcWf := float64(srcW)
	srcHf := float64(srcH)

	var wg sync.WaitGroup
	rowsPerWorker := (outH + workers - 1) / workers
	for w := 0; w < workers; w++ {
		y0 := w * rowsPerWorker
		y1 := y0 + rowsPerWorker
		if y1 > outH {
			y1 = outH
		}
		if y0 >= y1 {
			continue
		}
		wg.Add(1)
		go func(startY, endY int) {
			defer wg.Done()
			for y := startY; y < endY; y++ {
				ny := (halfH - (float64(y) + 0.5)) / f
				rowOff := y * dst.Stride
				for x := 0; x < outW; x++ {
					nx := ((float64(x) + 0.5) - halfW) / f
					dx := fwd.x + nx*right.x + ny*up.x
					dy := fwd.y + nx*right.y + ny*up.y
					dz := fwd.z + nx*right.z + ny*up.z
					invLen := 1.0 / math.Sqrt(dx*dx+dy*dy+dz*dz)
					dx *= invLen
					dy *= invLen
					dz *= invLen

					yaw := math.Atan2(dx, dz)     // [-pi, pi]
					pitch := math.Asin(clamp(dy, -1, 1)) // [-pi/2, pi/2]

					u := (yaw*invTwoPi + 0.5) * srcWf
					v := (0.5 - pitch*invPi) * srcHf

					r, g, b := sampleBilinearRGBA(rgbaSrc, srcW, srcH, u, v)
					off := rowOff + x*4
					dst.Pix[off] = r
					dst.Pix[off+1] = g
					dst.Pix[off+2] = b
					dst.Pix[off+3] = 255
				}
			}
		}(y0, y1)
	}
	wg.Wait()

	// Optional subtle compass reticle & degree markings for exact coordinate reading
	if drawGrid {
		drawReticleOverlay(dst, centerYawDeg, centerPitchDeg, hfovDeg, vfovDeg)
	}

	// Project & draw existing hotspots
	var visible []ProjectedMarker
	for i, m := range markers {
		px, py, ok := YawPitchToPixel(m.Yaw, m.Pitch, centerYawDeg, centerPitchDeg, hfovDeg, outW, outH)
		pm := ProjectedMarker{
			HotspotMarker: m,
			PixelX:        math.Round(px*10) / 10,
			PixelY:        math.Round(py*10) / 10,
			NormX:         math.Round((px/float64(outW))*1000) / 1000,
			NormY:         math.Round((py/float64(outH))*1000) / 1000,
			Visible:       ok,
		}
		if ok {
			visible = append(visible, pm)
			drawHotspotPin(dst, px, py, i+1, m.Label)
		}
	}

	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 88})

	return dst, RectilinearResult{
		ImageBytes:     buf.Bytes(),
		MIMEType:       "image/jpeg",
		Width:          outW,
		Height:         outH,
		SourceWidth:    srcW,
		SourceHeight:   srcH,
		CenterYaw:      centerYawDeg,
		CenterPitch:    centerPitchDeg,
		HFOV:           hfovDeg,
		VFOV:           math.Round(vfovDeg*100) / 100,
		VisibleMarkers: visible,
	}
}

// RenderOverviewSheet renders a 6-view 3x2 panoramic contact sheet (Front 0°, Right 90°, Back 180°, Left -90°, Up +65°, Down -65°)
// with clear compass labels and existing hotspot pins so multimodal vision models see the full 360° space in one call.
func RenderOverviewSheet(src image.Image, tileW, tileH int, markers []HotspotMarker) ([]byte, map[string]any) {
	if tileW <= 0 {
		tileW = 480
	}
	if tileH <= 0 {
		tileH = 340
	}
	views := []struct {
		Title string
		Yaw   float64
		Pitch float64
		HFOV  float64
	}{
		{"FRONT (yaw 0, pitch 0)", 0, 0, 95},
		{"RIGHT (yaw +90, pitch 0)", 90, 0, 95},
		{"BACK (yaw 180, pitch 0)", 180, 0, 95},
		{"LEFT (yaw -90, pitch 0)", -90, 0, 95},
		{"UP / CEILING (yaw 0, pitch +65)", 0, 65, 100},
		{"DOWN / FLOOR (yaw 0, pitch -65)", 0, -65, 100},
	}

	pad := 8
	cols, rows := 3, 2
	sheetW := cols*tileW + (cols+1)*pad
	sheetH := rows*tileH + (rows+1)*pad
	sheet := image.NewRGBA(image.Rect(0, 0, sheetW, sheetH))

	// Dark slate background
	bg := color.RGBA{15, 23, 42, 255}
	for y := 0; y < sheetH; y++ {
		for x := 0; x < sheetW; x++ {
			sheet.SetRGBA(x, y, bg)
		}
	}

	type tileOut struct {
		idx int
		img *image.RGBA
	}
	ch := make(chan tileOut, len(views))
	var wg sync.WaitGroup
	for i, v := range views {
		wg.Add(1)
		go func(idx int, title string, yaw, pitch, fov float64) {
			defer wg.Done()
			tile, _ := ProjectRectilinear(src, yaw, pitch, fov, tileW, tileH, true, markers)
			drawBannerText(tile, title, 8, 8)
			ch <- tileOut{idx: idx, img: tile}
		}(i, v.Title, v.Yaw, v.Pitch, v.HFOV)
	}
	wg.Wait()
	close(ch)

	for t := range ch {
		r := t.idx / cols
		c := t.idx % cols
		ox := pad + c*(tileW+pad)
		oy := pad + r*(tileH+pad)
		for y := 0; y < tileH; y++ {
			srcOff := y * t.img.Stride
			dstOff := (oy+y)*sheet.Stride + ox*4
			copy(sheet.Pix[dstOff:dstOff+tileW*4], t.img.Pix[srcOff:srcOff+tileW*4])
		}
	}

	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: 86})

	sb := src.Bounds()
	meta := map[string]any{
		"sheet_width":   sheetW,
		"sheet_height":  sheetH,
		"tile_width":    tileW,
		"tile_height":   tileH,
		"source_width":  sb.Dx(),
		"source_height": sb.Dy(),
		"views": []map[string]any{
			{"panel": "top-left", "yaw": 0, "pitch": 0, "hfov": 95},
			{"panel": "top-center", "yaw": 90, "pitch": 0, "hfov": 95},
			{"panel": "top-right", "yaw": 180, "pitch": 0, "hfov": 95},
			{"panel": "bottom-left", "yaw": -90, "pitch": 0, "hfov": 95},
			{"panel": "bottom-center", "yaw": 0, "pitch": 65, "hfov": 100},
			{"panel": "bottom-right", "yaw": 0, "pitch": -65, "hfov": 100},
		},
		"marker_count": len(markers),
	}
	return buf.Bytes(), meta
}

// PixelToYawPitch converts a pixel coordinate (px, py) inside a rectilinear crop back to exact
// 3DVista spherical (yawDeg, pitchDeg) coordinates for pinpoint hotspot placement.
func PixelToYawPitch(px, py float64, outW, outH int, centerYawDeg, centerPitchDeg, hfovDeg float64) (yawDeg, pitchDeg float64) {
	yaw0 := centerYawDeg * math.Pi / 180.0
	pitch0 := centerPitchDeg * math.Pi / 180.0
	hfovRad := hfovDeg * math.Pi / 180.0
	f := (float64(outW) * 0.5) / math.Tan(hfovRad*0.5)

	fwd := vec3{
		x: math.Cos(pitch0) * math.Sin(yaw0),
		y: math.Sin(pitch0),
		z: math.Cos(pitch0) * math.Cos(yaw0),
	}
	right := vec3{x: math.Cos(yaw0), y: 0, z: -math.Sin(yaw0)}
	up := vec3{
		x: -math.Sin(pitch0) * math.Sin(yaw0),
		y: math.Cos(pitch0),
		z: -math.Sin(pitch0) * math.Cos(yaw0),
	}

	nx := (px - float64(outW)*0.5) / f
	ny := (float64(outH)*0.5 - py) / f
	dx := fwd.x + nx*right.x + ny*up.x
	dy := fwd.y + nx*right.y + ny*up.y
	dz := fwd.z + nx*right.z + ny*up.z
	l := math.Sqrt(dx*dx + dy*dy + dz*dz)
	dx, dy, dz = dx/l, dy/l, dz/l

	yawDeg = math.Atan2(dx, dz) * 180.0 / math.Pi
	pitchDeg = math.Asin(clamp(dy, -1, 1)) * 180.0 / math.Pi
	return math.Round(yawDeg*100) / 100, math.Round(pitchDeg*100) / 100
}

// YawPitchToPixel projects a 3DVista spherical (yawDeg, pitchDeg) coordinate into a rectilinear viewport.
func YawPitchToPixel(yawDeg, pitchDeg, centerYawDeg, centerPitchDeg, hfovDeg float64, outW, outH int) (px, py float64, visible bool) {
	yaw := yawDeg * math.Pi / 180.0
	pitch := pitchDeg * math.Pi / 180.0
	dir := vec3{
		x: math.Cos(pitch) * math.Sin(yaw),
		y: math.Sin(pitch),
		z: math.Cos(pitch) * math.Cos(yaw),
	}

	yaw0 := centerYawDeg * math.Pi / 180.0
	pitch0 := centerPitchDeg * math.Pi / 180.0
	hfovRad := hfovDeg * math.Pi / 180.0
	f := (float64(outW) * 0.5) / math.Tan(hfovRad*0.5)

	fwd := vec3{
		x: math.Cos(pitch0) * math.Sin(yaw0),
		y: math.Sin(pitch0),
		z: math.Cos(pitch0) * math.Cos(yaw0),
	}
	right := vec3{x: math.Cos(yaw0), y: 0, z: -math.Sin(yaw0)}
	up := vec3{
		x: -math.Sin(pitch0) * math.Sin(yaw0),
		y: math.Cos(pitch0),
		z: -math.Sin(pitch0) * math.Cos(yaw0),
	}

	cz := dot(dir, fwd)
	if cz <= 0.05 {
		return 0, 0, false
	}
	cx := dot(dir, right) / cz
	cy := dot(dir, up) / cz

	px = float64(outW)*0.5 + cx*f
	py = float64(outH)*0.5 - cy*f
	visible = px >= 0 && px < float64(outW) && py >= 0 && py < float64(outH)
	return px, py, visible
}

// EquirectPixelToYawPitch converts an equirectangular image pixel to 3DVista (yaw, pitch).
func EquirectPixelToYawPitch(px, py float64, w, h int) (yawDeg, pitchDeg float64) {
	yawDeg = (px/float64(w) - 0.5) * 360.0
	pitchDeg = (0.5 - py/float64(h)) * 180.0
	return math.Round(yawDeg*100) / 100, math.Round(pitchDeg*100) / 100
}

// AngularDistanceDeg computes spherical great-circle angular separation in degrees between two (yaw, pitch) directions.
func AngularDistanceDeg(yaw1, pitch1, yaw2, pitch2 float64) float64 {
	y1, p1 := yaw1*math.Pi/180, pitch1*math.Pi/180
	y2, p2 := yaw2*math.Pi/180, pitch2*math.Pi/180
	d := math.Cos(p1)*math.Cos(p2)*math.Cos(y1-y2) + math.Sin(p1)*math.Sin(p2)
	return math.Acos(clamp(d, -1, 1)) * 180.0 / math.Pi
}

type vec3 struct{ x, y, z float64 }

func dot(a, b vec3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Bounds().Min == (image.Point{}) {
		return r
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if ycbcr, ok := src.(*image.YCbCr); ok {
		// Fast parallel YCbCr -> RGBA conversion for large 8K JPEG panoramas
		workers := runtime.NumCPU()
		rows := (h + workers - 1) / workers
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			y0 := i * rows
			y1 := y0 + rows
			if y1 > h {
				y1 = h
			}
			if y0 >= y1 {
				continue
			}
			wg.Add(1)
			go func(sy, ey int) {
				defer wg.Done()
				for y := sy; y < ey; y++ {
					rowOff := y * dst.Stride
					for x := 0; x < w; x++ {
						yi := ycbcr.YOffset(b.Min.X+x, b.Min.Y+y)
						ci := ycbcr.COffset(b.Min.X+x, b.Min.Y+y)
						rr, gg, bb := color.YCbCrToRGB(ycbcr.Y[yi], ycbcr.Cb[ci], ycbcr.Cr[ci])
						off := rowOff + x*4
						dst.Pix[off] = rr
						dst.Pix[off+1] = gg
						dst.Pix[off+2] = bb
						dst.Pix[off+3] = 255
					}
				}
			}(y0, y1)
		}
		wg.Wait()
		return dst
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

func sampleBilinearRGBA(src *image.RGBA, w, h int, u, v float64) (uint8, uint8, uint8) {
	// Wrap horizontally (360° seam), clamp vertically (poles)
	u = math.Mod(u, float64(w))
	if u < 0 {
		u += float64(w)
	}
	if v < 0 {
		v = 0
	}
	if v > float64(h-1) {
		v = float64(h - 1)
	}

	x0 := int(u)
	y0 := int(v)
	x1 := x0 + 1
	if x1 >= w {
		x1 = 0
	}
	y1 := y0 + 1
	if y1 >= h {
		y1 = h - 1
	}
	fx := u - float64(x0)
	fy := v - float64(y0)

	i00 := y0*src.Stride + x0*4
	i10 := y0*src.Stride + x1*4
	i01 := y1*src.Stride + x0*4
	i11 := y1*src.Stride + x1*4

	w00 := (1 - fx) * (1 - fy)
	w10 := fx * (1 - fy)
	w01 := (1 - fx) * fy
	w11 := fx * fy

	r := w00*float64(src.Pix[i00]) + w10*float64(src.Pix[i10]) + w01*float64(src.Pix[i01]) + w11*float64(src.Pix[i11])
	g := w00*float64(src.Pix[i00+1]) + w10*float64(src.Pix[i10+1]) + w01*float64(src.Pix[i01+1]) + w11*float64(src.Pix[i11+1])
	bl := w00*float64(src.Pix[i00+2]) + w10*float64(src.Pix[i10+2]) + w01*float64(src.Pix[i01+2]) + w11*float64(src.Pix[i11+2])
	return uint8(r + 0.5), uint8(g + 0.5), uint8(bl + 0.5)
}

var (
	uiFontOnce sync.Once
	uiFontFace font.Face
	uiFontMu   sync.Mutex
)

func getOverlayFont() font.Face {
	uiFontOnce.Do(func() {
		if f, err := opentype.Parse(assets.MontserratBoldTTF); err == nil {
			if fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 13, DPI: 72, Hinting: font.HintingFull}); err == nil {
				uiFontFace = fc
			}
		}
	})
	return uiFontFace
}

func drawReticleOverlay(img *image.RGBA, centerYaw, centerPitch, hfov, vfov float64) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// Subtle 4x4 grid lines (25%, 50%, 75%) so vision models can estimate normalized pixel coordinates accurately
	gridCol := color.RGBA{255, 255, 255, 70}
	for _, frac := range []float64{0.25, 0.5, 0.75} {
		x := int(float64(w) * frac)
		for y := 0; y < h; y += 3 {
			blendPixel(img, x, y, gridCol)
		}
		y := int(float64(h) * frac)
		for x := 0; x < w; x += 3 {
			blendPixel(img, x, y, gridCol)
		}
	}
	// Center crosshair
	cx, cy := w/2, h/2
	crossCol := color.RGBA{56, 189, 248, 200}
	for d := -12; d <= 12; d++ {
		blendPixel(img, cx+d, cy, crossCol)
		blendPixel(img, cx, cy+d, crossCol)
	}
	// Footer label showing center yaw/pitch/fov
	info := fmt.Sprintf("center=(yaw %.1f, pitch %.1f) fov=%.0fx%.0f", centerYaw, centerPitch, hfov, vfov)
	drawBannerText(img, info, 8, h-26)
}

func drawHotspotPin(img *image.RGBA, px, py float64, num int, label string) {
	cx, cy := int(math.Round(px)), int(math.Round(py))
	// Outer dark halo + cyan ring + orange core
	for dy := -13; dy <= 13; dy++ {
		for dx := -13; dx <= 13; dx++ {
			d := math.Hypot(float64(dx), float64(dy))
			if d <= 12.5 && d >= 9.0 {
				blendPixel(img, cx+dx, cy+dy, color.RGBA{15, 23, 42, 230})
			} else if d < 9.0 && d >= 5.5 {
				blendPixel(img, cx+dx, cy+dy, color.RGBA{56, 189, 248, 245})
			} else if d < 5.5 {
				blendPixel(img, cx+dx, cy+dy, color.RGBA{249, 115, 22, 250})
			}
		}
	}
	tag := fmt.Sprintf("#%d", num)
	if label != "" {
		if len(label) > 18 {
			label = label[:18]
		}
		tag = fmt.Sprintf("#%d %s", num, label)
	}
	drawBannerText(img, tag, cx+14, cy-10)
}

func drawBannerText(img *image.RGBA, text string, x, y int) {
	uiFontMu.Lock()
	defer uiFontMu.Unlock()
	face := getOverlayFont()
	if face == nil {
		return
	}
	adv := font.MeasureString(face, text).Ceil()
	bw := adv + 12
	bh := 20
	b := img.Bounds()
	if x+bw > b.Max.X-4 {
		x = b.Max.X - bw - 4
	}
	if x < 4 {
		x = 4
	}
	if y+bh > b.Max.Y-4 {
		y = b.Max.Y - bh - 4
	}
	if y < 4 {
		y = 4
	}
	for yy := y; yy < y+bh; yy++ {
		for xx := x; xx < x+bw; xx++ {
			blendPixel(img, xx, yy, color.RGBA{15, 23, 42, 195})
		}
	}
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(color.RGBA{248, 250, 252, 255}),
		Face: face,
		Dot:  fixed.P(x+6, y+15),
	}
	d.DrawString(text)
}

func blendPixel(img *image.RGBA, x, y int, src color.RGBA) {
	if !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	a := float64(src.A) / 255.0
	off := img.PixOffset(x, y)
	img.Pix[off] = uint8(float64(img.Pix[off])*(1-a) + float64(src.R)*a)
	img.Pix[off+1] = uint8(float64(img.Pix[off+1])*(1-a) + float64(src.G)*a)
	img.Pix[off+2] = uint8(float64(img.Pix[off+2])*(1-a) + float64(src.B)*a)
	img.Pix[off+3] = 255
}
