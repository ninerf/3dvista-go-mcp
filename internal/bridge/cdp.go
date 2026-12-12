package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// CDPTarget describes a Chrome/Edge remote debugging page target.
type CDPTarget struct {
	ID                   string `json:"id"`
	Title                string `json:"title"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// CDPInspectResult captures live tour diagnostics, optional JS evaluation result, and a rendered PNG screenshot.
type CDPInspectResult struct {
	TargetURL     string   `json:"target_url"`
	TargetTitle   string   `json:"target_title"`
	EvalResult    any      `json:"eval_result,omitempty"`
	ConsoleErrors []string `json:"console_errors,omitempty"`
	ScreenshotPNG []byte   `json:"-"`
}

// ListCDPTargets queries Chrome/Edge DevTools HTTP JSON endpoint (default http://127.0.0.1:9222).
func ListCDPTargets(ctx context.Context, debugEndpoint string) ([]CDPTarget, error) {
	ep := strings.TrimRight(debugEndpoint, "/")
	if ep == "" {
		ep = "http://127.0.0.1:9222"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("connect CDP %s: %w (start Chrome/Edge with --remote-debugging-port=9222)", ep, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var targets []CDPTarget
	if err := json.Unmarshal(raw, &targets); err != nil {
		return nil, err
	}
	return targets, nil
}

// InspectViaCDP connects to a Chrome/Edge CDP page target (navigating to navigateURL if provided),
// optionally evaluates JS (e.g. querying window.TDVH or tour state), and captures a live screenshot PNG.
func InspectViaCDP(ctx context.Context, debugEndpoint, urlFilter, navigateURL, evalJS string, captureScreenshot bool) (CDPInspectResult, error) {
	targets, err := ListCDPTargets(ctx, debugEndpoint)
	if err != nil {
		return CDPInspectResult{}, err
	}
	var chosen *CDPTarget
	for i := range targets {
		t := &targets[i]
		if t.Type != "page" || t.WebSocketDebuggerURL == "" {
			continue
		}
		if urlFilter == "" || strings.Contains(strings.ToLower(t.URL+t.Title), strings.ToLower(urlFilter)) {
			chosen = t
			break
		}
	}
	if chosen == nil {
		return CDPInspectResult{}, fmt.Errorf("no matching CDP page target found (total targets: %d)", len(targets))
	}

	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, _, err := websocket.DefaultDialer.DialContext(c, chosen.WebSocketDebuggerURL, nil)
	if err != nil {
		return CDPInspectResult{}, fmt.Errorf("dial CDP websocket: %w", err)
	}
	defer conn.Close()

	var consoleErrors []string
	seq := 0
	sendAndWait := func(method string, params map[string]any) (map[string]any, error) {
		seq++
		id := seq
		if err := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return nil, err
		}
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return nil, err
			}
			var frame map[string]any
			if json.Unmarshal(raw, &frame) != nil {
				continue
			}
			// Record runtime exceptions/console errors while listening
			if m, _ := frame["method"].(string); m == "Runtime.exceptionThrown" || m == "Log.entryAdded" {
				b, _ := json.Marshal(frame["params"])
				consoleErrors = append(consoleErrors, string(b))
				continue
			}
			if fid, ok := frame["id"].(float64); ok && int(fid) == id {
				if errObj, hasErr := frame["error"]; hasErr {
					return nil, fmt.Errorf("CDP %s error: %v", method, errObj)
				}
				res, _ := frame["result"].(map[string]any)
				return res, nil
			}
		}
	}

	_, _ = sendAndWait("Runtime.enable", nil)
	_, _ = sendAndWait("Log.enable", nil)

	if navigateURL != "" {
		if _, err := sendAndWait("Page.enable", nil); err == nil {
			_, _ = sendAndWait("Page.navigate", map[string]any{"url": navigateURL})
			time.Sleep(1500 * time.Millisecond)
		}
	}

	out := CDPInspectResult{
		TargetURL:   chosen.URL,
		TargetTitle: chosen.Title,
	}
	if navigateURL != "" {
		out.TargetURL = navigateURL
	}

	if evalJS != "" {
		res, err := sendAndWait("Runtime.evaluate", map[string]any{
			"expression":    evalJS,
			"returnByValue": true,
			"awaitPromise":  true,
		})
		if err != nil {
			return out, err
		}
		if inner, ok := res["result"].(map[string]any); ok {
			out.EvalResult = inner["value"]
		}
	}

	if captureScreenshot {
		res, err := sendAndWait("Page.captureScreenshot", map[string]any{"format": "png"})
		if err == nil {
			if b64, ok := res["data"].(string); ok && b64 != "" {
				if pngBytes, err := base64.StdEncoding.DecodeString(b64); err == nil {
					out.ScreenshotPNG = pngBytes
				}
			}
		}
	}

	out.ConsoleErrors = consoleErrors
	return out, nil
}
