package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/audit"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
)

func (a *App) registerAuditTools(srv *mcp.Server) {
	type auditIn struct {
		TargetPath       string  `json:"target_path" jsonschema:"Path to a .vtp project file OR a published HTML5 export directory"`
		OverlapThreshold float64 `json:"overlap_threshold_deg,omitempty" jsonschema:"Angular distance threshold in degrees to flag overlapping hotspots (default 5.0)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "audit_tour_consistency",
		Description: "Run a deep 14-point consistency & connection graph audit on any .vtp project or published HTML5 export: catches broken hotspot targets, setPlayListSelectedIndex mismatches, one-way connections, unreachable/orphaned scenes, overlapping hotspots, missing assets/source files, inconsistent button sizes/families/flags, broken skin component refs, and offline/VR risks. Returns health score, structured issues, and a Mermaid connection graph.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, any, error) {
		st, err := os.Stat(in.TargetPath)
		if err != nil {
			return nil, nil, err
		}
		if st.IsDir() {
			rep, err := audit.AuditExportDirectory(in.TargetPath)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(rep), nil, nil
		}
		if strings.EqualFold(filepath.Ext(in.TargetPath), ".vtp") {
			proj, err := vtp.Load(in.TargetPath)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(audit.AuditVTP(proj, in.OverlapThreshold)), nil, nil
		}
		return jsonResult(map[string]string{"error": "target_path must be a .vtp file or HTML5 export directory"}), nil, nil
	})

	type autoFixIn struct {
		VTPPath               string  `json:"vtp_path" jsonschema:"Path to the .vtp project file to repair"`
		OutputPath            string  `json:"output_path,omitempty" jsonschema:"Optional separate output path (if omitted, updates vtp_path in place after creating a timestamped .bak backup)"`
		FixPlaylistIndices    bool    `json:"fix_playlist_indices,omitempty" jsonschema:"Repair mismatched setPlayListSelectedIndex indices (default true when all flags omitted)"`
		AddReciprocalLinks    bool    `json:"add_reciprocal_links,omitempty" jsonschema:"Automatically add missing return hotspots for one-way scene connections"`
		NormalizeHotspotStyle bool    `json:"normalize_hotspot_style,omitempty" jsonschema:"Normalize outlier hotspot HFOV, useHandCursor, and enabledInCardboard to tour median/theme"`
		RemoveBrokenTargets   bool    `json:"remove_broken_targets,omitempty" jsonschema:"Remove hotspots pointing to deleted/missing panoramas"`
		RemoveSelfLoops       bool    `json:"remove_self_loops,omitempty" jsonschema:"Remove hotspots linking a panorama back to itself"`
		ReciprocalPitch       float64 `json:"reciprocal_pitch,omitempty" jsonschema:"Pitch angle for newly added return hotspots (default mirrors outgoing pitch)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "audit_autofix_tour",
		Description: "Automatically repair inconsistencies in a .vtp project (with automatic .bak backup): fix mismatched playlist indices, add missing reciprocal return links, normalize button styles/VR/cursor flags, and remove broken targets or self-loops.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in autoFixIn) (*mcp.CallToolResult, any, error) {
		proj, err := vtp.Load(in.VTPPath)
		if err != nil {
			return nil, nil, err
		}
		opts := audit.AutoFixOptions{
			FixPlaylistIndices:    in.FixPlaylistIndices,
			AddReciprocalLinks:    in.AddReciprocalLinks,
			NormalizeHotspotStyle: in.NormalizeHotspotStyle,
			RemoveBrokenTargets:   in.RemoveBrokenTargets,
			RemoveSelfLoops:       in.RemoveSelfLoops,
			ReciprocalPitch:       in.ReciprocalPitch,
		}
		if !opts.FixPlaylistIndices && !opts.AddReciprocalLinks && !opts.NormalizeHotspotStyle && !opts.RemoveBrokenTargets && !opts.RemoveSelfLoops {
			opts.FixPlaylistIndices = true
			opts.NormalizeHotspotStyle = true
		}
		fixRes := audit.AutoFixVTP(proj, opts)
		saved, bak, err := proj.Save(in.OutputPath, true)
		if err != nil {
			return nil, nil, err
		}
		afterAudit := audit.AuditVTP(proj, 5.0)
		return jsonResult(map[string]any{
			"fixes":         fixRes,
			"saved_path":    saved,
			"backup_path":   bak,
			"new_score":     afterAudit.Score,
			"remaining_err": afterAudit.ErrorCount,
			"remaining_wrn": afterAudit.WarningCount,
		}), nil, nil
	})
}
