package vtp

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Project represents an in-memory 3DVista .vtp project archive with lossless JSON preservation.
type Project struct {
	Path      string            // Original .vtp path on disk
	Version   string            // e.g. "2025.2.10"
	Info      map[string]any    // ZIP entry "info" (SkinInfo JSON)
	Root      map[string]any    // ZIP entry "script.js" (ShowProject JSON)
	Assets    map[string][]byte // Embedded ZIP binary entries (hotspots/*, skin/*, caps/*, fonts/*, etc.)
	defPool   string            // "player" or "preloadPlayer" (which pool holds definitions)
	defIndex  map[string]map[string]any
}

// NewID generates a 3DVista-compatible unique identifier like "prefix_AABBCCDD_1122_3344_41AA_556677889900".
func NewID(prefix string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	h := strings.ToUpper(hex.EncodeToString(b[:]))
	core := fmt.Sprintf("%s_%s_%s_%s_%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
	if prefix == "" {
		return core
	}
	return prefix + "_" + core
}

// NewUID generates a standard uppercase hyphenated UUID matching 3DVista's ShowProject.uid format.
func NewUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	h := strings.ToUpper(hex.EncodeToString(b[:]))
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

// Load reads a .vtp ZIP archive into memory and builds the fast definition lookup index across
// both player.definitions and preloadPlayer.definitions.
func Load(vtpPath string) (*Project, error) {
	absPath, err := filepath.Abs(vtpPath)
	if err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(absPath)
	if err != nil {
		return nil, fmt.Errorf("open vtp zip %s: %w", absPath, err)
	}
	defer zr.Close()

	p := &Project{
		Path:     absPath,
		Version:  "2025.2.10",
		Info:     map[string]any{"class": "SkinInfo", "title": "Empty", "isAdaptableSize": true},
		Assets:   make(map[string][]byte),
		defPool:  "player",
		defIndex: make(map[string]map[string]any),
	}

	var scriptRaw []byte
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("read zip entry %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		switch f.Name {
		case "version":
			p.Version = strings.TrimSpace(string(data))
		case "info":
			var info map[string]any
			if json.Unmarshal(data, &info) == nil {
				p.Info = info
			}
		case "script.js":
			scriptRaw = data
		default:
			p.Assets[f.Name] = data
		}
	}

	if len(scriptRaw) == 0 {
		return nil, fmt.Errorf("invalid vtp archive %s: missing script.js", absPath)
	}
	if err := json.Unmarshal(scriptRaw, &p.Root); err != nil {
		return nil, fmt.Errorf("parse script.js in %s: %w", absPath, err)
	}

	p.RebuildIndex()
	return p, nil
}

// RebuildIndex indexes all definitions in both player.definitions and preloadPlayer.definitions.
func (p *Project) RebuildIndex() {
	p.defIndex = make(map[string]map[string]any)
	playerDefs := p.getDefsSlice("player")
	preloadDefs := p.getDefsSlice("preloadPlayer")

	if len(playerDefs) == 0 && len(preloadDefs) > 0 {
		p.defPool = "preloadPlayer"
	} else {
		p.defPool = "player"
	}

	for _, d := range preloadDefs {
		if id, ok := d["id"].(string); ok && id != "" {
			p.defIndex[id] = d
		}
	}
	for _, d := range playerDefs {
		if id, ok := d["id"].(string); ok && id != "" {
			p.defIndex[id] = d
		}
	}
}

func (p *Project) getDefsSlice(poolKey string) []map[string]any {
	container, ok := p.Root[poolKey].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := container["definitions"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// AllDefinitions returns every definition map across both player and preloadPlayer pools.
func (p *Project) AllDefinitions() []map[string]any {
	out := make([]map[string]any, 0, len(p.defIndex))
	for _, d := range p.getDefsSlice("player") {
		out = append(out, d)
	}
	for _, d := range p.getDefsSlice("preloadPlayer") {
		out = append(out, d)
	}
	return out
}

// DefByRef resolves either "this.<id>" or bare "<id>" from the definition index.
func (p *Project) DefByRef(ref string) map[string]any {
	id := StripThis(ref)
	if id == "" {
		return nil
	}
	return p.defIndex[id]
}

// UpsertDef inserts or updates a definition in the active definitions pool and updates the index.
func (p *Project) UpsertDef(def map[string]any) {
	id, _ := def["id"].(string)
	if id == "" {
		return
	}
	// Check if already exists in either pool
	for _, poolKey := range []string{"player", "preloadPlayer"} {
		container, ok := p.Root[poolKey].(map[string]any)
		if !ok {
			continue
		}
		arr, ok := container["definitions"].([]any)
		if !ok {
			continue
		}
		for i, item := range arr {
			if m, ok := item.(map[string]any); ok {
				if curID, _ := m["id"].(string); curID == id {
					arr[i] = def
					container["definitions"] = arr
					p.defIndex[id] = def
					return
				}
			}
		}
	}

	// Insert into active pool
	poolKey := p.defPool
	if poolKey == "" {
		poolKey = "player"
	}
	container, ok := p.Root[poolKey].(map[string]any)
	if !ok {
		container = map[string]any{"class": "Player", "id": "rootPlayer", "definitions": []any{}}
		p.Root[poolKey] = container
	}
	arr, _ := container["definitions"].([]any)
	arr = append(arr, def)
	container["definitions"] = arr
	p.defIndex[id] = def
}

// RemoveDef deletes a definition by ID or "this.<id>" from whichever pool contains it.
func (p *Project) RemoveDef(ref string) bool {
	id := StripThis(ref)
	if id == "" {
		return false
	}
	removed := false
	for _, poolKey := range []string{"player", "preloadPlayer"} {
		container, ok := p.Root[poolKey].(map[string]any)
		if !ok {
			continue
		}
		arr, ok := container["definitions"].([]any)
		if !ok {
			continue
		}
		filtered := make([]any, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				if curID, _ := m["id"].(string); curID == id {
					removed = true
					continue
				}
			}
			filtered = append(filtered, item)
		}
		container["definitions"] = filtered
	}
	delete(p.defIndex, id)
	return removed
}

// LocaleMap returns the primary locale's data map (creating an English locale if absent).
func (p *Project) LocaleMap(lang string) map[string]any {
	if lang == "" {
		lang = "en"
	}
	locales, _ := p.Root["locales"].([]any)
	for _, item := range locales {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		l, _ := m["language"].(string)
		if strings.EqualFold(l, lang) || (lang == "en" && l == "") {
			data, ok := m["data"].(map[string]any)
			if !ok {
				data = map[string]any{}
				m["data"] = data
			}
			return data
		}
	}
	// Create new locale entry
	data := map[string]any{}
	loc := map[string]any{
		"class":    "Locale",
		"language": lang,
		"data":     data,
	}
	locales = append(locales, loc)
	p.Root["locales"] = locales
	return data
}

// GetLocaleText returns the localized string for a key in the preferred language (falling back to any locale).
func (p *Project) GetLocaleText(key, lang string) string {
	locales, _ := p.Root["locales"].([]any)
	// First pass: exact language match
	for _, item := range locales {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		l, _ := m["language"].(string)
		if lang != "" && !strings.EqualFold(l, lang) {
			continue
		}
		if v := readLocaleEntry(m, key); v != "" {
			return v
		}
	}
	// Fallback: any locale
	for _, item := range locales {
		if m, ok := item.(map[string]any); ok {
			if v := readLocaleEntry(m, key); v != "" {
				return v
			}
		}
	}
	return ""
}

func readLocaleEntry(localeObj map[string]any, key string) string {
	data, ok := localeObj["data"].(map[string]any)
	if !ok {
		return ""
	}
	entry, ok := data[key].(map[string]any)
	if !ok {
		if s, ok := data[key].(string); ok {
			return s
		}
		return ""
	}
	val, _ := entry["value"].(string)
	return val
}

// SetLocaleText writes a localized string value into the specified language locale (default "en").
func (p *Project) SetLocaleText(key, value, lang string) {
	data := p.LocaleMap(lang)
	data[key] = map[string]any{
		"class": "LocaleValue",
		"value": value,
		"data":  map[string]any{"hasChanges": false},
	}
}

// Save writes the .vtp ZIP archive atomically to outPath (or p.Path if empty).
// When backupExisting is true and the destination file already exists, a timestamped backup is created first.
func (p *Project) Save(outPath string, backupExisting bool) (string, string, error) {
	target := outPath
	if target == "" {
		target = p.Path
	}
	if target == "" {
		return "", "", fmt.Errorf("no output path specified for vtp save")
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
		return "", "", err
	}

	backupPath := ""
	if backupExisting {
		if _, err := os.Stat(absTarget); err == nil {
			ext := filepath.Ext(absTarget)
			base := strings.TrimSuffix(absTarget, ext)
			backupPath = fmt.Sprintf("%s.bak.%s%s", base, time.Now().Format("20060102-150405"), ext)
			if orig, err := os.ReadFile(absTarget); err == nil {
				_ = os.WriteFile(backupPath, orig, 0o644)
			}
		}
	}

	infoBytes, err := json.MarshalIndent(p.Info, "", "    ")
	if err != nil {
		return "", backupPath, fmt.Errorf("marshal info: %w", err)
	}
	scriptBytes, err := json.Marshal(p.Root)
	if err != nil {
		return "", backupPath, fmt.Errorf("marshal script.js: %w", err)
	}
	ver := p.Version
	if ver == "" {
		ver = "2025.2.10"
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	writeEntry := func(name string, content []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(content)
		return err
	}

	if err := writeEntry("info", infoBytes); err != nil {
		return "", backupPath, err
	}
	if err := writeEntry("script.js", scriptBytes); err != nil {
		return "", backupPath, err
	}
	if err := writeEntry("version", []byte(ver)); err != nil {
		return "", backupPath, err
	}

	assetKeys := make([]string, 0, len(p.Assets))
	for k := range p.Assets {
		assetKeys = append(assetKeys, k)
	}
	sort.Strings(assetKeys)
	for _, k := range assetKeys {
		norm := strings.ReplaceAll(k, "\\", "/")
		if err := writeEntry(norm, p.Assets[k]); err != nil {
			return "", backupPath, err
		}
	}

	if err := zw.Close(); err != nil {
		return "", backupPath, fmt.Errorf("finalize zip: %w", err)
	}

	tmpPath := absTarget + ".tmp"
	if err := os.WriteFile(tmpPath, buf.Bytes(), 0o644); err != nil {
		return "", backupPath, err
	}
	if err := os.Rename(tmpPath, absTarget); err != nil {
		_ = os.Remove(absTarget)
		if err2 := os.Rename(tmpPath, absTarget); err2 != nil {
			_ = os.Remove(tmpPath)
			return "", backupPath, err2
		}
	}
	p.Path = absTarget
	return absTarget, backupPath, nil
}

// StripThis removes a leading "this." reference prefix.
func StripThis(ref string) string {
	return strings.TrimPrefix(strings.TrimSpace(ref), "this.")
}

// WithThis ensures a reference starts with "this.".
func WithThis(id string) string {
	id = StripThis(id)
	if id == "" {
		return ""
	}
	return "this." + id
}

// ResolveMediaSourcePath resolves a panorama's relative or absolute source file path against the .vtp directory.
func (p *Project) ResolveMediaSourcePath(rawPath string) (string, bool) {
	if rawPath == "" {
		return "", false
	}
	if filepath.IsAbs(rawPath) {
		_, err := os.Stat(rawPath)
		return rawPath, err == nil
	}
	if p.Path != "" {
		joined := filepath.Join(filepath.Dir(p.Path), filepath.FromSlash(rawPath))
		if _, err := os.Stat(joined); err == nil {
			return joined, true
		}
		// Also try saveAs directory from inside script.js if .vtp was copied to Local Store
		if saveAs, ok := p.Root["saveAs"].(string); ok && saveAs != "" {
			alt := filepath.Join(filepath.Dir(saveAs), filepath.FromSlash(rawPath))
			if _, err := os.Stat(alt); err == nil {
				return alt, true
			}
		}
		return joined, false
	}
	return rawPath, false
}

// MediaIDs returns the ordered list of media IDs from ShowProject.medias (without "this.").
func (p *Project) MediaIDs() []string {
	raw, _ := p.Root["medias"].([]any)
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if s, ok := x.(string); ok {
			out = append(out, StripThis(s))
		}
	}
	return out
}

// MediaIndex returns the 0-based index of a media ID inside ShowProject.medias, or -1 if absent.
func (p *Project) MediaIndex(id string) int {
	target := StripThis(id)
	for i, cur := range p.MediaIDs() {
		if cur == target {
			return i
		}
	}
	return -1
}

// StringVal safely extracts a string value from a map.
func StringVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

// FloatVal safely extracts a float64 from a JSON-decoded map value.
func FloatVal(m map[string]any, key string, def float64) float64 {
	if m == nil {
		return def
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return def
	}
}

// BoolVal safely extracts a bool from a map with a default fallback.
func BoolVal(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	if v, ok := m[key].(bool); ok {
		return v
	}
	return def
}
