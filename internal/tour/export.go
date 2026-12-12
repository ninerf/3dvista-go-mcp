package tour

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ninerf/3dvista-go-mcp/assets"
)

// ExportSummary captures the structure of a published 3DVista HTML5 tour directory.
type ExportSummary struct {
	Directory       string            `json:"directory"`
	IndexFile       string            `json:"index_file"`
	PlayerVersion   string            `json:"player_version,omitempty"`
	HasGaussianJS   bool              `json:"has_gaussian_splatting"`
	HasWebXR        bool              `json:"has_webxr"`
	Locales         []string          `json:"locales"`
	SceneCount      int               `json:"scene_count"`
	Scenes          []ExportSceneInfo `json:"scenes"`
	ClassCounts     map[string]int    `json:"class_counts"`
	MediaFileCount  int               `json:"media_file_count"`
	SkinFileCount   int               `json:"skin_file_count"`
	HasTDVHBridge   bool              `json:"has_tdvh_bridge"`
	HasCustomSkin   bool              `json:"has_custom_skin"`
}

// ExportSceneInfo describes one panorama/media extracted from a published HTML5 export.
type ExportSceneInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Class string `json:"class"`
}

// AnalyzeExport inspects a published 3DVista HTML5 export folder rapidly in pure Go.
func AnalyzeExport(dir string) (ExportSummary, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return ExportSummary{}, err
	}
	sum := ExportSummary{
		Directory:   absDir,
		ClassCounts: make(map[string]int),
	}

	for _, idxName := range []string{"index.htm", "index.html"} {
		p := filepath.Join(absDir, idxName)
		if b, err := os.ReadFile(p); err == nil {
			sum.IndexFile = idxName
			txt := string(b)
			sum.HasTDVHBridge = strings.Contains(txt, "tdv-helper.js") || strings.Contains(txt, "tdvh-bridge.js")
			sum.HasCustomSkin = strings.Contains(txt, "skin-3jc.js")
			break
		}
	}
	if sum.IndexFile == "" {
		return sum, fmt.Errorf("no index.htm or index.html found in %s", absDir)
	}

	if b, err := os.ReadFile(filepath.Join(absDir, "lib", "tdvplayer.json")); err == nil {
		var meta map[string]any
		if json.Unmarshal(b, &meta) == nil {
			switch v := meta["version"].(type) {
			case string:
				sum.PlayerVersion = v
			case map[string]any:
				maj, _ := v["major"].(float64)
				min, _ := v["minor"].(float64)
				sum.PlayerVersion = fmt.Sprintf("%d.%d", int(maj), int(min))
			}
		}
	}
	_, errGS := os.Stat(filepath.Join(absDir, "lib", "tdvgs.js"))
	sum.HasGaussianJS = errGS == nil
	_, errXR := os.Stat(filepath.Join(absDir, "lib", "webxr-polyfill.js"))
	sum.HasWebXR = errXR == nil

	// Parse locale/*.txt files (format: key = value or JSON/JS)
	localeLabels := map[string]string{}
	if entries, err := os.ReadDir(filepath.Join(absDir, "locale")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			sum.Locales = append(sum.Locales, strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			if b, err := os.ReadFile(filepath.Join(absDir, "locale", e.Name())); err == nil {
				for _, line := range strings.Split(string(b), "\n") {
					if idx := strings.Index(line, "="); idx > 0 {
						k := strings.TrimSpace(line[:idx])
						v := strings.Trim(strings.TrimSpace(line[idx+1:]), `";'`)
						if k != "" && v != "" && localeLabels[k] == "" {
							localeLabels[k] = v
						}
					}
				}
			}
		}
	}

	// Scan script_general.js / script.js for classes and scenes
	reClass := regexp.MustCompile(`"class"\s*:\s*"([A-Za-z0-9_]+)"`)
	reScene := regexp.MustCompile(`"id"\s*:\s*"((?:panorama|video360|model3d|floorplan|album)_[A-Za-z0-9_]+)"`)
	seenScene := map[string]bool{}
	for _, fn := range []string{"script_general.js", "script.js"} {
		b, err := os.ReadFile(filepath.Join(absDir, fn))
		if err != nil {
			continue
		}
		txt := string(b)
		for _, m := range reClass.FindAllStringSubmatch(txt, -1) {
			sum.ClassCounts[m[1]]++
		}
		for _, m := range reScene.FindAllStringSubmatch(txt, -1) {
			id := m[1]
			if seenScene[id] {
				continue
			}
			seenScene[id] = true
			cls := "Panorama"
			if strings.HasPrefix(id, "video360_") {
				cls = "Video360"
			} else if strings.HasPrefix(id, "model3d_") {
				cls = "Model3D"
			}
			lbl := localeLabels[id+".label"]
			if lbl == "" {
				lbl = id
			}
			sum.Scenes = append(sum.Scenes, ExportSceneInfo{ID: id, Label: lbl, Class: cls})
		}
	}
	sum.SceneCount = len(sum.Scenes)

	if entries, err := os.ReadDir(filepath.Join(absDir, "media")); err == nil {
		sum.MediaFileCount = len(entries)
	}
	if entries, err := os.ReadDir(filepath.Join(absDir, "skin")); err == nil {
		sum.SkinFileCount = len(entries)
	}
	return sum, nil
}

// InjectBridgeAndSkin injects window.TDVH helper + optional WebSocket live bridge + optional HTML skin into an exported tour.
func InjectBridgeAndSkin(exportDir string, wsURL string, includeHTMLSkin bool) (map[string]any, error) {
	absDir, err := filepath.Abs(exportDir)
	if err != nil {
		return nil, err
	}
	indexPath := ""
	for _, name := range []string{"index.htm", "index.html"} {
		p := filepath.Join(absDir, name)
		if _, err := os.Stat(p); err == nil {
			indexPath = p
			break
		}
	}
	if indexPath == "" {
		return nil, fmt.Errorf("no index.htm or index.html in %s", absDir)
	}

	// Write tdv-helper.js
	helperPath := filepath.Join(absDir, "tdv-helper.js")
	if err := os.WriteFile(helperPath, []byte(assets.TDVHelperJS), 0o644); err != nil {
		return nil, err
	}

	// Write lightweight WebSocket live RPC client bridge script
	bridgeJS := buildTDVHWSClientJS(wsURL)
	bridgePath := filepath.Join(absDir, "tdvh-ws-bridge.js")
	if err := os.WriteFile(bridgePath, []byte(bridgeJS), 0o644); err != nil {
		return nil, err
	}

	tags := []string{
		`<script src="tdv-helper.js"></script>`,
		`<script src="tdvh-ws-bridge.js"></script>`,
	}
	if includeHTMLSkin {
		_ = os.WriteFile(filepath.Join(absDir, "skin-3jc.css"), []byte(assets.Skin3JCCSS), 0o644)
		_ = os.WriteFile(filepath.Join(absDir, "skin-3jc.js"), []byte(assets.Skin3JCJS), 0o644)
		tags = append(tags, `<link rel="stylesheet" href="skin-3jc.css">`, `<script src="skin-3jc.js"></script>`)
	}

	htmlBytes, err := os.ReadFile(indexPath)
	if err != nil {
		return nil, err
	}
	html := string(htmlBytes)

	// Idempotent marker block so re-running never duplicates tags
	const startMark = "<!-- TDV-GO-MCP-INJECT-START -->"
	const endMark = "<!-- TDV-GO-MCP-INJECT-END -->"
	block := startMark + "\n" + strings.Join(tags, "\n") + "\n" + endMark
	if i := strings.Index(html, startMark); i >= 0 {
		if j := strings.Index(html, endMark); j > i {
			html = html[:i] + block + html[j+len(endMark):]
		}
	} else if idx := strings.LastIndex(strings.ToLower(html), "</body>"); idx >= 0 {
		html = html[:idx] + block + "\n" + html[idx:]
	} else {
		html += "\n" + block + "\n"
	}

	if err := os.WriteFile(indexPath, []byte(html), 0o644); err != nil {
		return nil, err
	}

	return map[string]any{
		"index_file":       indexPath,
		"helper_js":        helperPath,
		"bridge_js":        bridgePath,
		"ws_url":           wsURL,
		"include_htmlskin": includeHTMLSkin,
	}, nil
}

// RecipeStep defines one repeatable post-export customization step (re-applied cleanly after every 3DVista publish).
type RecipeStep struct {
	Type    string `json:"type"`              // inject_head, inject_body, write_file, replace_text
	Target  string `json:"target,omitempty"`  // relative path (default index.htm)
	Find    string `json:"find,omitempty"`
	Content string `json:"content"`
}

// ApplyPostExportRecipe runs a repeatable recipe (array of RecipeSteps) on an exported HTML5 tour directory.
func ApplyPostExportRecipe(exportDir string, steps []RecipeStep) (map[string]any, error) {
	absDir, err := filepath.Abs(exportDir)
	if err != nil {
		return nil, err
	}
	applied := 0
	var logLines []string
	for i, st := range steps {
		target := st.Target
		if target == "" {
			if _, err := os.Stat(filepath.Join(absDir, "index.htm")); err == nil {
				target = "index.htm"
			} else {
				target = "index.html"
			}
		}
		full := filepath.Join(absDir, filepath.FromSlash(target))
		switch st.Type {
		case "write_file":
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(full, []byte(st.Content), 0o644); err != nil {
				return nil, err
			}
			applied++
			logLines = append(logLines, fmt.Sprintf("step %d: wrote %s", i+1, target))
		case "inject_head", "inject_body":
			b, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			txt := string(b)
			if strings.Contains(txt, st.Content) {
				logLines = append(logLines, fmt.Sprintf("step %d: already present in %s", i+1, target))
				continue
			}
			anchor := "</head>"
			if st.Type == "inject_body" {
				anchor = "</body>"
			}
			idx := strings.LastIndex(strings.ToLower(txt), anchor)
			if idx >= 0 {
				txt = txt[:idx] + st.Content + "\n" + txt[idx:]
			} else {
				txt += "\n" + st.Content + "\n"
			}
			if err := os.WriteFile(full, []byte(txt), 0o644); err != nil {
				return nil, err
			}
			applied++
			logLines = append(logLines, fmt.Sprintf("step %d: injected into %s before %s", i+1, target, anchor))
		case "replace_text":
			b, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			updated := strings.ReplaceAll(string(b), st.Find, st.Content)
			if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
				return nil, err
			}
			applied++
			logLines = append(logLines, fmt.Sprintf("step %d: replaced text in %s", i+1, target))
		}
	}
	return map[string]any{"applied_steps": applied, "log": logLines}, nil
}

// GenerateWebFrameWidget builds a standalone theme-matched HTML5 widget ready for 3DVista's WebFrame / PopupWebFrame.
func GenerateWebFrameWidget(outPath, title, bodyHTML, primaryHex, accentHex, textHex, fontFamily string) (string, error) {
	if primaryHex == "" {
		primaryHex = "#0F172A"
	}
	if accentHex == "" {
		accentHex = "#38BDF8"
	}
	if textHex == "" {
		textHex = "#F8FAFC"
	}
	if fontFamily == "" {
		fontFamily = "Montserrat, system-ui, sans-serif"
	}
	doc := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
  :root { --bg: %s; --accent: %s; --fg: %s; }
  * { box-sizing: border-box; }
  body {
    margin: 0; padding: 20px; font-family: %s;
    background: var(--bg); color: var(--fg); line-height: 1.55;
  }
  .card {
    background: rgba(255,255,255,0.06);
    border: 1px solid var(--accent);
    border-radius: 14px; padding: 20px;
    backdrop-filter: blur(12px);
  }
  h1 { margin-top: 0; font-size: 1.35rem; color: var(--accent); }
  button.tdv-btn {
    background: var(--accent); color: #0F172A; border: 0; border-radius: 10px;
    padding: 10px 16px; font-weight: 700; cursor: pointer;
  }
</style>
</head>
<body>
  <div class="card">
    <h1>%s</h1>
    <div>%s</div>
  </div>
  <script>
    function callParentTour(fn, ...args) {
      try {
        if (window.parent && window.parent.TDVH && typeof window.parent.TDVH[fn] === 'function') {
          return window.parent.TDVH[fn](...args);
        }
      } catch (e) { console.warn('TDVH parent call failed:', e); }
    }
  </script>
</body>
</html>`, title, primaryHex, accentHex, textHex, fontFamily, title, bodyHTML)

	abs, err := filepath.Abs(outPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(abs, []byte(doc), 0o644); err != nil {
		return "", err
	}
	return abs, nil
}

// PreviewServer manages fast built-in Go HTTP preview servers with CORS/COEP/COOP headers (required for Gaussian Splats & WebXR).
type PreviewServer struct {
	mu      sync.Mutex
	servers map[string]*previewInstance
}

type previewInstance struct {
	ID   string
	Dir  string
	URL  string
	srv  *http.Server
	ln   net.Listener
}

// NewPreviewServer creates a PreviewServer registry.
func NewPreviewServer() *PreviewServer {
	return &PreviewServer{servers: make(map[string]*previewInstance)}
}

// Start serves exportDir on 127.0.0.1:port (port=0 chooses a free ephemeral port) with CORS/COEP/COOP headers.
func (ps *PreviewServer) Start(dir string, port int) (map[string]any, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(absDir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("preview directory not found: %s", absDir)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	fs := http.FileServer(http.Dir(absDir))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		w.Header().Set("Cache-Control", "no-store")
		fs.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(ln) }()

	actualAddr := ln.Addr().String()
	indexName := "index.htm"
	if _, err := os.Stat(filepath.Join(absDir, "index.html")); err == nil {
		if _, err2 := os.Stat(filepath.Join(absDir, "index.htm")); err2 != nil {
			indexName = "index.html"
		}
	}
	url := fmt.Sprintf("http://%s/%s", actualAddr, indexName)
	id := fmt.Sprintf("preview_%d", time.Now().UnixNano()%1000000)

	ps.mu.Lock()
	ps.servers[id] = &previewInstance{ID: id, Dir: absDir, URL: url, srv: srv, ln: ln}
	ps.mu.Unlock()

	return map[string]any{"id": id, "url": url, "dir": absDir, "listen_addr": actualAddr}, nil
}

// Stop shuts down a running preview server by ID (or all servers if id == "all").
func (ps *PreviewServer) Stop(id string) int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	stopped := 0
	for k, inst := range ps.servers {
		if id == "all" || id == "" || k == id {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = inst.srv.Shutdown(ctx)
			cancel()
			delete(ps.servers, k)
			stopped++
		}
	}
	return stopped
}

// List returns active preview servers.
func (ps *PreviewServer) List() []map[string]any {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	out := make([]map[string]any, 0, len(ps.servers))
	keys := make([]string, 0, len(ps.servers))
	for k := range ps.servers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		inst := ps.servers[k]
		out = append(out, map[string]any{"id": inst.ID, "url": inst.URL, "dir": inst.Dir})
	}
	return out
}

func buildTDVHWSClientJS(wsURL string) string {
	if wsURL == "" {
		wsURL = "ws://127.0.0.1:8765/ws"
	}
	return fmt.Sprintf(`(function(){
  if (window.__TDVH_WS_BRIDGE__) return;
  window.__TDVH_WS_BRIDGE__ = true;
  var WS_URL = %q;
  var ws = null;
  function connect() {
    try {
      ws = new WebSocket(WS_URL);
      ws.onopen = function() {
        ws.send(JSON.stringify({ type: "hello", url: location.href, title: document.title }));
      };
      ws.onmessage = function(ev) {
        var msg;
        try { msg = JSON.parse(ev.data); } catch (e) { return; }
        if (!msg || !msg.id) return;
        Promise.resolve().then(function() {
          if (msg.method === "eval") {
            return (0, eval)(msg.params && msg.params.code ? msg.params.code : "null");
          }
          if (msg.method === "status") {
            var hasTDVH = !!window.TDVH;
            var hasTour = !!window.tour;
            return { url: location.href, title: document.title, hasTDVH: hasTDVH, hasTour: hasTour };
          }
          if (window.TDVH && typeof window.TDVH[msg.method] === "function") {
            return window.TDVH[msg.method].apply(window.TDVH, msg.params && msg.params.args ? msg.params.args : []);
          }
          throw new Error("Unknown method: " + msg.method);
        }).then(function(result) {
          ws.send(JSON.stringify({ type: "response", id: msg.id, ok: true, result: result }));
        }).catch(function(err) {
          ws.send(JSON.stringify({ type: "response", id: msg.id, ok: false, error: String(err) }));
        });
      };
      ws.onclose = function() { setTimeout(connect, 2000); };
    } catch (e) { setTimeout(connect, 3000); }
  }
  connect();
})();`, wsURL)
}
