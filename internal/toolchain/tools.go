package toolchain

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ninerf/3dvista-go-mcp/internal/install"
)

// ExecResult captures stdout, stderr, exit code, and duration of a bundled native CLI execution.
type ExecResult struct {
	Executable string `json:"executable"`
	Args       []string `json:"args"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
}

// RunBinary invokes a named 3DVista bundled native binary with timeout and captures output safely.
func RunBinary(ctx context.Context, env install.Environment, binName string, args []string, workDir string, timeoutSec int) (ExecResult, error) {
	exe, ok := env.Binary(binName)
	if !ok {
		return ExecResult{}, fmt.Errorf("bundled binary %q not found in %s", binName, env.InstallDir)
	}
	if timeoutSec <= 0 {
		timeoutSec = 120
	}
	c, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(c, exe, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start).Milliseconds()

	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}
	res := ExecResult{
		Executable: exe,
		Args:       args,
		ExitCode:   exitCode,
		DurationMs: elapsed,
		Stdout:     trimOutput(stdout.String(), 32000),
		Stderr:     trimOutput(stderr.String(), 16000),
	}
	if err != nil {
		return res, fmt.Errorf("%s failed (exit %d): %s", binName, exitCode, firstErrText(res.Stderr, res.Stdout, err.Error()))
	}
	return res, nil
}

// GLTFAnalysis summarizes a .glb or .gltf 3D asset (pure Go, zero external deps — synthesizing 3d-asset-processing-mcp).
type GLTFAnalysis struct {
	Path               string   `json:"path"`
	Format             string   `json:"format"` // glb or gltf
	SizeBytes          int64    `json:"size_bytes"`
	Generator          string   `json:"generator,omitempty"`
	Version            string   `json:"version,omitempty"`
	SceneCount         int      `json:"scene_count"`
	NodeCount          int      `json:"node_count"`
	MeshCount          int      `json:"mesh_count"`
	PrimitiveCount     int      `json:"primitive_count"`
	TotalVertices      int      `json:"total_vertices"`
	MaterialCount      int      `json:"material_count"`
	TextureCount       int      `json:"texture_count"`
	ImageCount         int      `json:"image_count"`
	AnimationCount     int      `json:"animation_count"`
	ExtensionsUsed     []string `json:"extensions_used,omitempty"`
	ExtensionsRequired []string `json:"extensions_required,omitempty"`
	HasDraco           bool     `json:"has_draco"`
	HasMeshopt         bool     `json:"has_meshopt"`
	HasKTX2            bool     `json:"has_ktx2"`
	Recommendations    []string `json:"recommendations,omitempty"`
}

// AnalyzeGLTF inspects a .glb or .gltf file natively in pure Go and gives 3DVista WebGL optimization advice.
func AnalyzeGLTF(modelPath string) (GLTFAnalysis, error) {
	abs, err := filepath.Abs(modelPath)
	if err != nil {
		return GLTFAnalysis{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return GLTFAnalysis{}, err
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return GLTFAnalysis{}, err
	}

	out := GLTFAnalysis{
		Path:      abs,
		SizeBytes: st.Size(),
	}

	var jsonChunk []byte
	if len(raw) >= 20 && string(raw[0:4]) == "glTF" {
		out.Format = "glb"
		chunkLen := binary.LittleEndian.Uint32(raw[12:16])
		chunkType := binary.LittleEndian.Uint32(raw[16:20])
		if chunkType != 0x4E4F534A || int(20+chunkLen) > len(raw) {
			return out, fmt.Errorf("invalid GLB JSON chunk header")
		}
		jsonChunk = raw[20 : 20+chunkLen]
	} else {
		out.Format = "gltf"
		jsonChunk = raw
	}

	var doc struct {
		Asset struct {
			Version   string `json:"version"`
			Generator string `json:"generator"`
		} `json:"asset"`
		Scenes             []any    `json:"scenes"`
		Nodes              []any    `json:"nodes"`
		Materials          []any    `json:"materials"`
		Textures           []any    `json:"textures"`
		Images             []any    `json:"images"`
		Animations         []any    `json:"animations"`
		ExtensionsUsed     []string `json:"extensionsUsed"`
		ExtensionsRequired []string `json:"extensionsRequired"`
		Accessors          []struct {
			Count int `json:"count"`
		} `json:"accessors"`
		Meshes []struct {
			Primitives []struct {
				Attributes map[string]int `json:"attributes"`
			} `json:"primitives"`
		} `json:"meshes"`
	}
	if err := json.Unmarshal(jsonChunk, &doc); err != nil {
		return out, fmt.Errorf("parse glTF JSON: %w", err)
	}

	out.Version = doc.Asset.Version
	out.Generator = doc.Asset.Generator
	out.SceneCount = len(doc.Scenes)
	out.NodeCount = len(doc.Nodes)
	out.MeshCount = len(doc.Meshes)
	out.MaterialCount = len(doc.Materials)
	out.TextureCount = len(doc.Textures)
	out.ImageCount = len(doc.Images)
	out.AnimationCount = len(doc.Animations)
	out.ExtensionsUsed = doc.ExtensionsUsed
	out.ExtensionsRequired = doc.ExtensionsRequired

	for _, m := range doc.Meshes {
		out.PrimitiveCount += len(m.Primitives)
		for _, pr := range m.Primitives {
			if posIdx, ok := pr.Attributes["POSITION"]; ok && posIdx >= 0 && posIdx < len(doc.Accessors) {
				out.TotalVertices += doc.Accessors[posIdx].Count
			}
		}
	}

	for _, ext := range doc.ExtensionsUsed {
		switch ext {
		case "KHR_draco_mesh_compression":
			out.HasDraco = true
		case "EXT_meshopt_compression":
			out.HasMeshopt = true
		case "KHR_texture_basisu":
			out.HasKTX2 = true
		}
	}

	if out.SizeBytes > 15*1024*1024 && !out.HasDraco && !out.HasMeshopt {
		out.Recommendations = append(out.Recommendations, "Model exceeds 15MB without mesh compression — run model3d_gltfpack or model3d_three_d_tools (optimizer) before importing into 3DVista.")
	}
	if out.TotalVertices > 500000 {
		out.Recommendations = append(out.Recommendations, fmt.Sprintf("High vertex count (%d) — consider decimating with three-d-tools optimizer for smooth mobile/WebXR frame rates.", out.TotalVertices))
	}
	if out.ImageCount > 0 && !out.HasKTX2 {
		out.Recommendations = append(out.Recommendations, "Consider KTX2/BasisU texture compression (supported natively by 3DVista 2026.0.3 tdvplayer.js) to cut GPU VRAM usage.")
	}
	return out, nil
}

// OptimizeImage compresses a PNG (via pngquant.exe) or JPEG (via jpegtran.exe) or converts/resizes via magick.exe.
func OptimizeImage(ctx context.Context, env install.Environment, inputPath, outputPath string, maxWidth int, quality int) (ExecResult, error) {
	ext := strings.ToLower(filepath.Ext(inputPath))
	if outputPath == "" {
		base := strings.TrimSuffix(inputPath, filepath.Ext(inputPath))
		outputPath = base + "_opt" + ext
	}
	if maxWidth > 0 {
		if _, ok := env.Binary("magick"); ok {
			args := []string{inputPath, "-resize", fmt.Sprintf("%dx>", maxWidth)}
			if quality > 0 {
				args = append(args, "-quality", fmt.Sprintf("%d", quality))
			}
			args = append(args, outputPath)
			return RunBinary(ctx, env, "magick", args, "", 60)
		}
	}
	if ext == ".png" {
		if _, ok := env.Binary("pngquant"); ok {
			q := quality
			if q <= 0 || q > 100 {
				q = 85
			}
			return RunBinary(ctx, env, "pngquant", []string{"--force", fmt.Sprintf("--quality=%d-%d", maxInt(40, q-20), q), "--output", outputPath, inputPath}, "", 60)
		}
	}
	if ext == ".jpg" || ext == ".jpeg" {
		if _, ok := env.Binary("jpegtran"); ok {
			return RunBinary(ctx, env, "jpegtran", []string{"-copy", "all", "-optimize", "-progressive", "-outfile", outputPath, inputPath}, "", 60)
		}
	}
	// Fallback: ImageMagick
	args := []string{inputPath}
	if quality > 0 {
		args = append(args, "-quality", fmt.Sprintf("%d", quality))
	}
	args = append(args, outputPath)
	return RunBinary(ctx, env, "magick", args, "", 60)
}

// LaunchOfflineViewer opens a published tour directory in 3DVista's bundled offline Tour Viewer executable.
func LaunchOfflineViewer(env install.Environment, tourDir string) (int, error) {
	exe, ok := env.Binary("tour_viewer")
	if !ok {
		return 0, fmt.Errorf("3DVista Tour Viewer.exe not found")
	}
	cmd := exec.Command(exe, tourDir)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return cmd.Process.Pid, nil
}

func trimOutput(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n...[truncated]"
}

func firstErrText(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "unknown error"
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
