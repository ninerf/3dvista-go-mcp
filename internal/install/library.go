package install

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ulikunitz/xz/lzma"
)

// LibraryCategory enumerates the 4 built-in 3DVista 2026.0.3 LZMA library catalogs.
type LibraryCategory string

const (
	LibCaps               LibraryCategory = "caps"
	LibHotspotsPanoramas  LibraryCategory = "hotspotsPanoramas"
	LibHotspotsFloorplans LibraryCategory = "hotspotsFloorplans"
	LibSkinComponents     LibraryCategory = "skinComponents"
)

// LibraryItem represents one built-in 3DVista library asset from library/<cat>.data.
type LibraryItem struct {
	ID              string            `json:"id"`
	Category        LibraryCategory   `json:"category"`
	Element         string            `json:"element"`
	Family          string            `json:"family"`
	Type            string            `json:"type"`
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	Dir             string            `json:"dir"`
	DefinitionFile  string            `json:"definition_file"`
	ThumbnailFile   string            `json:"thumbnail_file"`
	AssetFiles      []string          `json:"asset_files,omitempty"`
	RawData         map[string]string `json:"raw_data,omitempty"`
}

type rawLibraryIndex struct {
	Version string `json:"version"`
	Items   map[string]struct {
		ID              string            `json:"id"`
		Source          string            `json:"source"`
		ThumbnailSource string            `json:"thumbnailSource"`
		Version         string            `json:"version"`
		Data            map[string]string `json:"data"`
	} `json:"items"`
}

// DecompressLZMA reads and decompresses a 3DVista raw LZMA1 .data file in pure Go.
func DecompressLZMA(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecompressLZMABytes(raw)
}

// DecompressLZMABytes decompresses raw LZMA1 bytes (header 5d 00 00 ...).
func DecompressLZMABytes(raw []byte) ([]byte, error) {
	r, err := lzma.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("lzma open failed: %w", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("lzma read failed: %w", err)
	}
	return out, nil
}

// LoadLibraryCategory loads all items from one of the 4 built-in 3DVista library catalogs.
func (e Environment) LoadLibraryCategory(cat LibraryCategory) ([]LibraryItem, error) {
	indexPath := filepath.Join(e.LibraryDir, string(cat)+".data")
	decoded, err := DecompressLZMA(indexPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", indexPath, err)
	}

	var idx rawLibraryIndex
	if err := json.Unmarshal(decoded, &idx); err != nil {
		return nil, fmt.Errorf("parse %s json: %w", indexPath, err)
	}

	items := make([]LibraryItem, 0, len(idx.Items))
	for id, raw := range idx.Items {
		itemDir := filepath.Join(e.LibraryDir, string(cat), id)
		defFile := filepath.Join(itemDir, raw.Source)
		if raw.Source == "" {
			defFile = filepath.Join(itemDir, "definition.data")
		}
		thumbFile := ""
		if raw.ThumbnailSource != "" {
			thumbFile = filepath.Join(itemDir, raw.ThumbnailSource)
		}
		items = append(items, LibraryItem{
			ID:             id,
			Category:       cat,
			Element:        raw.Data["element"],
			Family:         raw.Data["family"],
			Type:           raw.Data["type"],
			Name:           raw.Data["name"],
			Version:        raw.Version,
			Dir:            itemDir,
			DefinitionFile: defFile,
			ThumbnailFile:  thumbFile,
			RawData:        raw.Data,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Family != items[j].Family {
			return items[i].Family < items[j].Family
		}
		if items[i].Type != items[j].Type {
			return items[i].Type < items[j].Type
		}
		return items[i].Name < items[j].Name
	})
	return items, nil
}

// SearchLibrary searches one or all 3DVista library categories by query, family, type, or element.
func (e Environment) SearchLibrary(category, query, family, itemType string, limit int) ([]LibraryItem, error) {
	cats := []LibraryCategory{LibHotspotsPanoramas, LibSkinComponents, LibHotspotsFloorplans, LibCaps}
	if category != "" && category != "all" {
		cats = []LibraryCategory{LibraryCategory(category)}
	}
	if limit <= 0 {
		limit = 50
	}

	q := strings.ToLower(strings.TrimSpace(query))
	fam := strings.ToLower(strings.TrimSpace(family))
	typ := strings.ToLower(strings.TrimSpace(itemType))

	var matched []LibraryItem
	for _, cat := range cats {
		items, err := e.LoadLibraryCategory(cat)
		if err != nil {
			continue
		}
		for _, it := range items {
			if fam != "" && !strings.Contains(strings.ToLower(it.Family), fam) {
				continue
			}
			if typ != "" && !strings.Contains(strings.ToLower(it.Type), typ) {
				continue
			}
			if q != "" {
				hay := strings.ToLower(it.ID + " " + it.Family + " " + it.Type + " " + it.Name + " " + it.Element + " " + string(it.Category))
				if !strings.Contains(hay, q) {
					continue
				}
			}
			matched = append(matched, it)
			if len(matched) >= limit {
				return matched, nil
			}
		}
	}
	return matched, nil
}

// LoadLibraryDefinition decompresses a library item's definition.data JSON and enumerates its binary assets.
func (e Environment) LoadLibraryDefinition(cat LibraryCategory, id string) (map[string]any, []string, error) {
	itemDir := filepath.Join(e.LibraryDir, string(cat), id)
	defPath := filepath.Join(itemDir, "definition.data")
	decoded, err := DecompressLZMA(defPath)
	if err != nil {
		return nil, nil, err
	}
	var def map[string]any
	if err := json.Unmarshal(decoded, &def); err != nil {
		return nil, nil, fmt.Errorf("parse definition.data %s: %w", defPath, err)
	}

	var assets []string
	_ = filepath.WalkDir(itemDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".svg" {
			assets = append(assets, p)
		}
		return nil
	})
	return def, assets, nil
}

// LibrarySummary returns item counts and distinct families for each of the 4 built-in 3DVista libraries.
func (e Environment) LibrarySummary() map[string]any {
	out := make(map[string]any)
	total := 0
	for _, cat := range []LibraryCategory{LibCaps, LibHotspotsPanoramas, LibHotspotsFloorplans, LibSkinComponents} {
		items, err := e.LoadLibraryCategory(cat)
		if err != nil {
			out[string(cat)] = map[string]any{"error": err.Error()}
			continue
		}
		fams := make(map[string]int)
		for _, it := range items {
			fams[it.Family]++
		}
		total += len(items)
		out[string(cat)] = map[string]any{
			"count":    len(items),
			"families": fams,
		}
	}
	out["total_items"] = total
	return out
}
