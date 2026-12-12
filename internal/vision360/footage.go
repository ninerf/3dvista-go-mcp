package vision360

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ninerf/3dvista-go-mcp/internal/install"
)

// FootageItem describes a discovered 360° photo or video file in a footage directory.
type FootageItem struct {
	Path            string   `json:"path"`
	RelPath         string   `json:"rel_path"`
	Group           string   `json:"group"`
	Kind            string   `json:"kind"` // photo360, video360, photo2d, video2d
	SizeBytes       int64    `json:"size_bytes"`
	Width           int      `json:"width"`
	Height          int      `json:"height"`
	AspectRatio     float64  `json:"aspect_ratio"`
	IsEquirect      bool     `json:"is_equirectangular"`
	ProjectionType  string   `json:"projection_type,omitempty"`
	CameraModel     string   `json:"camera_model,omitempty"`
	Latitude        *float64 `json:"latitude,omitempty"`
	Longitude       *float64 `json:"longitude,omitempty"`
	Altitude        *float64 `json:"altitude,omitempty"`
	DurationSec     float64  `json:"duration_sec,omitempty"`
	SuggestedLabel  string   `json:"suggested_label"`
}

// FootageScanResult summarizes all 360° assets discovered under a directory.
type FootageScanResult struct {
	Directory       string        `json:"directory"`
	TotalFiles      int           `json:"total_files"`
	Photo360Count   int           `json:"photo360_count"`
	Video360Count   int           `json:"video360_count"`
	OtherMediaCount int           `json:"other_media_count"`
	Groups          []string      `json:"groups"`
	Items           []FootageItem `json:"items"`
}

// ScanFootageDirectory inspects a folder of raw 360° photos/videos, checking resolution, aspect ratio,
// GPano XMP/EXIF/GPS (using bundled exiftool.exe if available), and video streams (ffprobe.exe).
func ScanFootageDirectory(ctx context.Context, env install.Environment, dir string, maxDepth int, includeExif bool) (FootageScanResult, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return FootageScanResult{}, err
	}
	if maxDepth <= 0 {
		maxDepth = 4
	}
	res := FootageScanResult{Directory: absDir}
	groupSet := map[string]bool{}

	err = filepath.WalkDir(absDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(absDir, p)
		depth := 0
		if rel != "." {
			depth = strings.Count(rel, string(filepath.Separator)) + 1
		}
		if d.IsDir() {
			low := strings.ToLower(d.Name())
			if depth > maxDepth || low == "raw" || low == "export" || low == "tmp" || strings.HasPrefix(low, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		isImg := ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".tif" || ext == ".tiff"
		isVid := ext == ".mp4" || ext == ".mov" || ext == ".webm" || ext == ".insv"
		if !isImg && !isVid {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}

		grp := filepath.Dir(rel)
		if grp == "." {
			grp = "root"
		}
		groupSet[grp] = true

		item := FootageItem{
			Path:           p,
			RelPath:        filepath.ToSlash(rel),
			Group:          filepath.ToSlash(grp),
			SizeBytes:      info.Size(),
			SuggestedLabel: strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)),
		}

		if isImg {
			if f, err := os.Open(p); err == nil {
				if cfg, _, err := image.DecodeConfig(f); err == nil && cfg.Width > 0 && cfg.Height > 0 {
					item.Width = cfg.Width
					item.Height = cfg.Height
					item.AspectRatio = float64(cfg.Width) / float64(cfg.Height)
					item.IsEquirect = item.AspectRatio >= 1.85 && item.AspectRatio <= 2.15 && cfg.Width >= 1024
				}
				f.Close()
			}
			if item.IsEquirect {
				item.Kind = "photo360"
				res.Photo360Count++
			} else {
				item.Kind = "photo2d"
				res.OtherMediaCount++
			}
		} else {
			if ffprobe, ok := env.Binary("ffprobe"); ok {
				probeVideoQuick(ctx, ffprobe, &item)
			}
			if item.IsEquirect {
				item.Kind = "video360"
				res.Video360Count++
			} else {
				item.Kind = "video2d"
				res.OtherMediaCount++
			}
		}

		res.Items = append(res.Items, item)
		return nil
	})
	if err != nil {
		return res, err
	}

	// Optional batch exiftool enrichment for GPS & GPano XMP tags (single fast exiftool invocation!)
	if includeExif {
		if exifExe, ok := env.Binary("exiftool"); ok && len(res.Items) > 0 {
			enrichWithExiftool(ctx, exifExe, res.Items)
		}
	}

	for g := range groupSet {
		res.Groups = append(res.Groups, g)
	}
	sort.Strings(res.Groups)
	res.TotalFiles = len(res.Items)
	return res, nil
}

// ExtractVideoFrame extracts a single JPEG frame from a 360° video at timestampSec using bundled ffmpeg.exe
// so ProjectRectilinear / RenderOverviewSheet can visually inspect 360° videos too.
func ExtractVideoFrame(ctx context.Context, env install.Environment, videoPath string, timestampSec float64) (string, error) {
	ffmpeg, ok := env.Binary("ffmpeg")
	if !ok {
		return "", fmt.Errorf("ffmpeg.exe not found in 3DVista installation")
	}
	tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("tdv_vframe_%d.jpg", time.Now().UnixNano()))
	ts := fmt.Sprintf("%.2f", timestampSec)
	c, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, ffmpeg, "-y", "-ss", ts, "-i", videoPath, "-frames:v", "1", "-q:v", "3", tmpFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ffmpeg frame extract failed: %v (%s)", err, string(out))
	}
	return tmpFile, nil
}

func probeVideoQuick(ctx context.Context, ffprobe string, item *FootageItem) {
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, ffprobe, "-v", "quiet", "-print_format", "json", "-show_streams", "-show_format", item.Path).Output()
	if err != nil {
		return
	}
	var parsed struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if json.Unmarshal(out, &parsed) != nil {
		return
	}
	for _, s := range parsed.Streams {
		if s.CodecType == "video" && s.Width > 0 && s.Height > 0 {
			item.Width = s.Width
			item.Height = s.Height
			item.AspectRatio = float64(s.Width) / float64(s.Height)
			item.IsEquirect = item.AspectRatio >= 1.85 && item.AspectRatio <= 2.15
			break
		}
	}
	if parsed.Format.Duration != "" {
		_, _ = fmt.Sscanf(parsed.Format.Duration, "%f", &item.DurationSec)
	}
}

func enrichWithExiftool(ctx context.Context, exifExe string, items []FootageItem) {
	// Collect up to 60 photo360 paths in one batch call
	args := []string{"-j", "-n", "-ProjectionType", "-Model", "-GPSLatitude", "-GPSLongitude", "-GPSAltitude"}
	idxByPath := map[string]int{}
	count := 0
	for i, it := range items {
		if it.Kind != "photo360" && it.Kind != "photo2d" {
			continue
		}
		args = append(args, it.Path)
		idxByPath[strings.ToLower(filepath.Clean(it.Path))] = i
		count++
		if count >= 60 {
			break
		}
	}
	if count == 0 {
		return
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, exifExe, args...).Output()
	if err != nil {
		return
	}
	var rows []map[string]any
	if json.Unmarshal(out, &rows) != nil {
		return
	}
	for _, r := range rows {
		sf, _ := r["SourceFile"].(string)
		idx, ok := idxByPath[strings.ToLower(filepath.Clean(sf))]
		if !ok {
			continue
		}
		if pt, ok := r["ProjectionType"].(string); ok && pt != "" {
			items[idx].ProjectionType = pt
			if strings.EqualFold(pt, "equirectangular") {
				items[idx].IsEquirect = true
				items[idx].Kind = "photo360"
			}
		}
		if mdl, ok := r["Model"].(string); ok {
			items[idx].CameraModel = mdl
		}
		if lat, ok := r["GPSLatitude"].(float64); ok {
			items[idx].Latitude = &lat
		}
		if lon, ok := r["GPSLongitude"].(float64); ok {
			items[idx].Longitude = &lon
		}
		if alt, ok := r["GPSAltitude"].(float64); ok {
			items[idx].Altitude = &alt
		}
	}
}
