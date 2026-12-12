package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/vision360"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
)

func (a *App) registerVisionTools(srv *mcp.Server) {
	type inspect360In struct {
		ImagePath        string  `json:"image_path,omitempty" jsonschema:"Path to a 360° equirectangular photo (.jpg/.png) or 360° video (.mp4/.mov)"`
		VTPPath          string  `json:"vtp_path,omitempty" jsonschema:"Alternative: path to a .vtp project to inspect one of its scenes with existing hotspots overlaid"`
		Scene            string  `json:"scene,omitempty" jsonschema:"Scene label or ID inside vtp_path (required when vtp_path is provided)"`
		Yaw              float64 `json:"yaw" jsonschema:"Center yaw angle in degrees (-180..180, 0=front, +90=right, -90=left, 180=back)"`
		Pitch            float64 `json:"pitch" jsonschema:"Center pitch angle in degrees (-90..+90, 0=horizon, +90=up, -90=down)"`
		HFOV             float64 `json:"hfov,omitempty" jsonschema:"Horizontal field of view in degrees (default 90)"`
		Width            int     `json:"width,omitempty" jsonschema:"Output image width in pixels (default 800)"`
		Height           int     `json:"height,omitempty" jsonschema:"Output image height in pixels (default 540)"`
		DrawGrid         *bool   `json:"draw_grid,omitempty" jsonschema:"Draw compass reticle & 25/50/75% coordinate grid (default true)"`
		OverlayHotspots  *bool   `json:"overlay_hotspots,omitempty" jsonschema:"When inspecting a .vtp scene, draw existing hotspot pins onto the view (default true)"`
		VideoTimestamp   float64 `json:"video_timestamp,omitempty" jsonschema:"Timestamp in seconds if inspecting a 360° video (default 1.0)"`
		SaveToPath       string  `json:"save_to_path,omitempty" jsonschema:"Optional file path to also save the rendered rectilinear JPEG"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vision_inspect_360",
		Description: "Extract a crisp, distortion-free rectilinear view from a 360° panorama photo, 360° video frame, or .vtp scene at any (yaw, pitch, hfov) with optional compass grid & existing hotspot markers. Returns the image directly as ImageContent so AI vision models can see the room and locate doorways/objects.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in inspect360In) (*mcp.CallToolResult, any, error) {
		imgPath, markers, sceneMeta, cleanup, err := a.resolve360Target(ctx, in.ImagePath, in.VTPPath, in.Scene, in.OverlayHotspots == nil || *in.OverlayHotspots, in.VideoTimestamp)
		if err != nil {
			return nil, nil, err
		}
		if cleanup != nil {
			defer cleanup()
		}

		src, err := vision360.LoadEquirectImage(imgPath)
		if err != nil {
			return nil, nil, err
		}
		drawGrid := in.DrawGrid == nil || *in.DrawGrid
		_, res := vision360.ProjectRectilinear(src, in.Yaw, in.Pitch, in.HFOV, in.Width, in.Height, drawGrid, markers)
		if in.SaveToPath != "" {
			_ = os.MkdirAll(filepath.Dir(in.SaveToPath), 0o755)
			_ = os.WriteFile(in.SaveToPath, res.ImageBytes, 0o644)
		}
		meta := map[string]any{
			"source_image":    imgPath,
			"width":           res.Width,
			"height":          res.Height,
			"source_width":    res.SourceWidth,
			"source_height":   res.SourceHeight,
			"center_yaw":      res.CenterYaw,
			"center_pitch":    res.CenterPitch,
			"hfov":            res.HFOV,
			"vfov":            res.VFOV,
			"visible_markers": res.VisibleMarkers,
			"scene_info":      sceneMeta,
		}
		return imageAndJSONResult(res.ImageBytes, res.MIMEType, meta), nil, nil
	})

	type overview360In struct {
		ImagePath       string  `json:"image_path,omitempty" jsonschema:"Path to a 360° equirectangular photo or 360° video"`
		VTPPath         string  `json:"vtp_path,omitempty" jsonschema:"Alternative: path to a .vtp project"`
		Scene           string  `json:"scene,omitempty" jsonschema:"Scene label or ID inside vtp_path"`
		TileWidth       int     `json:"tile_width,omitempty" jsonschema:"Width of each of the 6 panels (default 480)"`
		TileHeight      int     `json:"tile_height,omitempty" jsonschema:"Height of each of the 6 panels (default 340)"`
		OverlayHotspots *bool   `json:"overlay_hotspots,omitempty" jsonschema:"Overlay existing hotspot markers when inspecting a .vtp scene (default true)"`
		VideoTimestamp  float64 `json:"video_timestamp,omitempty" jsonschema:"Timestamp in seconds if inspecting a 360° video"`
		SaveToPath      string  `json:"save_to_path,omitempty" jsonschema:"Optional path to save the 6-view JPEG contact sheet"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vision_overview_360",
		Description: "Render a 6-view 3x2 annotated contact sheet (Front 0°, Right +90°, Back 180°, Left -90°, Ceiling +65°, Floor -65°) of a 360° panorama or .vtp scene with existing hotspot pins so you can see the entire room in a single image.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in overview360In) (*mcp.CallToolResult, any, error) {
		imgPath, markers, sceneMeta, cleanup, err := a.resolve360Target(ctx, in.ImagePath, in.VTPPath, in.Scene, in.OverlayHotspots == nil || *in.OverlayHotspots, in.VideoTimestamp)
		if err != nil {
			return nil, nil, err
		}
		if cleanup != nil {
			defer cleanup()
		}
		src, err := vision360.LoadEquirectImage(imgPath)
		if err != nil {
			return nil, nil, err
		}
		jpegBytes, meta := vision360.RenderOverviewSheet(src, in.TileWidth, in.TileHeight, markers)
		if in.SaveToPath != "" {
			_ = os.MkdirAll(filepath.Dir(in.SaveToPath), 0o755)
			_ = os.WriteFile(in.SaveToPath, jpegBytes, 0o644)
		}
		meta["source_image"] = imgPath
		meta["scene_info"] = sceneMeta
		return imageAndJSONResult(jpegBytes, "image/jpeg", meta), nil, nil
	})

	type pixelToYawPitchIn struct {
		PixelX      *float64 `json:"pixel_x,omitempty" jsonschema:"Pixel X inside the rectilinear crop"`
		PixelY      *float64 `json:"pixel_y,omitempty" jsonschema:"Pixel Y inside the rectilinear crop"`
		NormX       *float64 `json:"norm_x,omitempty" jsonschema:"Normalized X (0..1 left-to-right) alternative to pixel_x"`
		NormY       *float64 `json:"norm_y,omitempty" jsonschema:"Normalized Y (0..1 top-to-bottom) alternative to pixel_y"`
		Width       int      `json:"width,omitempty" jsonschema:"Crop width in pixels (default 800)"`
		Height      int      `json:"height,omitempty" jsonschema:"Crop height in pixels (default 540)"`
		CenterYaw   float64  `json:"center_yaw" jsonschema:"Center yaw of the rectilinear crop"`
		CenterPitch float64  `json:"center_pitch" jsonschema:"Center pitch of the rectilinear crop"`
		HFOV        float64  `json:"hfov,omitempty" jsonschema:"HFOV of the rectilinear crop (default 90)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vision_pixel_to_yaw_pitch",
		Description: "Convert a pixel (pixel_x, pixel_y) or normalized (norm_x, norm_y) position spotted in vision_inspect_360 back to exact 3DVista spherical (yaw, pitch) coordinates for pinpoint hotspot placement.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in pixelToYawPitchIn) (*mcp.CallToolResult, any, error) {
		w, h := in.Width, in.Height
		if w <= 0 {
			w = 800
		}
		if h <= 0 {
			h = 540
		}
		hfov := in.HFOV
		if hfov <= 0 {
			hfov = 90
		}
		px := float64(w) * 0.5
		py := float64(h) * 0.5
		if in.PixelX != nil {
			px = *in.PixelX
		} else if in.NormX != nil {
			px = *in.NormX * float64(w)
		}
		if in.PixelY != nil {
			py = *in.PixelY
		} else if in.NormY != nil {
			py = *in.NormY * float64(h)
		}
		yaw, pitch := vision360.PixelToYawPitch(px, py, w, h, in.CenterYaw, in.CenterPitch, hfov)
		return jsonResult(map[string]any{
			"yaw":   yaw,
			"pitch": pitch,
			"input": map[string]any{"pixel_x": px, "pixel_y": py, "width": w, "height": h, "center_yaw": in.CenterYaw, "center_pitch": in.CenterPitch, "hfov": hfov},
		}), nil, nil
	})

	type scanFootageIn struct {
		Directory   string `json:"directory" jsonschema:"Root directory containing raw 360° photos and videos"`
		MaxDepth    int    `json:"max_depth,omitempty" jsonschema:"Maximum recursion depth (default 4)"`
		IncludeExif *bool  `json:"include_exif,omitempty" jsonschema:"Enrich with GPS/camera/GPano XMP via bundled exiftool.exe (default true)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vision_scan_footage",
		Description: "Scan a folder of raw 360° photos & videos, checking equirectangular 2:1 dimensions, EXIF/GPS/GPano XMP tags, video streams, and room groups.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in scanFootageIn) (*mcp.CallToolResult, any, error) {
		incExif := in.IncludeExif == nil || *in.IncludeExif
		res, err := vision360.ScanFootageDirectory(ctx, a.Env, in.Directory, in.MaxDepth, incExif)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(res), nil, nil
	})
}

func (a *App) resolve360Target(ctx context.Context, imagePath, vtpPath, sceneSel string, overlayHotspots bool, videoTs float64) (string, []vision360.HotspotMarker, map[string]any, func(), error) {
	var markers []vision360.HotspotMarker
	var sceneMeta map[string]any
	resolved := imagePath

	if vtpPath != "" {
		proj, err := vtp.Load(vtpPath)
		if err != nil {
			return "", nil, nil, nil, err
		}
		insp := proj.Inspect()
		var chosen *vtp.SceneSummary
		if sceneSel == "" && len(insp.Scenes) > 0 {
			chosen = &insp.Scenes[0]
		} else {
			scDef, err := proj.FindScene(sceneSel)
			if err != nil {
				return "", nil, nil, nil, err
			}
			sid := vtp.StringVal(scDef, "id")
			for i := range insp.Scenes {
				if insp.Scenes[i].ID == sid {
					chosen = &insp.Scenes[i]
					break
				}
			}
		}
		if chosen == nil {
			return "", nil, nil, nil, fmt.Errorf("scene %q not found in %s", sceneSel, vtpPath)
		}
		if resolved == "" {
			if !chosen.SourceExists || chosen.ResolvedSource == "" {
				return "", nil, nil, nil, fmt.Errorf("source 360 image for scene %q (%s) not found on disk (%s)", chosen.Label, chosen.ID, chosen.ResolvedSource)
			}
			resolved = chosen.ResolvedSource
		}
		if overlayHotspots {
			for _, hs := range chosen.Hotspots {
				lbl := hs.Label
				if len(hs.Actions) > 0 && hs.Actions[0].TargetMediaLabel != "" {
					lbl = "-> " + hs.Actions[0].TargetMediaLabel
				} else if hs.Text != "" {
					lbl = hs.Text
				}
				markers = append(markers, vision360.HotspotMarker{
					ID:    hs.ID,
					Label: lbl,
					Yaw:   hs.Yaw,
					Pitch: hs.Pitch,
				})
			}
		}
		sceneMeta = map[string]any{
			"id":            chosen.ID,
			"label":         chosen.Label,
			"initial_yaw":   chosen.InitialYaw,
			"initial_pitch": chosen.InitialPitch,
			"hotspot_count": len(chosen.Hotspots),
		}
	}

	if resolved == "" {
		return "", nil, nil, nil, fmt.Errorf("provide either image_path or vtp_path (+ scene)")
	}

	// If target is a 360° video, extract a frame via bundled ffmpeg.exe
	ext := strings.ToLower(filepath.Ext(resolved))
	if ext == ".mp4" || ext == ".mov" || ext == ".webm" || ext == ".insv" {
		ts := videoTs
		if ts <= 0 {
			ts = 1.0
		}
		framePath, err := vision360.ExtractVideoFrame(ctx, a.Env, resolved, ts)
		if err != nil {
			return "", nil, nil, nil, err
		}
		return framePath, markers, sceneMeta, func() { _ = os.Remove(framePath) }, nil
	}

	return resolved, markers, sceneMeta, nil, nil
}
