package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/ai"
	"github.com/ninerf/3dvista-go-mcp/internal/install"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
)

func (a *App) registerInstallTools(srv *mcp.Server) {
	type installStatusIn struct {
		IncludeFeatures bool `json:"include_features,omitempty" jsonschema:"Include full 11-screen 3DVista 2026.0.3 feature matrix"`
		IncludeSkins    bool `json:"include_skins,omitempty" jsonschema:"Include all 51 bundled .vts skin filenames"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "install_status",
		Description: "Inspect installed 3DVista Virtual Tour Pro 2026.0.3, all 16 bundled native binaries, 51 skins, Local Store, library summary, zero-API-key AI subscription options, and full 11-screen feature catalog.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in installStatusIn) (*mcp.CallToolResult, any, error) {
		envCopy := a.Env
		if !in.IncludeSkins {
			envCopy.Skins = nil
		}
		out := map[string]any{
			"environment":     envCopy,
			"library_summary": a.Env.LibrarySummary(),
			"ai_providers":    ai.DetectSubscriptionProviders(),
		}
		if in.IncludeFeatures {
			out["feature_catalog"] = install.FeatureCatalog()
		}
		return jsonResult(out), nil, nil
	})

	type librarySearchIn struct {
		Category string `json:"category,omitempty" jsonschema:"Library category: all, hotspotsPanoramas, skinComponents, hotspotsFloorplans, or caps"`
		Query    string `json:"query,omitempty" jsonschema:"Free-text search across family, type, name, element, and ID"`
		Family   string `json:"family,omitempty" jsonschema:"Filter by family (e.g. animated, link, goToPanorama, info, twitter)"`
		Type     string `json:"type,omitempty" jsonschema:"Filter by type (e.g. goToPanoramaFloor, round, squared, outlined)"`
		Limit    int    `json:"limit,omitempty" jsonschema:"Max results to return (default 40)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "library_search",
		Description: "Search all 872 built-in 3DVista 2026.0.3 LZMA library assets (339 panorama hotspots, 500 skin components, 16 floorplan pins, 17 tripod caps).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in librarySearchIn) (*mcp.CallToolResult, any, error) {
		limit := in.Limit
		if limit <= 0 {
			limit = 40
		}
		items, err := a.Env.SearchLibrary(in.Category, in.Query, in.Family, in.Type, limit)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"count": len(items),
			"items": items,
		}), nil, nil
	})

	type libraryPreviewIn struct {
		Category string `json:"category" jsonschema:"Category: hotspotsPanoramas, skinComponents, hotspotsFloorplans, or caps"`
		ID       string `json:"id" jsonschema:"Library item ID from library_search"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "library_preview",
		Description: "Decompress a built-in 3DVista library item's definition.data JSON and return its thumbnail PNG visually as ImageContent.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in libraryPreviewIn) (*mcp.CallToolResult, any, error) {
		cat := install.LibraryCategory(in.Category)
		def, assetFiles, err := a.Env.LoadLibraryDefinition(cat, in.ID)
		if err != nil {
			return nil, nil, err
		}
		var thumbBytes []byte
		mime := "image/png"
		thumbPath := filepath.Join(a.Env.LibraryDir, in.Category, in.ID, "thumbnail.png")
		if b, err := os.ReadFile(thumbPath); err == nil {
			thumbBytes = b
		} else if len(assetFiles) > 0 {
			if b, err := os.ReadFile(assetFiles[0]); err == nil {
				thumbBytes = b
				if strings.HasSuffix(strings.ToLower(assetFiles[0]), ".jpg") {
					mime = "image/jpeg"
				}
			}
		}
		return imageAndJSONResult(thumbBytes, mime, map[string]any{
			"category":    in.Category,
			"id":          in.ID,
			"asset_files": assetFiles,
			"definition":  def,
		}), nil, nil
	})

	type projectsListIn struct {
		SearchDir string `json:"search_dir,omitempty" jsonschema:"Optional directory to scan recursively (up to depth 4) for .vtp tour files"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "projects_list",
		Description: "List registered 3DVista projects from ~/.VirtualTour/system/projects.xml and optionally discover .vtp tour files in a project folder.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in projectsListIn) (*mcp.CallToolResult, any, error) {
		reg, _ := a.Env.ListRegisteredProjects()
		var discovered []map[string]any
		if in.SearchDir != "" {
			abs, err := filepath.Abs(in.SearchDir)
			if err == nil {
				_ = filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
					if err != nil {
						return nil
					}
					rel, _ := filepath.Rel(abs, p)
					depth := 0
					if rel != "." {
						depth = strings.Count(rel, string(filepath.Separator)) + 1
					}
					if d.IsDir() {
						if depth > 4 || strings.EqualFold(d.Name(), "export") || strings.EqualFold(d.Name(), "tmp") {
							return filepath.SkipDir
						}
						return nil
					}
					if strings.EqualFold(filepath.Ext(p), ".vtp") {
						info, _ := d.Info()
						sz := int64(0)
						if info != nil {
							sz = info.Size()
						}
						discovered = append(discovered, map[string]any{"path": p, "size_bytes": sz})
					}
					return nil
				})
			}
		}
		return jsonResult(map[string]any{
			"registered_projects": reg,
			"discovered_vtp":      discovered,
		}), nil, nil
	})

	type registerProjIn struct {
		VTPPath           string `json:"vtp_path" jsonschema:"Path to the .vtp project file to register"`
		Name              string `json:"name,omitempty" jsonschema:"Display name in 3DVista My Tours (defaults to tour.name inside .vtp)"`
		StageInLocalStore bool   `json:"stage_in_local_store,omitempty" jsonschema:"If true, copies .vtp to %APPDATA%/tdv.show/Local Store/<uid>/project.vtp like 3DVista native imports"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vtp_register_project",
		Description: "Register a .vtp project into ~/.VirtualTour/system/projects.xml so it opens directly from 3DVista Virtual Tour Pro's My Tours screen.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in registerProjIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		name := in.Name
		if name == "" {
			name = proj.GetLocaleText("tour.name", "en")
		}
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(in.VTPPath), filepath.Ext(in.VTPPath))
		}
		uid := vtp.StringVal(proj.Root, "uid")
		if uid == "" {
			uid = vtp.NewUID()
		}
		entry, err := a.Env.RegisterProject(name, uid, in.VTPPath, in.StageInLocalStore)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(entry), nil, nil
	})
}
