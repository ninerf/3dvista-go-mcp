package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/ai"
	"github.com/ninerf/3dvista-go-mcp/internal/audit"
	"github.com/ninerf/3dvista-go-mcp/internal/bridge"
	"github.com/ninerf/3dvista-go-mcp/internal/install"
	"github.com/ninerf/3dvista-go-mcp/internal/theme"
	"github.com/ninerf/3dvista-go-mcp/internal/toolchain"
	"github.com/ninerf/3dvista-go-mcp/internal/tour"
	"github.com/ninerf/3dvista-go-mcp/internal/vision360"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
	"github.com/ninerf/3dvista-go-mcp/internal/vts"
	"github.com/ninerf/3dvista-go-mcp/internal/winapi"
)

func makeSyntheticEquirectJPEG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / w),
				G: uint8((y * 255) / h),
				B: uint8(((x + y) * 127) / (w + h)),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write synthetic equirect: %v", err)
	}
}

func makeSmallPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 56, G: 189, B: 248, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

func TestInstallAndLZMALibrary(t *testing.T) {
	env := install.Detect("")
	if !env.Installed {
		t.Skip("3DVista Virtual Tour Pro not installed on this machine")
	}
	t.Logf("Detected 3DVista app=%s player=%s at %s (%d binaries, %d skins)", env.AppVersion, env.PlayerVersion, env.InstallDir, len(env.Binaries), len(env.Skins))
	if env.PlayerVersion == "" {
		t.Fatalf("expected non-empty PlayerVersion from tdvplayer.json")
	}
	if len(env.Binaries) < 10 {
		t.Fatalf("expected >=10 bundled binaries, got %d", len(env.Binaries))
	}
	if len(env.Skins) < 40 {
		t.Fatalf("expected >=40 bundled skins, got %d", len(env.Skins))
	}
	if len(install.FeatureCatalog()) != 11 {
		t.Fatalf("expected 11 top-level feature screens, got %d", len(install.FeatureCatalog()))
	}

	summary := env.LibrarySummary()
	total := 0
	for k, v := range summary {
		if m, ok := v.(map[string]any); ok {
			if c, ok := m["count"].(int); ok {
				total += c
				t.Logf("Library %s: %d items", k, c)
			}
		}
	}
	if total < 800 {
		t.Fatalf("expected >=800 LZMA library items across 4 catalogs, got %d", total)
	}

	// Search & load a real built-in hotspot definition.data via pure-Go LZMA1
	items, err := env.SearchLibrary(string(install.LibHotspotsPanoramas), "arrow", "", "", 5)
	if err != nil || len(items) == 0 {
		t.Fatalf("SearchLibrary arrow failed: err=%v count=%d", err, len(items))
	}
	def, assetsMap, err := env.LoadLibraryDefinition(install.LibHotspotsPanoramas, items[0].ID)
	if err != nil {
		t.Fatalf("LoadLibraryDefinition(%s) failed: %v", items[0].ID, err)
	}
	if len(def) == 0 {
		t.Fatalf("expected non-empty decompressed definition.data for %s", items[0].ID)
	}
	t.Logf("Decompressed built-in hotspot %s (%s): %d asset files", items[0].ID, items[0].Name, len(assetsMap))
}

func TestRealUserVTPsAndAutoFix(t *testing.T) {
	// 1. Self-contained CI test: build a .vtp with intentional one-way link + wrong playlist index, then AutoFix!
	{
		tmp := t.TempDir()
		imgA := filepath.Join(tmp, "room_a.jpg")
		imgB := filepath.Join(tmp, "room_b.jpg")
		makeSyntheticEquirectJPEG(t, imgA, 512, 256)
		makeSyntheticEquirectJPEG(t, imgB, 512, 256)
		vtpPath := filepath.Join(tmp, "broken_demo.vtp")

		p, err := vtp.CreateFromFootage(vtp.CreateTourOptions{
			TourName:   "CI Audit Demo",
			OutputPath: vtpPath,
			Scenes: []vtp.FootageSceneSpec{
				{Label: "Room A", SourcePath: imgA},
				{Label: "Room B", SourcePath: imgB},
			},
			Links: []vtp.LinkSpec{
				{From: "Room A", To: "Room B", Yaw: 20, Pitch: 0, Reciprocal: false},
			},
			DefaultHotspotPNG:  makeSmallPNGBytes(t),
			DefaultHotspotName: "Arrow.png",
		})
		if err != nil {
			t.Fatalf("CreateFromFootage: %v", err)
		}
		// Inject a playlist index drift in PanoramaBehaviour.sentences[] (exact 3DVista schema)
		scA, _ := p.FindScene("Room A")
		hsA := scA["overlays"].([]any)[0].(string)
		ovA := p.DefByRef(hsA)
		areaID := ovA["areas"].([]any)[0].(string)
		areaDef := p.DefByRef(areaID)
		behs := areaDef["behaviours"].([]any)
		b0 := behs[0].(map[string]any)
		b0["sentences"] = []any{"this.setPlayListSelectedIndex(this.mainPlayList, 99);"}

		if _, _, err := p.Save(vtpPath, false); err != nil {
			t.Fatalf("Save broken_demo.vtp: %v", err)
		}
		reloadedBroken, err := vtp.Load(vtpPath)
		if err != nil {
			t.Fatalf("Load broken_demo.vtp: %v", err)
		}
		audBefore := audit.AuditVTP(reloadedBroken, 5.0)
		if audBefore.OneWayLinkCount != 1 {
			t.Fatalf("expected 1 one-way link before autofix, got %d", audBefore.OneWayLinkCount)
		}
		fixRes := audit.AutoFixVTP(reloadedBroken, audit.AutoFixOptions{
			FixPlaylistIndices:    true,
			AddReciprocalLinks:    true,
			NormalizeHotspotStyle: true,
		})
		if fixRes.ReciprocalLinksAdded != 1 || fixRes.PlaylistIndicesFixed != 1 {
			t.Fatalf("expected AutoFix to add 1 reciprocal link and fix 1 playlist index, got %+v", fixRes)
		}
		if _, _, err := reloadedBroken.Save("", true); err != nil {
			t.Fatalf("Save fixed demo: %v", err)
		}
		fixedLoaded, _ := vtp.Load(vtpPath)
		audAfter := audit.AuditVTP(fixedLoaded, 5.0)
		if audAfter.OneWayLinkCount != 0 || audAfter.ErrorCount != 0 || audAfter.Score <= audBefore.Score {
			t.Fatalf("expected clean healthy tour after AutoFix, before=%d after=%d oneWay=%d errors=%d",
				audBefore.Score, audAfter.Score, audAfter.OneWayLinkCount, audAfter.ErrorCount)
		}
		t.Logf("Self-contained VTP AutoFix passed: score %d -> %d, oneWay %d -> %d",
			audBefore.Score, audAfter.Score, audBefore.OneWayLinkCount, audAfter.OneWayLinkCount)
	}

	// 2. Optional real-world local .vtp tours supplied via environment variables (read-only on originals!)
	lutStar := os.Getenv("TDV_TEST_VTP_PATH")
	iranMall := os.Getenv("TDV_TEST_PRELOAD_VTP_PATH")
	jober := os.Getenv("TDV_TEST_LARGE_VTP_PATH")

	if lutStar != "" {
		if _, err := os.Stat(lutStar); err == nil {
			proj, err := vtp.Load(lutStar)
			if err != nil {
				t.Fatalf("Load TDV_TEST_VTP_PATH (%s): %v", lutStar, err)
			}
			rep := proj.Inspect()
			t.Logf("Real VTP: %d scenes, %d defs, %d skin components, %d embedded assets (pool=%s)",
				len(rep.Scenes), rep.TotalDefinitions, len(rep.SkinComponents), rep.TotalAssets, rep.DefinitionsPool)
			if len(rep.Scenes) == 0 {
				t.Fatalf("expected scenes in %s", lutStar)
			}

			th := theme.ExtractFromVTP(proj)
			t.Logf("Extracted Theme: polarity=%s primary=%s accent=%s text=%s font=%s hfov=%.1f sampled=%v",
				th.Polarity, th.PrimaryHex, th.AccentHex, th.TextHex, th.FontFamily, th.MedianHotspotHFOV, th.AssetSampledHex)
			if th.PrimaryHex == "" || th.AccentHex == "" || th.DesignPrompt == "" {
				t.Fatalf("incomplete TourTheme extracted")
			}

			audBefore := audit.AuditVTP(proj, 5.0)
			t.Logf("Audit BEFORE: score=%d errors=%d warnings=%d infos=%d oneWay=%d edges=%d",
				audBefore.Score, audBefore.ErrorCount, audBefore.WarningCount, audBefore.InfoCount, audBefore.OneWayLinkCount, audBefore.EdgeCount)
			if !strings.Contains(audBefore.MermaidGraph, "flowchart LR") {
				t.Fatalf("expected Mermaid graph in audit report")
			}

			tmpVTP := filepath.Join(t.TempDir(), "copy.vtp")
			copyFile(t, lutStar, tmpVTP)
			cpProj, err := vtp.Load(tmpVTP)
			if err != nil {
				t.Fatalf("load copy: %v", err)
			}
			fixRes := audit.AutoFixVTP(cpProj, audit.AutoFixOptions{
				FixPlaylistIndices:    true,
				AddReciprocalLinks:    true,
				NormalizeHotspotStyle: true,
			})
			if _, _, err := cpProj.Save("", true); err != nil {
				t.Fatalf("save fixed copy: %v", err)
			}
			reloaded, err := vtp.Load(tmpVTP)
			if err != nil {
				t.Fatalf("reload fixed copy: %v", err)
			}
			audAfter := audit.AuditVTP(reloaded, 5.0)
			t.Logf("Audit AFTER AutoFix (added=%d playlistFixed=%d hfovNorm=%d): score=%d oneWay=%d",
				fixRes.ReciprocalLinksAdded, fixRes.PlaylistIndicesFixed, fixRes.HotspotsNormalized, audAfter.Score, audAfter.OneWayLinkCount)
			if audAfter.OneWayLinkCount >= audBefore.OneWayLinkCount && audBefore.OneWayLinkCount > 0 {
				t.Fatalf("expected AutoFixVTP to reduce one-way edges (%d -> %d)", audBefore.OneWayLinkCount, audAfter.OneWayLinkCount)
			}
		}
	}

	if iranMall != "" {
		if _, err := os.Stat(iranMall); err == nil {
			proj, err := vtp.Load(iranMall)
			if err != nil {
				t.Fatalf("Load TDV_TEST_PRELOAD_VTP_PATH: %v", err)
			}
			rep := proj.Inspect()
			t.Logf("Preload VTP (pool=%s): %d scenes, %d defs", rep.DefinitionsPool, len(rep.Scenes), rep.TotalDefinitions)
			if len(rep.Scenes) == 0 {
				t.Fatalf("expected non-zero scenes from preloadPlayer.definitions layout")
			}
		}
	}

	if jober != "" {
		if _, err := os.Stat(jober); err == nil {
			start := time.Now()
			proj, err := vtp.Load(jober)
			if err != nil {
				t.Fatalf("Load TDV_TEST_LARGE_VTP_PATH: %v", err)
			}
			aud := audit.AuditVTP(proj, 5.0)
			t.Logf("Large VTP loaded + audited in %v: scenes=%d edges=%d oneWay=%d score=%d",
				time.Since(start), aud.SceneCount, aud.EdgeCount, aud.OneWayLinkCount, aud.Score)
			if aud.SceneCount == 0 {
				t.Fatalf("expected scenes in %s", jober)
			}
		}
	}
}

func TestVision360MathAndRealPanorama(t *testing.T) {
	// Test exact round-trip accuracy of PixelToYawPitch <-> YawPitchToPixel
	cases := []struct {
		cy, cp, hfov float64
		px, py       float64
	}{
		{0, 0, 90, 400, 270},
		{0, 0, 90, 560, 190},
		{90, 15, 100, 220, 380},
		{-135, -25, 80, 610, 140},
	}
	for _, tc := range cases {
		yaw, pitch := vision360.PixelToYawPitch(tc.px, tc.py, 800, 540, tc.cy, tc.cp, tc.hfov)
		rx, ry, vis := vision360.YawPitchToPixel(yaw, pitch, tc.cy, tc.cp, tc.hfov, 800, 540)
		if !vis {
			t.Fatalf("expected point visible for case %+v", tc)
		}
		if math.Abs(rx-tc.px) > 0.25 || math.Abs(ry-tc.py) > 0.25 {
			t.Fatalf("pixel round-trip error too large: got (%.2f,%.2f), want (%.2f,%.2f)", rx, ry, tc.px, tc.py)
		}
		ryaw, rpitch := vision360.PixelToYawPitch(rx, ry, 800, 540, tc.cy, tc.cp, tc.hfov)
		angErr := vision360.AngularDistanceDeg(yaw, pitch, ryaw, rpitch)
		if angErr > 0.05 {
			t.Fatalf("angular round-trip error %.4f deg > 0.05 deg", angErr)
		}
	}

	// Test optional real 360° panorama if TDV_TEST_PANO_PATH is set (fallback to synthetic equirect)
	panoPath := os.Getenv("TDV_TEST_PANO_PATH")
	if panoPath == "" {
		panoPath = filepath.Join(t.TempDir(), "synthetic_360.jpg")
		makeSyntheticEquirectJPEG(t, panoPath, 1024, 512)
	} else if _, err := os.Stat(panoPath); err != nil {
		panoPath = filepath.Join(t.TempDir(), "synthetic_360.jpg")
		makeSyntheticEquirectJPEG(t, panoPath, 1024, 512)
	}

	start := time.Now()
	src, err := vision360.LoadEquirectImage(panoPath)
	if err != nil {
		t.Fatalf("LoadEquirectImage: %v", err)
	}
	markers := []vision360.HotspotMarker{
		{ID: "hs1", Label: "-> Lobby Exit", Yaw: 12.5, Pitch: -4.0},
	}
	_, rectRes := vision360.ProjectRectilinear(src, 0, 0, 90, 800, 540, true, markers)
	if len(rectRes.ImageBytes) < 1000 || rectRes.ImageBytes[0] != 0xFF || rectRes.ImageBytes[1] != 0xD8 {
		t.Fatalf("expected valid JPEG from ProjectRectilinear, got %d bytes", len(rectRes.ImageBytes))
	}
	if len(rectRes.VisibleMarkers) != 1 {
		t.Fatalf("expected 1 visible marker in front view, got %d", len(rectRes.VisibleMarkers))
	}

	sheetBytes, meta := vision360.RenderOverviewSheet(src, 360, 240, markers)
	if len(sheetBytes) < 2000 || sheetBytes[0] != 0xFF || sheetBytes[1] != 0xD8 {
		t.Fatalf("expected valid JPEG from RenderOverviewSheet, got %d bytes", len(sheetBytes))
	}
	t.Logf("360° projection + 6-view sheet on %s (%dx%d) completed in %v (sheet=%dx%d)",
		filepath.Base(panoPath), src.Bounds().Dx(), src.Bounds().Dy(), time.Since(start), meta["sheet_width"], meta["sheet_height"])
}

func TestEndToEndCreateTourFromFootage(t *testing.T) {
	tmp := t.TempDir()
	img1 := filepath.Join(tmp, "01_Lobby.jpg")
	img2 := filepath.Join(tmp, "02_Terrace.jpg")
	makeSyntheticEquirectJPEG(t, img1, 1024, 512)
	makeSyntheticEquirectJPEG(t, img2, 1024, 512)

	capPath := filepath.Join(tmp, "tripod_cap.png")
	_ = os.WriteFile(capPath, makeSmallPNGBytes(t), 0o644)

	outVTP := filepath.Join(tmp, "EndToEnd_Tour.vtp")
	proj, err := vtp.CreateFromFootage(vtp.CreateTourOptions{
		TourName:   "EndToEnd Demo Hotel",
		OutputPath: outVTP,
		Scenes: []vtp.FootageSceneSpec{
			{Label: "Lobby", SourcePath: img1, InitialYaw: 10, InitialPitch: 0},
			{Label: "Terrace", SourcePath: img2, InitialYaw: -20, InitialPitch: 5},
		},
		Links: []vtp.LinkSpec{
			{From: "Lobby", To: "Terrace", Yaw: 25, Pitch: -8, Label: "To Terrace", Reciprocal: true},
		},
		Enable3DTransitions: true,
		TripodCapPNG:        capPath,
		DefaultHotspotPNG:   makeSmallPNGBytes(t),
		DefaultHotspotName:  "Arrow.png",
		PublishWeb:          true,
	})
	if err != nil {
		t.Fatalf("CreateFromFootage: %v", err)
	}

	// Exercise additional full 3DVista feature CRUD
	if _, err := proj.AddEffect("Lobby", "lensFlare", 45, 30, 0.7); err != nil {
		t.Fatalf("AddEffect: %v", err)
	}
	if _, err := proj.AddAudio("Lobby", "ambient.mp3", "Lobby Music", false, 0, 0, 120, true, true); err != nil {
		t.Fatalf("AddAudio: %v", err)
	}
	if _, err := proj.SetSkinButton(vtp.SkinButtonParams{
		Name:         "Fullscreen",
		ActionType:   "mediaControl",
		MediaControl: "fullscreen",
		IconPNGBytes: makeSmallPNGBytes(t),
	}); err != nil {
		t.Fatalf("SetSkinButton: %v", err)
	}
	fpID, err := proj.AddFloorPlan("Ground Floor", img1, "en")
	if err != nil {
		t.Fatalf("AddFloorPlan: %v", err)
	}
	if _, err := proj.AddFloorPlanPin(fpID, "Lobby", 30, 50, 10, "Lobby Pin", "en"); err != nil {
		t.Fatalf("AddFloorPlanPin: %v", err)
	}
	if _, err := proj.AddModel3D("Hero Splat", "model.ply", "gaussian", "orbit", "en"); err != nil {
		t.Fatalf("AddModel3D: %v", err)
	}
	if _, err := proj.AddVideo360(vtp.AddVideo360Params{Label: "Lobby Flythrough", SourcePath: "fly.mp4", Language: "en"}); err != nil {
		t.Fatalf("AddVideo360: %v", err)
	}
	proj.ConfigureTour(map[string]any{"tourName": "EndToEnd Demo Hotel v2", "gyroscopeEnabled": true, "gazeModeEnabled": true})

	saved, _, err := proj.Save(outVTP, false)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := vtp.Load(saved)
	if err != nil {
		t.Fatalf("Reload saved .vtp: %v", err)
	}
	rep := reloaded.Inspect()
	if len(rep.Scenes) < 2 {
		t.Fatalf("expected >=2 panoramas, got %d", len(rep.Scenes))
	}
	aud := audit.AuditVTP(reloaded, 5.0)
	t.Logf("Created end-to-end tour: scenes=%d edges=%d score=%d errors=%d warnings=%d",
		aud.SceneCount, aud.EdgeCount, aud.Score, aud.ErrorCount, aud.WarningCount)
	if aud.ErrorCount != 0 || aud.Score < 95 {
		t.Fatalf("expected healthy newly created tour (errors=0, score>=95), got errors=%d score=%d issues=%+v",
			aud.ErrorCount, aud.Score, aud.Issues)
	}
}

func TestVTSEngineBothFormats(t *testing.T) {
	env := install.Detect("")
	if env.Installed {
		skMod, err := vts.Load(env.ResolveSkinPath("3DEcommerceProduct1"))
		if err != nil {
			t.Fatalf("load 3DEcommerceProduct1.vts: %v", err)
		}
		if skMod.Format != "definitions" {
			t.Fatalf("expected definitions format, got %s", skMod.Format)
		}

		skLeg, err := vts.Load(env.ResolveSkinPath("bottomThumbnail"))
		if err != nil {
			t.Fatalf("load bottomThumbnail.vts: %v", err)
		}
		if skLeg.Format != "inline-children" {
			t.Fatalf("expected inline-children format for bottomThumbnail.vts, got %s", skLeg.Format)
		}
		t.Logf("Verified both VTS formats: 3DEcommerceProduct1 (%d comps) & bottomThumbnail (%d comps)",
			skMod.Inspect().ComponentCount, skLeg.Inspect().ComponentCount)
	}

	// Create, validate, patch, diff
	tmp := t.TempDir()
	sk1 := vts.CreateModernSkin(vts.CreateSkinOptions{
		Title:        "Neon Glass",
		PrimaryHex:   "#0F172A",
		AccentHex:    "#38BDF8",
		TextHex:      "#F8FAFC",
		IncludeFonts: true,
	})
	p1, err := sk1.Save(filepath.Join(tmp, "skin1.vts"))
	if err != nil {
		t.Fatalf("save skin1: %v", err)
	}
	val := sk1.Validate()
	if !val.Valid || len(val.Errors) > 0 {
		t.Fatalf("created modern skin failed validation: %+v", val)
	}

	sk2, err := vts.Load(p1)
	if err != nil {
		t.Fatalf("reload skin1: %v", err)
	}
	rad := 20.0
	changes := sk2.PatchStyle("#1E1B4B", "#F59E0B", "#FFFFFF", "Inter", &rad)
	if changes == 0 {
		t.Fatalf("expected PatchStyle to modify fields")
	}
	diff := vts.Diff(sk1, sk2)
	changed, _ := diff["changed_components"].([]string)
	if len(changed) == 0 {
		t.Fatalf("expected Diff to report changed components, got %+v", diff)
	}
}

func TestAIButtonGeneratorMultiProvider(t *testing.T) {
	tmp := t.TempDir()
	th := theme.TourTheme{
		Title:             "Lut Star Boutique",
		Polarity:          "dark",
		PrimaryHex:        "#1E293B",
		AccentHex:         "#F59E0B",
		TextHex:           "#F8FAFC",
		FontFamily:        "Montserrat",
		BorderRadius:      14,
		BackgroundOpacity: 0.9,
		ButtonStyle:       "glass",
		DesignPrompt:      "Warm desert gold accent #F59E0B on slate #1E293B glass.",
	}

	// 1. Local SDF+Montserrat renderer
	locRes, err := ai.GenerateSceneAwareButton(context.Background(), ai.GenerateButtonRequest{
		PlaceDescription: "Luxury Pool Terrace",
		ButtonPurpose:    "navigation",
		CustomLabel:      "Pool Deck",
		TourTheme:        th,
		OutputDir:        tmp,
		FileStem:         "pool_btn",
		Provider:         ai.ProviderConfig{Provider: "local"},
	})
	if err != nil {
		t.Fatalf("local button gen failed: %v", err)
	}
	if len(locRes.NormalPNG) < 200 || !bytes.HasPrefix(locRes.NormalPNG, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("expected valid PNG header from local button renderer")
	}
	if _, err := os.Stat(locRes.HoverPath); err != nil {
		t.Fatalf("expected hover PNG saved at %s: %v", locRes.HoverPath, err)
	}

	// 2. Mock OpenAI (both chat/completions vision + images/generations)
	samplePNG := makeSmallPNGBytes(t)
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{
					map[string]any{
						"message": map[string]any{
							"content": `{"place_summary":"Grand marble hotel lobby","label":"Main Lobby","tooltip":"Enter Main Lobby","icon":"home","bg_hex":"#1E293B","accent_hex":"#F59E0B","text_hex":"#F8FAFC","style":"glass","image_prompt":"minimalist gold lobby icon"}`,
						},
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/images/generations"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{"b64_json": base64.StdEncoding.EncodeToString(samplePNG)},
				},
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockOpenAI.Close()

	// Vision LLM + SDF Renderer mode
	gptRes, err := ai.GenerateSceneAwareButton(context.Background(), ai.GenerateButtonRequest{
		PlaceDescription: "Hotel Entrance",
		ButtonPurpose:    "navigation",
		SceneCropJPEG:    []byte{0xFF, 0xD8, 0xFF, 0xD9},
		TourTheme:        th,
		Provider: ai.ProviderConfig{
			Provider: "openai",
			Model:    "gpt-4o",
			BaseURL:  mockOpenAI.URL,
			APIKey:   "test-key",
		},
	})
	if err != nil {
		t.Fatalf("mock OpenAI vision gen failed: %v", err)
	}
	if gptRes.Mode != "vision_llm+renderer" || gptRes.Spec.Label != "Main Lobby" || gptRes.Spec.Icon != "home" {
		t.Fatalf("unexpected OpenAI vision result: %+v", gptRes)
	}

	// OpenAI Image Gen mode
	imgRes, err := ai.GenerateSceneAwareButton(context.Background(), ai.GenerateButtonRequest{
		PlaceDescription: "Hotel Entrance",
		TourTheme:        th,
		Provider: ai.ProviderConfig{
			Provider:    "openai",
			Model:       "gpt-4o",
			ImageModel:  "gpt-image-1",
			BaseURL:     mockOpenAI.URL,
			APIKey:      "test-key",
			UseImageGen: true,
		},
	})
	if err != nil {
		t.Fatalf("mock OpenAI image_gen failed: %v", err)
	}
	if imgRes.Mode != "image_gen" || !bytes.Equal(imgRes.NormalPNG, samplePNG) {
		t.Fatalf("expected image_gen PNG bytes from mock OpenAI, got mode=%s len=%d", imgRes.Mode, len(imgRes.NormalPNG))
	}

	// 3. Mock Google Gemini vision endpoint
	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []any{
				map[string]any{
					"content": map[string]any{
						"parts": []any{
							map[string]any{"text": `{"place_summary":"Rooftop coffee lounge","label":"Sky Cafe","tooltip":"Visit Sky Cafe","icon":"cafe","bg_hex":"#1E293B","accent_hex":"#F59E0B","text_hex":"#F8FAFC","style":"pill"}`},
						},
					},
				},
			},
		})
	}))
	defer mockGemini.Close()

	gemRes, err := ai.GenerateSceneAwareButton(context.Background(), ai.GenerateButtonRequest{
		PlaceDescription: "Coffee shop",
		SceneCropJPEG:    []byte{0xFF, 0xD8, 0xFF, 0xD9},
		TourTheme:        th,
		Provider: ai.ProviderConfig{
			Provider: "gemini",
			Model:    "gemini-2.5-flash",
			BaseURL:  mockGemini.URL,
			APIKey:   "test-gem-key",
		},
	})
	if err != nil {
		t.Fatalf("mock Gemini failed: %v", err)
	}
	if gemRes.ProviderUsed != "gemini" || gemRes.Spec.Icon != "cafe" || gemRes.Spec.Label != "Sky Cafe" {
		t.Fatalf("unexpected Gemini result: %+v", gemRes)
	}
}

func TestExportPreviewBridgeToolchainWinAPI(t *testing.T) {
	// 1. Analyze optional HTML5 export if TDV_TEST_EXPORT_DIR is set
	if exportDir := os.Getenv("TDV_TEST_EXPORT_DIR"); exportDir != "" {
		if _, err := os.Stat(exportDir); err == nil {
			sum, err := tour.AnalyzeExport(exportDir)
			if err != nil {
				t.Fatalf("AnalyzeExport %s: %v", exportDir, err)
			}
			t.Logf("Real HTML5 export: index=%s player=%s scenes=%d media=%d skin=%d",
				sum.IndexFile, sum.PlayerVersion, sum.SceneCount, sum.MediaFileCount, sum.SkinFileCount)
		}
	}

	// 2. Test idempotent injection + recipe + WebFrame widget + preview HTTP server
	expDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(expDir, "index.htm"), []byte("<html><head><title>Test</title></head><body><h1>Tour</h1></body></html>"), 0o644)

	if _, err := tour.InjectBridgeAndSkin(expDir, "ws://127.0.0.1:8765/ws", true); err != nil {
		t.Fatalf("InjectBridgeAndSkin #1: %v", err)
	}
	if _, err := tour.InjectBridgeAndSkin(expDir, "ws://127.0.0.1:8765/ws", true); err != nil {
		t.Fatalf("InjectBridgeAndSkin #2: %v", err)
	}
	htmlBytes, _ := os.ReadFile(filepath.Join(expDir, "index.htm"))
	if strings.Count(string(htmlBytes), "TDV-GO-MCP-INJECT-START") != 1 {
		t.Fatalf("expected idempotent single injection marker block")
	}

	if _, err := tour.ApplyPostExportRecipe(expDir, []tour.RecipeStep{
		{Type: "inject_head", Content: `<meta name="author" content="3dvista-go-mcp">`},
	}); err != nil {
		t.Fatalf("ApplyPostExportRecipe: %v", err)
	}

	widgetPath, err := tour.GenerateWebFrameWidget(filepath.Join(expDir, "widget.html"), "Suite Info", "<p>King Suite</p>", "#0F172A", "#38BDF8", "#F8FAFC", "Montserrat")
	if err != nil || widgetPath == "" {
		t.Fatalf("GenerateWebFrameWidget: %v", err)
	}

	ps := tour.NewPreviewServer()
	defer ps.Stop("all")
	info, err := ps.Start(expDir, 0)
	if err != nil {
		t.Fatalf("PreviewServer.Start: %v", err)
	}
	resp, err := http.Get(info["url"].(string))
	if err != nil {
		t.Fatalf("GET preview URL: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" || resp.Header.Get("Cross-Origin-Embedder-Policy") != "require-corp" {
		t.Fatalf("missing COOP/COEP headers for Gaussian Splatting/WebXR")
	}

	// 3. Test live WebSocket TDVH Hub RPC round-trip
	hub := bridge.NewHub()
	defer hub.Stop()
	wsURL, err := hub.Start(0)
	if err != nil {
		t.Fatalf("Hub.Start: %v", err)
	}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial WS hub: %v", err)
	}
	defer conn.Close()
	_ = conn.WriteJSON(map[string]any{"type": "hello", "url": "http://localhost/index.htm", "title": "Mock Tour"})

	// Browser mock listener responding to RPC
	go func() {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var req map[string]any
		_ = json.Unmarshal(data, &req)
		_ = conn.WriteJSON(map[string]any{
			"type":   "response",
			"id":     req["id"],
			"ok":     true,
			"result": map[string]any{"currentPanorama": "Lobby", "yaw": 42.5},
		})
	}()

	time.Sleep(80 * time.Millisecond)
	rpcRes, err := hub.Call(context.Background(), "", "status", nil)
	if err != nil {
		t.Fatalf("Hub.Call: %v", err)
	}
	m, _ := rpcRes.(map[string]any)
	if m["currentPanorama"] != "Lobby" {
		t.Fatalf("unexpected RPC response: %+v", rpcRes)
	}

	// 4. Test pure-Go binary GLB analyzer
	glbPath := filepath.Join(t.TempDir(), "cube.glb")
	gltfJSON := `{"asset":{"version":"2.0","generator":"test"},"scenes":[{}],"nodes":[{}],"accessors":[{"count":24}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}]}`
	for len(gltfJSON)%4 != 0 {
		gltfJSON += " "
	}
	var glb bytes.Buffer
	glb.WriteString("glTF")
	_ = binary.Write(&glb, binary.LittleEndian, uint32(2))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(20+len(gltfJSON)))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(gltfJSON)))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x4E4F534A))
	glb.WriteString(gltfJSON)
	_ = os.WriteFile(glbPath, glb.Bytes(), 0o644)

	glbRep, err := toolchain.AnalyzeGLTF(glbPath)
	if err != nil {
		t.Fatalf("AnalyzeGLTF: %v", err)
	}
	if glbRep.Format != "glb" || glbRep.TotalVertices != 24 || glbRep.MeshCount != 1 {
		t.Fatalf("unexpected GLB analysis: %+v", glbRep)
	}

	// 5. Test pure-Go Win32 status API (non-Windows returns unsupported cleanly)
	st, err := winapi.Get3DVistaStatus()
	if runtime.GOOS == "windows" {
		if err != nil {
			t.Fatalf("winapi.Get3DVistaStatus: %v", err)
		}
		t.Logf("Win32 3DVista status: running=%v pids=%v windows=%d", st.Running, st.PIDs, len(st.Windows))
	} else if err == nil {
		t.Fatalf("expected non-Windows error from Get3DVistaStatus")
	}
}

func resolveCompiledBinaryForTest(t *testing.T) string {
	t.Helper()
	binName := "3dvista-go-mcp"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	candidate, err := filepath.Abs(filepath.Join("..", "..", binName))
	if err == nil {
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate
		}
	}
	built := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", built, "../../cmd/3dvista-go-mcp")
	if out, berr := cmd.CombinedOutput(); berr != nil {
		t.Fatalf("go build compiled server for test failed: %v\n%s", berr, string(out))
	}
	return built
}

func TestSubscriptionHostDesignAndSVG(t *testing.T) {
	env := install.Detect("")
	magickPath, _ := env.Binary("magick")
	tmp := t.TempDir()

	th := theme.TourTheme{
		Title:             "Desert Oasis",
		Polarity:          "dark",
		PrimaryHex:        "#0065CD",
		AccentHex:         "#F59E0B",
		TextHex:           "#FFFFFF",
		BorderRadius:      14,
		BackgroundOpacity: 0.9,
		ButtonStyle:       "glass",
	}

	customSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 72" width="240" height="72">
  <rect x="2" y="2" width="236" height="68" rx="14" fill="#0065CD" fill-opacity="0.90" stroke="#F59E0B" stroke-width="2.5"/>
  <circle cx="36" cy="36" r="14" fill="#F59E0B"/>
  <path d="M31 36 L41 36 M37 31 L42 36 L37 41" stroke="#0065CD" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" fill="none"/>
  <text x="64" y="42" fill="#FFFFFF" font-family="Arial, sans-serif" font-size="20" font-weight="bold">Main Lobby</text>
</svg>`

	res, err := ai.GenerateSceneAwareButton(context.Background(), ai.GenerateButtonRequest{
		PlaceDescription: "Hotel Main Lobby",
		ButtonPurpose:    "navigation",
		TourTheme:        th,
		Width:            240,
		Height:           72,
		OutputDir:        tmp,
		FileStem:         "lobby_custom",
		SpecOverride: &ai.ButtonDesignSpec{
			Label:     "Main Lobby",
			Tooltip:   "Enter Main Lobby",
			Icon:      "door",
			BgHex:     "#0065CD",
			AccentHex: "#F59E0B",
			TextHex:   "#FFFFFF",
			Style:     "glass",
		},
		CustomSVG:  customSVG,
		MagickPath: magickPath,
		Provider:   ai.ProviderConfig{Provider: "host"},
	})
	if err != nil {
		t.Fatalf("GenerateSceneAwareButton host+svg failed: %v", err)
	}
	if res.ProviderUsed != "host" {
		t.Fatalf("expected provider_used='host', got %q", res.ProviderUsed)
	}
	if magickPath != "" && res.Mode != "host_subscription+svg" {
		t.Fatalf("expected mode='host_subscription+svg' with magick.exe at %s, got %q (notes=%s)", magickPath, res.Mode, res.Notes)
	}
	for _, b := range [][]byte{res.NormalPNG, res.HoverPNG, res.PressedPNG} {
		if !bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}) {
			t.Fatalf("expected valid PNG output for all button states")
		}
	}
	if _, err := os.Stat(res.NormalPath); err != nil {
		t.Fatalf("expected saved PNG at %s: %v", res.NormalPath, err)
	}
	t.Logf("Zero-API-Key Host+SVG button mode=%s len(normal)=%d len(hover)=%d len(pressed)=%d",
		res.Mode, len(res.NormalPNG), len(res.HoverPNG), len(res.PressedPNG))
}

func TestSubscriptionCLIDetection(t *testing.T) {
	st := ai.DetectSubscriptionProviders()
	if len(st.ZeroAPIKeyModes) < 5 {
		t.Fatalf("expected >=5 zero-API-key modes listed, got %+v", st.ZeroAPIKeyModes)
	}
	t.Logf("Subscription CLI detection: codex=%v claude=%v gemini=%v apiKeys=%v",
		st.HasCodexCLI, st.HasClaudeCLI, st.HasGeminiCLI, st.APIKeysPresent)
}

func TestMCPSamplingZeroAPIKey(t *testing.T) {
	exePath := resolveCompiledBinaryForTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var sawPrompt bool
	var sawCropImage bool

	client := mcp.NewClient(&mcp.Implementation{Name: "sub-sampling-client", Version: "1.0.0"}, &mcp.ClientOptions{
		CreateMessageHandler: func(ctx context.Context, req *mcp.CreateMessageRequest) (*mcp.CreateMessageResult, error) {
			for _, m := range req.Params.Messages {
				if tc, ok := m.Content.(*mcp.TextContent); ok && strings.Contains(tc.Text, "3DVista") {
					sawPrompt = true
				}
				if ic, ok := m.Content.(*mcp.ImageContent); ok && ic.MIMEType == "image/jpeg" && len(ic.Data) > 100 {
					sawCropImage = true
				}
			}
			return &mcp.CreateMessageResult{
				Model: "client-subscription-llm",
				Role:  "assistant",
				Content: &mcp.TextContent{
					Text: `{"place_summary":"Bright marble reception","label":"Reception","tooltip":"Go to Reception","icon":"home","bg_hex":"#0F172A","accent_hex":"#38BDF8","text_hex":"#F8FAFC","style":"glass"}`,
				},
			}, nil
		},
	})

	session, err := client.Connect(ctx, &mcp.CommandTransport{
		Command: exec.Command(exePath),
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatalf("MCP stdio Connect failed: %v", err)
	}
	defer session.Close()

	tmpImg := filepath.Join(t.TempDir(), "sampling_pano.jpg")
	makeSyntheticEquirectJPEG(t, tmpImg, 1024, 512)

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "ai_generate_button",
		Arguments: map[string]any{
			"image_path":        tmpImg,
			"yaw":               15,
			"pitch":             0,
			"place_description": "Hotel Lobby",
			"provider":          "mcp-sampling",
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("ai_generate_button (mcp-sampling) failed: err=%v res=%+v", err, res)
	}
	var jsonText string
	var gotPNG bool
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			jsonText = tc.Text
		}
		if ic, ok := c.(*mcp.ImageContent); ok && ic.MIMEType == "image/png" && bytes.HasPrefix(ic.Data, []byte{0x89, 'P', 'N', 'G'}) {
			gotPNG = true
		}
	}
	if !sawPrompt || !sawCropImage {
		t.Fatalf("expected MCP sampling handler to receive prompt (%v) and 360° JPEG crop (%v); response=%s", sawPrompt, sawCropImage, jsonText)
	}
	if !gotPNG {
		t.Fatalf("expected valid PNG ImageContent back from mcp-sampling tool call")
	}
	if !strings.Contains(jsonText, `"provider_used": "mcp-sampling"`) || !strings.Contains(jsonText, `"Reception"`) {
		t.Fatalf("expected mcp-sampling provider & sampled label in response: %s", jsonText)
	}
}

func TestMCPStdioEndToEndCompiledBinary(t *testing.T) {
	exePath := resolveCompiledBinaryForTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{
		Command: exec.Command(exePath),
	}, nil)
	if err != nil {
		t.Fatalf("MCP stdio Connect failed: %v", err)
	}
	defer session.Close()

	// 1. Verify all 47 tools
	toolsRes, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	t.Logf("MCP stdio server exposes %d tools", len(toolsRes.Tools))
	if len(toolsRes.Tools) != 47 {
		var names []string
		for _, tl := range toolsRes.Tools {
			names = append(names, tl.Name)
		}
		t.Fatalf("expected 47 MCP tools, got %d: %v", len(toolsRes.Tools), names)
	}

	// 2. Verify all 6 resources and read feature catalog
	resList, err := session.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if len(resList.Resources) != 6 {
		t.Fatalf("expected 6 MCP resources, got %d", len(resList.Resources))
	}
	readRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "tdvista://features/catalog"})
	if err != nil || len(readRes.Contents) == 0 || !strings.Contains(readRes.Contents[0].Text, "gaussian") {
		t.Fatalf("ReadResource tdvista://features/catalog failed: err=%v", err)
	}

	// 3. Verify all 3 prompts
	promptsRes, err := session.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	if len(promptsRes.Prompts) != 3 {
		t.Fatalf("expected 3 MCP prompts, got %d", len(promptsRes.Prompts))
	}

	// 4. Live tool call: install_status
	callInst, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "install_status"})
	if err != nil || callInst.IsError || len(callInst.Content) == 0 {
		t.Fatalf("install_status call failed: err=%v res=%+v", err, callInst)
	}

	// 5. Live tool call: vision_inspect_360 returning ImageContent over real stdio JSON-RPC!
	tmpImg := filepath.Join(t.TempDir(), "pano_stdio.jpg")
	makeSyntheticEquirectJPEG(t, tmpImg, 1024, 512)
	callVis, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "vision_inspect_360",
		Arguments: map[string]any{
			"image_path": tmpImg,
			"yaw":        45,
			"pitch":      0,
			"hfov":       90,
			"width":      400,
			"height":     260,
		},
	})
	if err != nil || callVis.IsError {
		t.Fatalf("vision_inspect_360 failed: err=%v res=%+v", err, callVis)
	}
	gotJPEG := false
	for _, c := range callVis.Content {
		if ic, ok := c.(*mcp.ImageContent); ok && ic.MIMEType == "image/jpeg" && len(ic.Data) > 500 && ic.Data[0] == 0xFF && ic.Data[1] == 0xD8 {
			gotJPEG = true
		}
	}
	if !gotJPEG {
		t.Fatalf("expected valid decoded JPEG ImageContent from vision_inspect_360 over stdio")
	}

	// 6. Live tool call: ai_generate_button returning PNG ImageContent over stdio!
	callBtn, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "ai_generate_button",
		Arguments: map[string]any{
			"place_description": "Rooftop Pool Bar",
			"button_purpose":    "navigation",
			"custom_label":      "Pool Bar",
			"provider":          "local",
		},
	})
	if err != nil || callBtn.IsError {
		t.Fatalf("ai_generate_button failed: err=%v res=%+v", err, callBtn)
	}
	gotPNG := false
	for _, c := range callBtn.Content {
		if ic, ok := c.(*mcp.ImageContent); ok && ic.MIMEType == "image/png" && bytes.HasPrefix(ic.Data, []byte{0x89, 'P', 'N', 'G'}) {
			gotPNG = true
		}
	}
	if !gotPNG {
		t.Fatalf("expected valid decoded PNG ImageContent from ai_generate_button over stdio")
	}

	// 7. Live tool call: app_status (pure-Go Win32 API; expects error on non-Windows hosts)
	callApp, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "app_status"})
	if err != nil {
		t.Fatalf("app_status RPC failed: err=%v", err)
	}
	if runtime.GOOS == "windows" && callApp.IsError {
		t.Fatalf("app_status failed on Windows: res=%+v", callApp)
	}
	if runtime.GOOS != "windows" && !callApp.IsError {
		t.Fatalf("expected non-Windows error from app_status on %s", runtime.GOOS)
	}
}
