package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/toolchain"
)

func (a *App) registerToolchainTools(srv *mcp.Server) {
	type analyzeGLBIn struct {
		ModelPath string `json:"model_path" jsonschema:"Path to a .glb or .gltf 3D model file"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "model3d_analyze_glb",
		Description: "Inspect any .glb or .gltf 3D model natively in pure Go (scenes, nodes, meshes, primitives, vertex count, materials, textures, animations, Draco/Meshopt/KTX2 extensions) with 3DVista WebGL optimization recommendations.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in analyzeGLBIn) (*mcp.CallToolResult, any, error) {
		res, err := toolchain.AnalyzeGLTF(in.ModelPath)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(res), nil, nil
	})

	type threeDToolsIn struct {
		Subcommand string   `json:"subcommand" jsonschema:"3DVista three-d-tools.exe subcommand: info-gaussian, convert-gaussian, optimizer, split, tiler, or raw"`
		Args       []string `json:"args" jsonschema:"Arguments to pass after the subcommand (e.g. input/output paths, flags)"`
		WorkDir    string   `json:"work_dir,omitempty" jsonschema:"Optional working directory"`
		TimeoutSec int      `json:"timeout_sec,omitempty" jsonschema:"Timeout in seconds (default 180)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "model3d_three_d_tools",
		Description: "Invoke 3DVista 2026.0.3's bundled three-d-tools.exe for 3D Gaussian Splatting (info-gaussian, convert-gaussian .ply/.splat/.spz/.sog), 3D mesh optimization (optimizer), splitting (split), and 3D Tiles generation (tiler).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in threeDToolsIn) (*mcp.CallToolResult, any, error) {
		var fullArgs []string
		sub := strings.TrimSpace(in.Subcommand)
		if sub != "" && sub != "raw" {
			fullArgs = append(fullArgs, sub)
		}
		fullArgs = append(fullArgs, in.Args...)
		to := in.TimeoutSec
		if to <= 0 {
			to = 180
		}
		res, err := toolchain.RunBinary(ctx, a.Env, "three-d-tools", fullArgs, in.WorkDir, to)
		if err != nil {
			return jsonResult(map[string]any{"error": err.Error(), "exec": res}), nil, nil
		}
		return jsonResult(res), nil, nil
	})

	type gltfpackIn struct {
		InputPath   string   `json:"input_path" jsonschema:"Input .glb/.gltf/.obj path"`
		OutputPath  string   `json:"output_path" jsonschema:"Output optimized .glb/.gltf path"`
		Compress    bool     `json:"compress,omitempty" jsonschema:"Enable Meshopt compression (-cc)"`
		TexturesKTX bool     `json:"textures_ktx2,omitempty" jsonschema:"Compress textures to KTX2/BasisU (-tc)"`
		Simplify    float64  `json:"simplify_ratio,omitempty" jsonschema:"Optional mesh simplification ratio (0.1..1.0, e.g. 0.5 halves triangles)"`
		ExtraArgs   []string `json:"extra_args,omitempty" jsonschema:"Additional raw gltfpack flags"`
		TimeoutSec  int      `json:"timeout_sec,omitempty" jsonschema:"Timeout in seconds (default 180)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "model3d_gltfpack",
		Description: "Optimize and compress 3D models (.glb/.gltf/.obj) using 3DVista's bundled gltfpack.exe (Meshopt compression, KTX2/BasisU textures, triangle simplification) for fast WebGL/WebXR loading.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in gltfpackIn) (*mcp.CallToolResult, any, error) {
		args := []string{"-i", in.InputPath, "-o", in.OutputPath}
		if in.Compress {
			args = append(args, "-cc")
		}
		if in.TexturesKTX {
			args = append(args, "-tc")
		}
		if in.Simplify > 0 && in.Simplify < 1 {
			args = append(args, "-si", fmt.Sprintf("%.3f", in.Simplify))
		}
		args = append(args, in.ExtraArgs...)
		to := in.TimeoutSec
		if to <= 0 {
			to = 180
		}
		res, err := toolchain.RunBinary(ctx, a.Env, "gltfpack", args, "", to)
		if err != nil {
			return jsonResult(map[string]any{"error": err.Error(), "exec": res}), nil, nil
		}
		return jsonResult(res), nil, nil
	})

	type tdvtoolsIn struct {
		Operation  string   `json:"operation" jsonschema:"Operation: tdvtools (runs tdvtools_v2.exe for erect-to-rect/sfm-erect/pack-exe), video360_metadata (runs Video360Metadata.exe to inspect/inject spherical MP4 atoms), or launch_viewer (opens export in 3DVista Tour Viewer.exe)"`
		Args       []string `json:"args,omitempty" jsonschema:"Arguments for tdvtools_v2.exe or Video360Metadata.exe"`
		TourDir    string   `json:"tour_dir,omitempty" jsonschema:"Export directory path (used when operation='launch_viewer')"`
		WorkDir    string   `json:"work_dir,omitempty" jsonschema:"Optional working directory"`
		TimeoutSec int      `json:"timeout_sec,omitempty" jsonschema:"Timeout in seconds (default 180)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "tools_tdvtools",
		Description: "Access 3DVista 2026.0.3's proprietary utilities: tdvtools_v2.exe (equirectangular extraction, SfM 3D alignment, standalone EXE packaging), Video360Metadata.exe (spherical 360° video metadata injector), and 3DVista Tour Viewer.exe (offline tour viewer).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in tdvtoolsIn) (*mcp.CallToolResult, any, error) {
		switch strings.ToLower(strings.TrimSpace(in.Operation)) {
		case "tdvtools", "tdvtools_v2":
			res, err := toolchain.RunBinary(ctx, a.Env, "tdvtools_v2", in.Args, in.WorkDir, in.TimeoutSec)
			if err != nil {
				return jsonResult(map[string]any{"error": err.Error(), "exec": res}), nil, nil
			}
			return jsonResult(res), nil, nil
		case "video360_metadata", "video360":
			res, err := toolchain.RunBinary(ctx, a.Env, "video360_metadata", in.Args, in.WorkDir, in.TimeoutSec)
			if err != nil {
				return jsonResult(map[string]any{"error": err.Error(), "exec": res}), nil, nil
			}
			return jsonResult(res), nil, nil
		case "launch_viewer":
			if in.TourDir == "" {
				return nil, nil, fmt.Errorf("tour_dir is required for launch_viewer")
			}
			pid, err := toolchain.LaunchOfflineViewer(a.Env, in.TourDir)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(map[string]any{"launched": true, "pid": pid, "tour_dir": in.TourDir}), nil, nil
		default:
			return nil, nil, fmt.Errorf("unknown operation %q (use tdvtools, video360_metadata, launch_viewer)", in.Operation)
		}
	})

	type mediaProcessIn struct {
		Tool       string   `json:"tool" jsonschema:"Bundled media tool: ffmpeg, ffprobe, magick, exiftool, optimize_image (pngquant/jpegtran/magick), or woff (TTF->WOFF font converter)"`
		Args       []string `json:"args,omitempty" jsonschema:"CLI arguments (for ffmpeg, ffprobe, magick, exiftool, woff)"`
		InputPath  string   `json:"input_path,omitempty" jsonschema:"Input image path (for optimize_image)"`
		OutputPath string   `json:"output_path,omitempty" jsonschema:"Output image path (for optimize_image)"`
		MaxWidth   int      `json:"max_width,omitempty" jsonschema:"Optional max width resize for optimize_image"`
		Quality    int      `json:"quality,omitempty" jsonschema:"Quality 1..100 for optimize_image (default 85)"`
		WorkDir    string   `json:"work_dir,omitempty" jsonschema:"Optional working directory"`
		TimeoutSec int      `json:"timeout_sec,omitempty" jsonschema:"Timeout in seconds (default 120)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "media_process",
		Description: "Run 3DVista's bundled media toolchain directly without external installs: ffmpeg.exe, ffprobe.exe, magick.exe (ImageMagick), exiftool.exe, optimize_image (pngquant/jpegtran/magick), and woff.exe (web font conversion).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mediaProcessIn) (*mcp.CallToolResult, any, error) {
		tool := strings.ToLower(strings.TrimSpace(in.Tool))
		if tool == "optimize_image" {
			if in.InputPath == "" {
				return nil, nil, fmt.Errorf("input_path is required for optimize_image")
			}
			res, err := toolchain.OptimizeImage(ctx, a.Env, in.InputPath, in.OutputPath, in.MaxWidth, in.Quality)
			if err != nil {
				return jsonResult(map[string]any{"error": err.Error(), "exec": res}), nil, nil
			}
			return jsonResult(res), nil, nil
		}
		validBins := map[string]bool{
			"ffmpeg": true, "ffprobe": true, "magick": true, "exiftool": true, "woff": true, "pngquant": true, "jpegtran": true,
		}
		if !validBins[tool] {
			return nil, nil, fmt.Errorf("unsupported media tool %q (use ffmpeg, ffprobe, magick, exiftool, optimize_image, woff)", in.Tool)
		}
		res, err := toolchain.RunBinary(ctx, a.Env, tool, in.Args, in.WorkDir, in.TimeoutSec)
		if err != nil {
			return jsonResult(map[string]any{"error": err.Error(), "exec": res}), nil, nil
		}
		return jsonResult(res), nil, nil
	})
}
