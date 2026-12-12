package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ninerf/3dvista-go-mcp/internal/theme"
	"github.com/ninerf/3dvista-go-mcp/internal/vts"
)

// ProviderConfig specifies which AI model, existing subscription CLI, MCP sampling, or local renderer to use.
type ProviderConfig struct {
	Provider    string `json:"provider,omitempty"`      // auto, subscription, host, mcp-sampling, codex-cli, claude-cli, gemini-cli, openai, gemini, anthropic, openai-compatible, local
	Model       string `json:"model,omitempty"`         // e.g. gpt-4o, gpt-5, gemini-2.5-flash, claude-sonnet-4-5
	ImageModel  string `json:"image_model,omitempty"`   // e.g. gpt-image-1, dall-e-3 (optional OpenAI raster image generation)
	BaseURL     string `json:"base_url,omitempty"`      // Custom OpenAI-compatible base URL
	APIKey      string `json:"api_key,omitempty"`       // Optional explicit key (not needed for subscription/host/mcp-sampling/CLI/local)
	UseImageGen bool   `json:"use_image_gen,omitempty"` // If true and provider supports image gen, generate raster art directly
}

// SamplingFunc calls the connected MCP host client's LLM (sampling/createMessage) using the user's existing client subscription.
type SamplingFunc func(ctx context.Context, prompt string, imageJPEG []byte) (text string, model string, err error)

// GenerateButtonRequest describes generating a custom room-aware, theme-matched button/hotspot.
type GenerateButtonRequest struct {
	PlaceDescription string            `json:"place_description"` // Room/place hint or visual context
	ButtonPurpose    string            `json:"button_purpose"`    // navigation, info, video, audio, gallery, floorplan, model3d, url, custom
	CustomLabel      string            `json:"custom_label,omitempty"`
	SceneCropJPEG    []byte            `json:"-"` // Optional rectilinear 360° view of the actual room
	TourTheme        theme.TourTheme   `json:"tour_theme"`
	Width            int               `json:"width,omitempty"`
	Height           int               `json:"height,omitempty"`
	OutputDir        string            `json:"output_dir,omitempty"`
	FileStem         string            `json:"file_stem,omitempty"`
	SpecOverride     *ButtonDesignSpec `json:"spec_override,omitempty"` // Direct design from the host AI subscription (zero API keys)
	CustomSVG        string            `json:"custom_svg,omitempty"`    // Custom <svg>...</svg> designed by host AI or caller, rendered cleanly via magick.exe
	SamplingFn       SamplingFunc      `json:"-"`                       // Optional MCP sampling callback
	MagickPath       string            `json:"-"`                       // Bundled 3DVista magick.exe (Librsvg) for SVG -> PNG rendering
	Provider         ProviderConfig    `json:"provider"`
}

// ButtonDesignSpec is the structured visual design produced by the host AI, subscription CLI, API model, or local renderer.
type ButtonDesignSpec struct {
	PlaceSummary string `json:"place_summary"`
	Label        string `json:"label"`
	Tooltip      string `json:"tooltip"`
	Icon         string `json:"icon"`
	BgHex        string `json:"bg_hex"`
	AccentHex    string `json:"accent_hex"`
	TextHex      string `json:"text_hex"`
	Style        string `json:"style"`
	ImagePrompt  string `json:"image_prompt,omitempty"`
	SVG          string `json:"svg,omitempty"`
}

// GenerateButtonResult contains the generated button spec, rendered PNG bytes (normal/hover/pressed), and saved paths.
type GenerateButtonResult struct {
	ProviderUsed string           `json:"provider_used"`
	ModelUsed    string           `json:"model_used"`
	Mode         string           `json:"mode"` // host_subscription, host_subscription+svg, mcp_sampling+renderer, subscription_cli+renderer, vision_llm+renderer, image_gen, local_theme_renderer
	Spec         ButtonDesignSpec `json:"spec"`
	NormalPNG    []byte           `json:"-"`
	HoverPNG     []byte           `json:"-"`
	PressedPNG   []byte           `json:"-"`
	NormalPath   string           `json:"normal_path,omitempty"`
	HoverPath    string           `json:"hover_path,omitempty"`
	PressedPath  string           `json:"pressed_path,omitempty"`
	Notes        string           `json:"notes,omitempty"`
}

// SubscriptionStatus summarizes zero-API-key AI options and optional API-key env vars (boolean flags only; never exposes secrets).
type SubscriptionStatus struct {
	ZeroAPIKeyModes []string          `json:"zero_api_key_modes"`
	InstalledCLIs   map[string]string `json:"installed_clis"`
	HasCodexCLI     bool              `json:"has_codex_cli"`
	HasClaudeCLI    bool              `json:"has_claude_cli"`
	HasGeminiCLI    bool              `json:"has_gemini_cli"`
	APIKeysPresent  map[string]bool   `json:"api_keys_present"`
	RecommendedMode string            `json:"recommended_mode"`
}

// DetectSubscriptionProviders inspects installed subscription CLIs (codex, claude, gemini) and API env var presence safely.
func DetectSubscriptionProviders() SubscriptionStatus {
	clis := map[string]string{}
	for _, name := range []string{"codex", "claude", "gemini"} {
		if p, err := exec.LookPath(name); err == nil && p != "" {
			clis[name] = p
		}
	}
	apiPresent := map[string]bool{
		"openai":            os.Getenv("OPENAI_API_KEY") != "",
		"gemini":            os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "",
		"anthropic":         os.Getenv("ANTHROPIC_API_KEY") != "",
		"openai_compatible": os.Getenv("LLM_BASE_URL") != "",
	}
	st := SubscriptionStatus{
		ZeroAPIKeyModes: []string{"host", "mcp-sampling", "subscription", "codex-cli", "claude-cli", "gemini-cli", "local"},
		InstalledCLIs:   clis,
		HasCodexCLI:     clis["codex"] != "",
		HasClaudeCLI:    clis["claude"] != "",
		HasGeminiCLI:    clis["gemini"] != "",
		APIKeysPresent:  apiPresent,
		RecommendedMode: "host (pass label/icon/colors/custom_svg from your current chat AI) or subscription/mcp-sampling with zero API keys",
	}
	return st
}

// ResolveProvider selects the active AI provider from explicit config, host inputs, MCP sampling, installed CLIs, or API env vars.
func ResolveProvider(cfg ProviderConfig, hasHostDesign, hasSampling bool) (provider, apiKey, baseURL, model string) {
	p := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if p == "" || p == "auto" {
		switch {
		case hasHostDesign:
			p = "host"
		case hasSampling:
			p = "mcp-sampling"
		case cfg.APIKey != "" && cfg.BaseURL != "":
			p = "openai-compatible"
		case os.Getenv("OPENAI_API_KEY") != "":
			p = "openai"
		case os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "":
			p = "gemini"
		case os.Getenv("ANTHROPIC_API_KEY") != "":
			p = "anthropic"
		case os.Getenv("LLM_BASE_URL") != "":
			p = "openai-compatible"
		case cliInstalled("codex") || cliInstalled("claude") || cliInstalled("gemini"):
			p = "subscription"
		default:
			p = "local"
		}
	}

	switch p {
	case "host", "host-ai", "override":
		return "host", "", "", "host-subscription"
	case "mcp-sampling", "sampling":
		return "mcp-sampling", "", "", firstStr(cfg.Model, "client-sampling")
	case "subscription", "sub", "cli":
		return "subscription", "", "", firstStr(cfg.Model, "auto-subscription")
	case "codex-cli", "codex":
		return "codex-cli", "", "", cfg.Model
	case "claude-cli", "claude-code":
		return "claude-cli", "", "", cfg.Model
	case "gemini-cli":
		return "gemini-cli", "", "", cfg.Model
	case "openai", "gpt":
		provider = "openai"
		apiKey = firstStr(cfg.APIKey, os.Getenv("OPENAI_API_KEY"))
		baseURL = strings.TrimRight(firstStr(cfg.BaseURL, os.Getenv("OPENAI_BASE_URL"), "https://api.openai.com/v1"), "/")
		model = firstStr(cfg.Model, os.Getenv("OPENAI_MODEL"), "gpt-4o")
	case "gemini", "google":
		provider = "gemini"
		apiKey = firstStr(cfg.APIKey, os.Getenv("GEMINI_API_KEY"), os.Getenv("GOOGLE_API_KEY"))
		baseURL = strings.TrimRight(firstStr(cfg.BaseURL, "https://generativelanguage.googleapis.com/v1beta"), "/")
		model = firstStr(cfg.Model, os.Getenv("GEMINI_MODEL"), "gemini-2.5-flash")
	case "anthropic", "claude":
		provider = "anthropic"
		apiKey = firstStr(cfg.APIKey, os.Getenv("ANTHROPIC_API_KEY"))
		baseURL = strings.TrimRight(firstStr(cfg.BaseURL, "https://api.anthropic.com/v1"), "/")
		model = firstStr(cfg.Model, os.Getenv("ANTHROPIC_MODEL"), "claude-sonnet-4-5")
	case "openai-compatible", "custom", "openrouter", "ollama":
		provider = "openai-compatible"
		apiKey = firstStr(cfg.APIKey, os.Getenv("LLM_API_KEY"), os.Getenv("OPENAI_API_KEY"))
		baseURL = strings.TrimRight(firstStr(cfg.BaseURL, os.Getenv("LLM_BASE_URL"), "http://127.0.0.1:11434/v1"), "/")
		model = firstStr(cfg.Model, os.Getenv("LLM_MODEL"), "gpt-4o-mini")
	default:
		provider = "local"
		model = "pure-go-theme-renderer"
	}
	return provider, apiKey, baseURL, model
}

// GenerateSceneAwareButton inspects the 360° room crop + tour theme using your existing AI subscription
// (host AI, MCP sampling, local codex/claude/gemini CLIs), optional API keys, or pure-Go SDF+Montserrat renderer,
// and produces crisp transparent normal/hover/pressed button PNGs (including custom SVG rendering via magick.exe).
func GenerateSceneAwareButton(ctx context.Context, req GenerateButtonRequest) (GenerateButtonResult, error) {
	hasHostDesign := hasNonEmptySpecOverride(req.SpecOverride) || strings.TrimSpace(req.CustomSVG) != ""
	provider, apiKey, baseURL, model := ResolveProvider(req.Provider, hasHostDesign, req.SamplingFn != nil)

	spec := buildHeuristicSpec(req)
	usedProvider := "local"
	usedModel := "pure-go-theme-renderer"
	mode := "local_theme_renderer"
	var notes []string

	// Step 1: Obtain or synthesize ButtonDesignSpec without requiring API keys when possible
	switch provider {
	case "host":
		if req.SpecOverride != nil {
			mergeSpec(&spec, *req.SpecOverride, req)
		}
		if strings.TrimSpace(req.CustomSVG) != "" {
			spec.SVG = req.CustomSVG
		}
		usedProvider = "host"
		usedModel = "host-subscription"
		mode = "host_subscription"

	case "mcp-sampling":
		if req.SamplingFn == nil {
			notes = append(notes, "Host MCP client did not advertise sampling capability; fell back cleanly (pass custom_svg/icon/colors with provider='host' or use provider='subscription' CLIs).")
		} else {
			rawText, sampledModel, err := req.SamplingFn(ctx, buildDesignPrompt(req), req.SceneCropJPEG)
			if err != nil {
				notes = append(notes, fmt.Sprintf("mcp-sampling fell back to local renderer: %v", err))
			} else if llmSpec, perr := parseDesignJSON(rawText); perr != nil {
				notes = append(notes, fmt.Sprintf("mcp-sampling JSON parse fell back to local renderer: %v", perr))
			} else {
				mergeSpec(&spec, llmSpec, req)
				usedProvider = "mcp-sampling"
				usedModel = firstStr(sampledModel, "client-sampling")
				mode = "mcp_sampling+renderer"
			}
		}

	case "subscription":
		if hasHostDesign {
			if req.SpecOverride != nil {
				mergeSpec(&spec, *req.SpecOverride, req)
			}
			if strings.TrimSpace(req.CustomSVG) != "" {
				spec.SVG = req.CustomSVG
			}
			usedProvider = "host"
			usedModel = "host-subscription"
			mode = "host_subscription"
		} else if req.SamplingFn != nil {
			rawText, sampledModel, err := req.SamplingFn(ctx, buildDesignPrompt(req), req.SceneCropJPEG)
			if err == nil {
				if llmSpec, perr := parseDesignJSON(rawText); perr == nil {
					mergeSpec(&spec, llmSpec, req)
					usedProvider = "mcp-sampling"
					usedModel = firstStr(sampledModel, "client-sampling")
					mode = "mcp_sampling+renderer"
				} else {
					notes = append(notes, fmt.Sprintf("mcp-sampling JSON parse: %v", perr))
				}
			} else {
				notes = append(notes, fmt.Sprintf("mcp-sampling: %v", err))
			}
		}
		if usedProvider == "local" {
			cliOrder := []string{"codex-cli", "claude-cli", "gemini-cli"}
			for _, cliProv := range cliOrder {
				binName := strings.TrimSuffix(cliProv, "-cli")
				if !cliInstalled(binName) {
					continue
				}
				llmSpec, cModel, err := callSubscriptionCLI(ctx, cliProv, req.Provider.Model, req)
				if err != nil {
					notes = append(notes, fmt.Sprintf("%s skipped: %v", cliProv, err))
					continue
				}
				mergeSpec(&spec, llmSpec, req)
				usedProvider = cliProv
				usedModel = firstStr(cModel, cliProv)
				mode = "subscription_cli+renderer"
				break
			}
		}

	case "codex-cli", "claude-cli", "gemini-cli":
		llmSpec, cModel, err := callSubscriptionCLI(ctx, provider, model, req)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s fell back to local renderer: %v", provider, err))
		} else {
			mergeSpec(&spec, llmSpec, req)
			usedProvider = provider
			usedModel = firstStr(cModel, provider)
			mode = "subscription_cli+renderer"
		}

	case "openai", "gemini", "anthropic", "openai-compatible":
		if apiKey != "" || provider == "openai-compatible" {
			llmSpec, err := callVisionDesignLLM(ctx, provider, apiKey, baseURL, model, req)
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s vision call fell back to local renderer: %v", provider, err))
			} else {
				mergeSpec(&spec, llmSpec, req)
				usedProvider = provider
				usedModel = model
				mode = "vision_llm+renderer"
			}
		} else {
			notes = append(notes, fmt.Sprintf("No API key found for provider %q; use provider='host' / 'mcp-sampling' / 'subscription' (zero API keys) or set env var.", provider))
		}
	}

	// Allow caller CustomSVG or SpecOverride to refine even when another design step ran
	if strings.TrimSpace(req.CustomSVG) != "" {
		spec.SVG = req.CustomSVG
	}

	// Step 2: Determine target dimensions
	w, h := req.Width, req.Height
	if w <= 0 {
		if spec.Label != "" {
			w = 240
		} else {
			w = 128
		}
	}
	if h <= 0 {
		if spec.Label != "" {
			h = 72
		} else {
			h = 128
		}
	}

	var normalPNG, hoverPNG, pressedPNG []byte

	// Step 2a: Custom SVG artwork rendered via bundled magick.exe (Librsvg)
	if customSVG := strings.TrimSpace(spec.SVG); customSVG != "" {
		n, hv, pr, err := renderCustomSVGStates(ctx, req.MagickPath, customSVG, w, h)
		if err != nil {
			notes = append(notes, fmt.Sprintf("custom_svg magick render fell back to SDF renderer: %v", err))
		} else {
			normalPNG, hoverPNG, pressedPNG = n, hv, pr
			if !strings.HasSuffix(mode, "+svg") {
				mode += "+svg"
			}
		}
	}

	// Step 2b: Optional direct raster image generation (OpenAI gpt-image-1 / dall-e-3 or OpenAI-compatible)
	if len(normalPNG) == 0 && req.Provider.UseImageGen && (provider == "openai" || provider == "openai-compatible") && apiKey != "" {
		imgModel := firstStr(req.Provider.ImageModel, "gpt-image-1")
		imgPrompt := firstStr(spec.ImagePrompt, fmt.Sprintf(
			"Clean minimalist UI hotspot icon button for a 360 virtual tour representing %q (%s). %s Transparent background, crisp vector-like UI icon, centered, no watermark, high contrast.",
			spec.Label, spec.PlaceSummary, req.TourTheme.DesignPrompt,
		))
		if rawPNG, err := callOpenAIImageGen(ctx, baseURL, apiKey, imgModel, imgPrompt); err == nil && len(rawPNG) > 0 {
			normalPNG = rawPNG
			hoverPNG = rawPNG
			pressedPNG = rawPNG
			mode = "image_gen"
			usedProvider = provider
			usedModel = imgModel
		} else if err != nil {
			notes = append(notes, fmt.Sprintf("image_gen (%s) fell back to pure-Go SDF renderer: %v", imgModel, err))
		}
	}

	// Step 3: Pure-Go SDF + Montserrat offline renderer fallback / primary renderer
	if len(normalPNG) == 0 {
		style := vts.ButtonRenderStyle{
			Width:        w,
			Height:       h,
			Icon:         spec.Icon,
			Label:        spec.Label,
			BgHex:        spec.BgHex,
			AccentHex:    spec.AccentHex,
			TextHex:      spec.TextHex,
			BgAlpha:      req.TourTheme.BackgroundOpacity,
			BorderRadius: req.TourTheme.BorderRadius,
			BorderWidth:  2.5,
			Style:        firstStr(spec.Style, req.TourTheme.ButtonStyle, "glass"),
		}
		normalPNG, hoverPNG, pressedPNG = vts.RenderButtonStates(style)
	}

	res := GenerateButtonResult{
		ProviderUsed: usedProvider,
		ModelUsed:    usedModel,
		Mode:         mode,
		Spec:         spec,
		NormalPNG:    normalPNG,
		HoverPNG:     hoverPNG,
		PressedPNG:   pressedPNG,
		Notes:        strings.Join(notes, "; "),
	}

	// Optional save to OutputDir
	if req.OutputDir != "" {
		if err := os.MkdirAll(req.OutputDir, 0o755); err == nil {
			stem := firstStr(req.FileStem, sanitizeFileStem(spec.Label), "custom_button")
			res.NormalPath = filepath.Join(req.OutputDir, stem+"_normal.png")
			res.HoverPath = filepath.Join(req.OutputDir, stem+"_hover.png")
			res.PressedPath = filepath.Join(req.OutputDir, stem+"_pressed.png")
			_ = os.WriteFile(res.NormalPath, normalPNG, 0o644)
			_ = os.WriteFile(res.HoverPath, hoverPNG, 0o644)
			_ = os.WriteFile(res.PressedPath, pressedPNG, 0o644)
		}
	}

	return res, nil
}

func buildDesignPrompt(req GenerateButtonRequest) string {
	return fmt.Sprintf(`You are a 3DVista virtual tour UI/UX designer.
Analyze the attached 360° room view (if provided) and the context below, then output ONLY valid JSON (no markdown fences) matching this exact schema:
{
  "place_summary": "brief description of the room/place seen",
  "label": "short 1-3 word button label tailored to this specific place",
  "tooltip": "helpful hover tooltip text",
  "icon": "one of: arrow, door, home, info, map, gallery, video, audio, vr, fullscreen, share, menu, bed, pool, cafe, star, camera, compass, cube3d, shop, play",
  "bg_hex": "#RRGGBB harmonized with tour theme primary",
  "accent_hex": "#RRGGBB harmonized with tour theme accent",
  "text_hex": "#RRGGBB high-contrast readable text color",
  "style": "one of: glass, pill, solid, outline",
  "svg": "optional self-contained <svg>...</svg> badge icon matching the tour theme (omit or empty string to use the built-in renderer)"
}

Context:
- Place hint: %q
- Button purpose: %q
- Preferred label (if non-empty): %q
- Tour theme: %s`, req.PlaceDescription, req.ButtonPurpose, req.CustomLabel, req.TourTheme.DesignPrompt)
}

func callSubscriptionCLI(ctx context.Context, cliProvider, model string, req GenerateButtonRequest) (ButtonDesignSpec, string, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	tmpDir, err := os.MkdirTemp("", "tdv-cli-ai-*")
	if err != nil {
		return ButtonDesignSpec{}, "", err
	}
	defer os.RemoveAll(tmpDir)

	prompt := buildDesignPrompt(req)
	cropPath := ""
	if len(req.SceneCropJPEG) > 0 {
		cropPath = filepath.Join(tmpDir, "scene_crop.jpg")
		if err := os.WriteFile(cropPath, req.SceneCropJPEG, 0o600); err != nil {
			return ButtonDesignSpec{}, "", err
		}
	}

	switch cliProvider {
	case "codex-cli":
		exe, err := exec.LookPath("codex")
		if err != nil {
			return ButtonDesignSpec{}, "", fmt.Errorf("codex CLI not found in PATH")
		}
		outFile := filepath.Join(tmpDir, "out.txt")
		args := []string{"exec", "--ephemeral", "--skip-git-repo-check", "-s", "read-only", "-o", outFile}
		if cropPath != "" {
			args = append(args, "-i", cropPath)
		}
		if model != "" {
			args = append(args, "-m", model)
		}
		args = append(args, "-")

		cmd := exec.CommandContext(cctx, exe, args...)
		cmd.Stdin = strings.NewReader(prompt)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return ButtonDesignSpec{}, "", fmt.Errorf("codex exec failed: %v (%s)", err, truncate(stderr.String(), 200))
		}
		rawOut, err := os.ReadFile(outFile)
		if err != nil || len(bytes.TrimSpace(rawOut)) == 0 {
			return ButtonDesignSpec{}, "", fmt.Errorf("codex exec produced no output")
		}
		spec, err := parseDesignJSON(string(rawOut))
		return spec, firstStr(model, "codex-subscription"), err

	case "claude-cli":
		exe, err := exec.LookPath("claude")
		if err != nil {
			return ButtonDesignSpec{}, "", fmt.Errorf("claude CLI not found in PATH")
		}
		args := []string{"-p", "--no-session-persistence", "--output-format", "text"}
		if model != "" {
			args = append(args, "--model", model)
		}
		fullPrompt := prompt
		if cropPath != "" {
			// Pass prompt via stdin so variadic flags (--tools / --add-dir / --allowedTools) never consume the prompt argument.
			args = append(args, "--tools", "Read", "--allowedTools", "Read", "--add-dir", tmpDir)
			fullPrompt = fmt.Sprintf("First inspect the image file %q using Read, then follow these instructions:\n\n%s", cropPath, prompt)
		} else {
			args = append(args, "--tools", "")
		}

		cmd := exec.CommandContext(cctx, exe, args...)
		cmd.Stdin = strings.NewReader(fullPrompt)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return ButtonDesignSpec{}, "", fmt.Errorf("claude -p failed: %v (%s)", err, truncate(firstStr(stderr.String(), stdout.String()), 200))
		}
		spec, err := parseDesignJSON(stdout.String())
		return spec, firstStr(model, "claude-subscription"), err

	case "gemini-cli":
		exe, err := exec.LookPath("gemini")
		if err != nil {
			return ButtonDesignSpec{}, "", fmt.Errorf("gemini CLI not found in PATH")
		}
		args := []string{}
		if model != "" {
			args = append(args, "-m", model)
		}
		args = append(args, "-p", prompt)

		cmd := exec.CommandContext(cctx, exe, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return ButtonDesignSpec{}, "", fmt.Errorf("gemini -p failed: %v (%s)", err, truncate(firstStr(stderr.String(), stdout.String()), 200))
		}
		spec, err := parseDesignJSON(stdout.String())
		return spec, firstStr(model, "gemini-subscription"), err
	}

	return ButtonDesignSpec{}, "", fmt.Errorf("unsupported CLI provider %q", cliProvider)
}

var (
	reSVGEventAttr    = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	reSVGExternalHref = regexp.MustCompile(`(?i)(?:xlink:)?(?:href|src)\s*=\s*["']\s*(?:https?:|file:|//|javascript:)`)
	reSVGCSSURL       = regexp.MustCompile(`(?i)url\(\s*["']?\s*(?:https?:|file:|//)`)
)

func sanitizeSVG(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	i := strings.Index(low, "<svg")
	j := strings.LastIndex(low, "</svg>")
	if i < 0 || j <= i {
		return "", fmt.Errorf("custom_svg must contain a complete <svg>...</svg> document")
	}
	s = s[i : j+len("</svg>")]
	low = strings.ToLower(s)

	for _, bad := range []string{"<script", "<foreignobject", "<!entity", "<!doctype", "javascript:"} {
		if strings.Contains(low, bad) {
			return "", fmt.Errorf("custom_svg rejected disallowed construct %q", bad)
		}
	}
	if reSVGEventAttr.MatchString(s) {
		return "", fmt.Errorf("custom_svg rejected inline event handler attribute")
	}
	if reSVGExternalHref.MatchString(s) || reSVGCSSURL.MatchString(s) {
		return "", fmt.Errorf("custom_svg rejected external URL reference")
	}
	if !strings.Contains(low, "xmlns=") {
		s = strings.Replace(s, "<svg", `<svg xmlns="http://www.w3.org/2000/svg"`, 1)
	}
	return s, nil
}

func renderCustomSVGStates(ctx context.Context, magickPath, rawSVG string, w, h int) (normal, hover, pressed []byte, err error) {
	if magickPath == "" {
		return nil, nil, nil, fmt.Errorf("bundled magick.exe path not configured")
	}
	cleanSVG, err := sanitizeSVG(rawSVG)
	if err != nil {
		return nil, nil, nil, err
	}

	tmpDir, err := os.MkdirTemp("", "tdv-svg-*")
	if err != nil {
		return nil, nil, nil, err
	}
	defer os.RemoveAll(tmpDir)

	svgPath := filepath.Join(tmpDir, "button.svg")
	normPath := filepath.Join(tmpDir, "normal.png")
	hoverPath := filepath.Join(tmpDir, "hover.png")
	pressPath := filepath.Join(tmpDir, "pressed.png")
	if err := os.WriteFile(svgPath, []byte(cleanSVG), 0o600); err != nil {
		return nil, nil, nil, err
	}

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	sizeArg := fmt.Sprintf("%dx%d", w, h)
	runMagick := func(args ...string) error {
		cmd := exec.CommandContext(cctx, magickPath, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if rerr := cmd.Run(); rerr != nil {
			return fmt.Errorf("magick failed: %v (%s)", rerr, truncate(stderr.String(), 200))
		}
		return nil
	}

	// Render normal state preserving alpha & aspect ratio inside WxH canvas.
	// Use explicit RSVG: (then MSVG:) coder prefix so ImageMagick uses its built-in Librsvg/MSVG engine
	// rather than shelling out to external inkscape.exe on Windows.
	if err := runMagick("-background", "none", "-density", "288", "RSVG:"+svgPath, "-resize", sizeArg, "-gravity", "center", "-background", "none", "-extent", sizeArg, "png32:"+normPath); err != nil {
		if err2 := runMagick("-background", "none", "-density", "288", "MSVG:"+svgPath, "-resize", sizeArg, "-gravity", "center", "-background", "none", "-extent", sizeArg, "png32:"+normPath); err2 != nil {
			return nil, nil, nil, err
		}
	}
	// Render subtle hover brightening & pressed darkening
	if err := runMagick(normPath, "-modulate", "112,108,100", "png32:"+hoverPath); err != nil {
		hoverPath = normPath
	}
	if err := runMagick(normPath, "-modulate", "86,100,100", "png32:"+pressPath); err != nil {
		pressPath = normPath
	}

	normal, err = os.ReadFile(normPath)
	if err != nil {
		return nil, nil, nil, err
	}
	hover, err = os.ReadFile(hoverPath)
	if err != nil {
		hover = normal
	}
	pressed, err = os.ReadFile(pressPath)
	if err != nil {
		pressed = normal
	}
	return normal, hover, pressed, nil
}

func callVisionDesignLLM(ctx context.Context, provider, apiKey, baseURL, model string, req GenerateButtonRequest) (ButtonDesignSpec, error) {
	prompt := buildDesignPrompt(req)
	httpClient := &http.Client{Timeout: 45 * time.Second}

	switch provider {
	case "openai", "openai-compatible":
		content := []any{
			map[string]any{"type": "text", "text": prompt},
		}
		if len(req.SceneCropJPEG) > 0 {
			content = append(content, map[string]any{
				"type": "image_url",
				"image_url": map[string]any{
					"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(req.SceneCropJPEG),
				},
			})
		}
		bodyObj := map[string]any{
			"model": model,
			"messages": []any{
				map[string]any{"role": "user", "content": content},
			},
			"temperature": 0.4,
		}
		rawBody, _ := json.Marshal(bodyObj)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(rawBody))
		if err != nil {
			return ButtonDesignSpec{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		}
		resp, err := httpClient.Do(httpReq)
		if err != nil {
			return ButtonDesignSpec{}, err
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			return ButtonDesignSpec{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(respBytes), 240))
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil || len(parsed.Choices) == 0 {
			return ButtonDesignSpec{}, fmt.Errorf("unexpected response from %s", baseURL)
		}
		return parseDesignJSON(parsed.Choices[0].Message.Content)

	case "gemini":
		parts := []any{
			map[string]any{"text": prompt},
		}
		if len(req.SceneCropJPEG) > 0 {
			parts = append(parts, map[string]any{
				"inline_data": map[string]any{
					"mime_type": "image/jpeg",
					"data":      base64.StdEncoding.EncodeToString(req.SceneCropJPEG),
				},
			})
		}
		bodyObj := map[string]any{
			"contents": []any{
				map[string]any{"parts": parts},
			},
			"generationConfig": map[string]any{
				"responseMimeType": "application/json",
				"temperature":      0.4,
			},
		}
		rawBody, _ := json.Marshal(bodyObj)
		endpoint := fmt.Sprintf("%s/models/%s:generateContent?key=%s", baseURL, model, apiKey)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return ButtonDesignSpec{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := httpClient.Do(httpReq)
		if err != nil {
			return ButtonDesignSpec{}, err
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			return ButtonDesignSpec{}, fmt.Errorf("Gemini HTTP %d: %s", resp.StatusCode, truncate(string(respBytes), 240))
		}
		var parsed struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil || len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
			return ButtonDesignSpec{}, fmt.Errorf("empty Gemini response")
		}
		return parseDesignJSON(parsed.Candidates[0].Content.Parts[0].Text)

	case "anthropic":
		content := []any{}
		if len(req.SceneCropJPEG) > 0 {
			content = append(content, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type":       "base64",
					"media_type": "image/jpeg",
					"data":       base64.StdEncoding.EncodeToString(req.SceneCropJPEG),
				},
			})
		}
		content = append(content, map[string]any{"type": "text", "text": prompt})
		bodyObj := map[string]any{
			"model":      model,
			"max_tokens": 900,
			"messages": []any{
				map[string]any{"role": "user", "content": content},
			},
		}
		rawBody, _ := json.Marshal(bodyObj)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/messages", bytes.NewReader(rawBody))
		if err != nil {
			return ButtonDesignSpec{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("x-api-key", apiKey)
		httpReq.Header.Set("anthropic-version", "2023-06-01")
		resp, err := httpClient.Do(httpReq)
		if err != nil {
			return ButtonDesignSpec{}, err
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			return ButtonDesignSpec{}, fmt.Errorf("Anthropic HTTP %d: %s", resp.StatusCode, truncate(string(respBytes), 240))
		}
		var parsed struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil || len(parsed.Content) == 0 {
			return ButtonDesignSpec{}, fmt.Errorf("empty Anthropic response")
		}
		return parseDesignJSON(parsed.Content[0].Text)
	}
	return ButtonDesignSpec{}, fmt.Errorf("unsupported provider %q", provider)
}

func callOpenAIImageGen(ctx context.Context, baseURL, apiKey, model, prompt string) ([]byte, error) {
	bodyObj := map[string]any{
		"model":  model,
		"prompt": prompt,
		"size":   "1024x1024",
	}
	if strings.Contains(strings.ToLower(model), "gpt-image") {
		bodyObj["background"] = "transparent"
		bodyObj["output_format"] = "png"
	} else {
		bodyObj["response_format"] = "b64_json"
	}
	rawBody, _ := json.Marshal(bodyObj)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/images/generations", bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(respBytes), 240))
	}
	var parsed struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil || len(parsed.Data) == 0 || parsed.Data[0].B64JSON == "" {
		return nil, fmt.Errorf("no b64_json returned by image endpoint")
	}
	return base64.StdEncoding.DecodeString(parsed.Data[0].B64JSON)
}

func parseDesignJSON(raw string) (ButtonDesignSpec, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '{'); i >= 0 {
		if j := strings.LastIndexByte(s, '}'); j > i {
			s = s[i : j+1]
		}
	}
	var spec ButtonDesignSpec
	if err := json.Unmarshal([]byte(s), &spec); err != nil {
		return ButtonDesignSpec{}, fmt.Errorf("parse design JSON: %w", err)
	}
	return spec, nil
}

func buildHeuristicSpec(req GenerateButtonRequest) ButtonDesignSpec {
	th := req.TourTheme
	if th.PrimaryHex == "" {
		th.PrimaryHex = "#0F172A"
	}
	if th.AccentHex == "" {
		th.AccentHex = "#38BDF8"
	}
	if th.TextHex == "" {
		th.TextHex = "#F8FAFC"
	}
	hay := strings.ToLower(req.PlaceDescription + " " + req.CustomLabel + " " + req.ButtonPurpose)
	icon := "arrow"
	switch {
	case containsAny(hay, "pool", "bath", "tub", "spa", "jacuzzi", "beach", "water"):
		icon = "pool"
	case containsAny(hay, "bed", "suite", "deluxe", "superior", "standard room", "hotel"):
		icon = "bed"
	case containsAny(hay, "cafe", "coffee", "restaurant", "dining", "kitchen", "bar", "food"):
		icon = "cafe"
	case containsAny(hay, "cinema", "movie", "video", "theater", "tv", "play"):
		icon = "video"
	case containsAny(hay, "music", "dj", "audio", "sound", "concert", "dance"):
		icon = "audio"
	case containsAny(hay, "star", "sky", "night", "vip", "observatory"):
		icon = "star"
	case containsAny(hay, "lobby", "home", "reception", "hall"):
		icon = "home"
	case containsAny(hay, "door", "entrance", "gate", "exit"):
		icon = "door"
	case containsAny(hay, "map", "floor", "plan", "location"):
		icon = "map"
	case containsAny(hay, "gallery", "photo", "album", "camera"):
		icon = "gallery"
	case containsAny(hay, "mall", "shop", "store", "boutique"):
		icon = "shop"
	case containsAny(hay, "3d", "model", "splat", "gaussian"):
		icon = "cube3d"
	case containsAny(hay, "info", "about", "detail"):
		icon = "info"
	}

	label := strings.TrimSpace(req.CustomLabel)
	if label == "" {
		label = strings.TrimSpace(req.PlaceDescription)
		if len(label) > 22 {
			label = label[:22]
		}
	}
	return ButtonDesignSpec{
		PlaceSummary: req.PlaceDescription,
		Label:        label,
		Tooltip:      firstStr(req.PlaceDescription, label, "Explore"),
		Icon:         icon,
		BgHex:        th.PrimaryHex,
		AccentHex:    th.AccentHex,
		TextHex:      th.TextHex,
		Style:        firstStr(th.ButtonStyle, "glass"),
	}
}

func mergeSpec(dst *ButtonDesignSpec, src ButtonDesignSpec, req GenerateButtonRequest) {
	if src.PlaceSummary != "" {
		dst.PlaceSummary = src.PlaceSummary
	}
	if req.CustomLabel != "" {
		dst.Label = req.CustomLabel
	} else if src.Label != "" {
		dst.Label = src.Label
	}
	if src.Tooltip != "" {
		dst.Tooltip = src.Tooltip
	}
	if src.Icon != "" {
		dst.Icon = src.Icon
	}
	if strings.HasPrefix(src.BgHex, "#") && len(src.BgHex) == 7 {
		dst.BgHex = src.BgHex
	}
	if strings.HasPrefix(src.AccentHex, "#") && len(src.AccentHex) == 7 {
		dst.AccentHex = src.AccentHex
	}
	if strings.HasPrefix(src.TextHex, "#") && len(src.TextHex) == 7 {
		dst.TextHex = src.TextHex
	}
	if src.Style != "" {
		dst.Style = src.Style
	}
	if src.ImagePrompt != "" {
		dst.ImagePrompt = src.ImagePrompt
	}
	if src.SVG != "" && strings.TrimSpace(req.CustomSVG) == "" {
		dst.SVG = src.SVG
	}
}

func hasNonEmptySpecOverride(s *ButtonDesignSpec) bool {
	if s == nil {
		return false
	}
	return s.Label != "" || s.Icon != "" || s.BgHex != "" || s.AccentHex != "" || s.TextHex != "" || s.Tooltip != "" || s.Style != "" || s.SVG != ""
}

func cliInstalled(bin string) bool {
	p, err := exec.LookPath(bin)
	return err == nil && p != ""
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func sanitizeFileStem(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
