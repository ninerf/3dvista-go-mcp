package audit

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ninerf/3dvista-go-mcp/internal/theme"
	"github.com/ninerf/3dvista-go-mcp/internal/vision360"
	"github.com/ninerf/3dvista-go-mcp/internal/vtp"
)

// Issue describes one consistency, link, asset, or button/theme defect detected in a tour.
type Issue struct {
	Code       string  `json:"code"`
	Severity   string  `json:"severity"` // error, warning, info
	Category   string  `json:"category"` // connection, button_style, asset, playlist, locale, skin, offline_vr
	SceneID    string  `json:"scene_id,omitempty"`
	SceneLabel string  `json:"scene_label,omitempty"`
	ObjectID   string  `json:"object_id,omitempty"`
	TargetID   string  `json:"target_id,omitempty"`
	Message    string  `json:"message"`
	Suggestion string  `json:"suggestion,omitempty"`
	AutoFixable bool   `json:"auto_fixable"`
}

// GraphEdge represents a directed scene-to-scene link in the tour navigation graph.
type GraphEdge struct {
	FromID        string  `json:"from_id"`
	FromLabel     string  `json:"from_label"`
	ToID          string  `json:"to_id"`
	ToLabel       string  `json:"to_label"`
	HotspotID     string  `json:"hotspot_id"`
	Yaw           float64 `json:"yaw"`
	Pitch         float64 `json:"pitch"`
	Bidirectional bool    `json:"bidirectional"`
}

// AuditReport is the full 14-point consistency & connection graph audit report.
type AuditReport struct {
	SourcePath        string          `json:"source_path"`
	SourceKind        string          `json:"source_kind"` // vtp or export
	TourName          string          `json:"tour_name"`
	Score             int             `json:"health_score"` // 0..100
	SceneCount        int             `json:"scene_count"`
	HotspotCount      int             `json:"hotspot_count"`
	EdgeCount         int             `json:"edge_count"`
	OneWayLinkCount   int             `json:"one_way_link_count"`
	OrphanSceneCount  int             `json:"orphan_scene_count"`
	ErrorCount        int             `json:"error_count"`
	WarningCount      int             `json:"warning_count"`
	InfoCount         int             `json:"info_count"`
	UnreachableScenes []string        `json:"unreachable_scenes,omitempty"`
	Issues            []Issue         `json:"issues"`
	Edges             []GraphEdge     `json:"edges"`
	MermaidGraph      string          `json:"mermaid_graph"`
	ThemeSummary      theme.TourTheme `json:"theme_summary"`
}

// AutoFixOptions controls which repairs AutoFixVTP applies to a .vtp project.
type AutoFixOptions struct {
	FixPlaylistIndices    bool    `json:"fix_playlist_indices"`
	AddReciprocalLinks    bool    `json:"add_reciprocal_links"`
	NormalizeHotspotStyle bool    `json:"normalize_hotspot_style"`
	RemoveBrokenTargets   bool    `json:"remove_broken_targets"`
	RemoveSelfLoops       bool    `json:"remove_self_loops"`
	ReciprocalPitch       float64 `json:"reciprocal_pitch,omitempty"`
}

// AutoFixResult reports all repairs performed on a .vtp project.
type AutoFixResult struct {
	PlaylistIndicesFixed int      `json:"playlist_indices_fixed"`
	ReciprocalLinksAdded int      `json:"reciprocal_links_added"`
	HotspotsNormalized   int      `json:"hotspots_normalized"`
	BrokenTargetsRemoved int      `json:"broken_targets_removed"`
	SelfLoopsRemoved     int      `json:"self_loops_removed"`
	ActionsLog           []string `json:"actions_log"`
}

var rePlayListIdx = regexp.MustCompile(`setPlayListSelectedIndex\([^,]+,\s*(\d+)\)`)

// AuditVTP runs all 14 consistency, button-style, connection-graph, asset, and localization checks on a .vtp project.
func AuditVTP(proj *vtp.Project, overlapThresholdDeg float64) AuditReport {
	if overlapThresholdDeg <= 0 {
		overlapThresholdDeg = 5.0
	}
	insp := proj.Inspect()
	th := theme.ExtractFromVTP(proj)

	rep := AuditReport{
		SourcePath:   proj.Path,
		SourceKind:   "vtp",
		TourName:     insp.TourName,
		SceneCount:   len(insp.Scenes),
		ThemeSummary: th,
	}

	sceneByID := map[string]vtp.SceneSummary{}
	sceneIdxByID := map[string]int{}
	for _, sc := range insp.Scenes {
		sceneByID[sc.ID] = sc
		sceneIdxByID[sc.ID] = sc.Index
	}

	if len(insp.Scenes) == 0 {
		rep.addIssue(Issue{
			Code:     "EMPTY_TOUR",
			Severity: "error",
			Category: "connection",
			Message:  "Project has zero scenes in medias[]",
		})
	}

	// Collect all hotspot HFOVs and icon families across navigation links to establish norms
	var navHFOVs []float64
	navFamCounts := map[string]int{}
	for _, sc := range insp.Scenes {
		for _, hs := range sc.Hotspots {
			rep.HotspotCount++
			isNav := false
			for _, a := range hs.Actions {
				if a.Action == "openPanorama" {
					isNav = true
				}
			}
			if isNav {
				if hs.HFOV > 1 {
					navHFOVs = append(navHFOVs, hs.HFOV)
				}
				if hs.LibraryFamily != "" {
					navFamCounts[hs.LibraryFamily]++
				}
			}
		}
	}
	medHFOV := median(navHFOVs)
	if medHFOV <= 0 {
		medHFOV = th.MedianHotspotHFOV
	}
	domNavFam := topKey(navFamCounts)

	// Build asset set (case-insensitive for Windows/ZIP safety)
	assetSet := map[string]bool{}
	for k := range proj.Assets {
		assetSet[strings.ToLower(strings.ReplaceAll(k, "\\", "/"))] = true
	}

	// Track directed edges & adjacency list
	adj := map[string][]string{}
	edgeExists := map[string]bool{}
	var edges []GraphEdge

	for _, sc := range insp.Scenes {
		// Check 1: Missing scene definition or missing source image
		if sc.Class == "MissingDefinition" {
			rep.addIssue(Issue{
				Code:       "MISSING_SCENE_DEF",
				Severity:   "error",
				Category:   "connection",
				SceneID:    sc.ID,
				SceneLabel: sc.Label,
				Message:    fmt.Sprintf("medias[%d] references %q which has no definition in script.js", sc.Index, sc.ID),
			})
		}
		if len(sc.SourcePaths) > 0 && !sc.SourceExists {
			rep.addIssue(Issue{
				Code:       "MISSING_SOURCE_MEDIA",
				Severity:   "warning",
				Category:   "asset",
				SceneID:    sc.ID,
				SceneLabel: sc.Label,
				Message:    fmt.Sprintf("Source media %q not found on disk (checked %s)", sc.SourcePaths[0], sc.ResolvedSource),
				Suggestion: "Verify project asset paths or re-link the equirectangular source file.",
			})
		}
		if strings.TrimSpace(sc.Label) == "" || sc.Label == sc.ID {
			rep.addIssue(Issue{
				Code:       "MISSING_SCENE_LABEL",
				Severity:   "info",
				Category:   "locale",
				SceneID:    sc.ID,
				SceneLabel: sc.Label,
				Message:    fmt.Sprintf("Scene %s has no human-readable label in locale", sc.ID),
				Suggestion: "Set a descriptive room/place name via vtp_edit_panorama.",
			})
		}

		// Per-scene hotspot checks
		seenTargets := map[string]string{}
		for i, hs := range sc.Hotspots {
			// Check 2: Empty actions on clickable hotspot
			if len(hs.Actions) == 0 && hs.VisualClass != "HotspotPanoramaOverlayTextImage" && hs.Class != "QuadVideoPanoramaOverlayEditable" && hs.Class != "TripodCapPanoramaOverlayEditable" {
				rep.addIssue(Issue{
					Code:       "DEAD_HOTSPOT_NO_ACTION",
					Severity:   "warning",
					Category:   "button_style",
					SceneID:    sc.ID,
					SceneLabel: sc.Label,
					ObjectID:   hs.ID,
					Message:    fmt.Sprintf("Hotspot %s (%s) at yaw=%.1f, pitch=%.1f has no click/hover behaviour", hs.ID, hs.Label, hs.Yaw, hs.Pitch),
					Suggestion: "Attach an action (openPanorama, popup, openURL, etc.) or remove the unused hotspot.",
				})
			}

			// Check 3: Missing embedded hotspot asset
			if hs.AssetPath != "" && !filepath.IsAbs(hs.AssetPath) {
				norm := strings.ToLower(strings.ReplaceAll(hs.AssetPath, "\\", "/"))
				if !assetSet[norm] && !assetSet["hotspots/"+norm] && !assetSet["caps/"+norm] && !assetSet["skin/"+norm] {
					rep.addIssue(Issue{
						Code:       "MISSING_HOTSPOT_ASSET",
						Severity:   "error",
						Category:   "asset",
						SceneID:    sc.ID,
						SceneLabel: sc.Label,
						ObjectID:   hs.ID,
						Message:    fmt.Sprintf("Hotspot %s references missing archive asset %q", hs.ID, hs.AssetPath),
						Suggestion: "Embed the PNG/sprite into hotspots/ or replace with a library/AI-generated themed button.",
					})
				}
			}

			// Check 4: Overlapping hotspots (great-circle angular distance < threshold)
			for j := i + 1; j < len(sc.Hotspots); j++ {
				other := sc.Hotspots[j]
				if hs.Class == "TripodCapPanoramaOverlayEditable" || other.Class == "TripodCapPanoramaOverlayEditable" {
					continue
				}
				dist := vision360.AngularDistanceDeg(hs.Yaw, hs.Pitch, other.Yaw, other.Pitch)
				if dist < overlapThresholdDeg {
					rep.addIssue(Issue{
						Code:       "OVERLAPPING_HOTSPOTS",
						Severity:   "warning",
						Category:   "button_style",
						SceneID:    sc.ID,
						SceneLabel: sc.Label,
						ObjectID:   hs.ID,
						TargetID:   other.ID,
						Message:    fmt.Sprintf("Hotspots %s and %s are only %.1f° apart (yaw=%.1f, pitch=%.1f)", hs.ID, other.ID, dist, hs.Yaw, hs.Pitch),
						Suggestion: "Separate overlapping hotspots or merge their actions.",
					})
				}
			}

			// Check 5: Interactive flags consistency
			if len(hs.Actions) > 0 && !hs.UseHandCursor {
				rep.addIssue(Issue{
					Code:        "MISSING_HAND_CURSOR",
					Severity:    "info",
					Category:    "button_style",
					SceneID:     sc.ID,
					SceneLabel:  sc.Label,
					ObjectID:    hs.ID,
					Message:     fmt.Sprintf("Interactive hotspot %s has useHandCursor=false", hs.ID),
					Suggestion:  "Enable useHandCursor=true for clickable hotspots.",
					AutoFixable: true,
				})
			}
			if len(hs.Actions) > 0 && !hs.EnabledCardboard {
				rep.addIssue(Issue{
					Code:        "VR_DISABLED_HOTSPOT",
					Severity:    "info",
					Category:    "offline_vr",
					SceneID:     sc.ID,
					SceneLabel:  sc.Label,
					ObjectID:    hs.ID,
					Message:     fmt.Sprintf("Hotspot %s has enabledInCardboard=false (invisible in VR mode)", hs.ID),
					AutoFixable: true,
				})
			}

			// Inspect each action on this hotspot
			for _, act := range hs.Actions {
				if act.Action == "openPanorama" {
					// Check 6: Broken target scene
					tgt, exists := sceneByID[act.TargetMediaID]
					if !exists {
						rep.addIssue(Issue{
							Code:        "BROKEN_HOTSPOT_TARGET",
							Severity:    "error",
							Category:    "connection",
							SceneID:     sc.ID,
							SceneLabel:  sc.Label,
							ObjectID:    hs.ID,
							TargetID:    act.TargetMediaID,
							Message:     fmt.Sprintf("Hotspot %s targets missing panorama %q", hs.ID, act.TargetMediaID),
							Suggestion:  "Retarget hotspot to a valid panorama or remove it via audit_autofix_tour.",
							AutoFixable: true,
						})
						continue
					}

					// Check 7: Self-loop
					if act.TargetMediaID == sc.ID {
						rep.addIssue(Issue{
							Code:        "SELF_LOOP_LINK",
							Severity:    "warning",
							Category:    "connection",
							SceneID:     sc.ID,
							SceneLabel:  sc.Label,
							ObjectID:    hs.ID,
							TargetID:    sc.ID,
							Message:     fmt.Sprintf("Hotspot %s links scene %q back to itself", hs.ID, sc.Label),
							AutoFixable: true,
						})
					} else {
						// Duplicate link to same target in same panorama
						if prevHS, dup := seenTargets[act.TargetMediaID]; dup {
							rep.addIssue(Issue{
								Code:       "DUPLICATE_SCENE_LINK",
								Severity:   "info",
								Category:   "connection",
								SceneID:    sc.ID,
								SceneLabel: sc.Label,
								ObjectID:   hs.ID,
								TargetID:   act.TargetMediaID,
								Message:    fmt.Sprintf("Scene %q has multiple hotspots (%s and %s) linking to %q", sc.Label, prevHS, hs.ID, tgt.Label),
							})
						}
						seenTargets[act.TargetMediaID] = hs.ID

						key := sc.ID + "->" + act.TargetMediaID
						if !edgeExists[key] {
							edgeExists[key] = true
							adj[sc.ID] = append(adj[sc.ID], act.TargetMediaID)
						}
						edges = append(edges, GraphEdge{
							FromID:    sc.ID,
							FromLabel: sc.Label,
							ToID:      tgt.ID,
							ToLabel:   tgt.Label,
							HotspotID: hs.ID,
							Yaw:       hs.Yaw,
							Pitch:     hs.Pitch,
						})
					}

					// Check 8: Playlist index consistency in sentences[]!
					expectedIdx := sceneIdxByID[act.TargetMediaID]
					for _, sent := range act.Sentences {
						if m := rePlayListIdx.FindStringSubmatch(sent); len(m) == 2 {
							if idxVal, err := strconv.Atoi(m[1]); err == nil && idxVal != expectedIdx {
								rep.addIssue(Issue{
									Code:        "PLAYLIST_INDEX_MISMATCH",
									Severity:    "error",
									Category:    "playlist",
									SceneID:     sc.ID,
									SceneLabel:  sc.Label,
									ObjectID:    hs.ID,
									TargetID:    act.TargetMediaID,
									Message:     fmt.Sprintf("Hotspot %s calls setPlayListSelectedIndex(..., %d) but target %q is at medias[%d]", hs.ID, idxVal, tgt.Label, expectedIdx),
									Suggestion:  fmt.Sprintf("Update playlist index from %d to %d via audit_autofix_tour.", idxVal, expectedIdx),
									AutoFixable: true,
								})
							}
						}
					}

					// Check 9: Navigation button visual consistency (size / family / opacity outliers)
					if medHFOV > 0 && hs.HFOV > 0 && (hs.HFOV > medHFOV*2.2 || hs.HFOV < medHFOV*0.35) {
						rep.addIssue(Issue{
							Code:        "HOTSPOT_SIZE_INCONSISTENCY",
							Severity:    "warning",
							Category:    "button_style",
							SceneID:     sc.ID,
							SceneLabel:  sc.Label,
							ObjectID:    hs.ID,
							Message:     fmt.Sprintf("Nav hotspot %s has hfov=%.1f° vs tour median %.1f°", hs.ID, hs.HFOV, medHFOV),
							Suggestion:  fmt.Sprintf("Normalize hotspot hfov closer to %.1f° to maintain visual consistency.", medHFOV),
							AutoFixable: true,
						})
					}
					if domNavFam != "" && hs.LibraryFamily != "" && hs.LibraryFamily != domNavFam {
						rep.addIssue(Issue{
							Code:       "HOTSPOT_FAMILY_INCONSISTENCY",
							Severity:   "info",
							Category:   "button_style",
							SceneID:    sc.ID,
							SceneLabel: sc.Label,
							ObjectID:   hs.ID,
							Message:    fmt.Sprintf("Nav hotspot %s uses library family %q while dominant tour style is %q", hs.ID, hs.LibraryFamily, domNavFam),
						})
					}
				}

				// Check 10: ShowHide target component reference check
				if act.TargetComponentID != "" && proj.DefByRef(act.TargetComponentID) == nil {
					rep.addIssue(Issue{
						Code:       "BROKEN_COMPONENT_REF",
						Severity:   "error",
						Category:   "skin",
						SceneID:    sc.ID,
						SceneLabel: sc.Label,
						ObjectID:   hs.ID,
						TargetID:   act.TargetComponentID,
						Message:    fmt.Sprintf("Hotspot %s action %q targets missing skin component %q", hs.ID, act.Action, act.TargetComponentID),
					})
				}

				// Check 11: External HTTP(S) URLs for offline kiosk readiness
				if strings.HasPrefix(strings.ToLower(act.URL), "http://") || strings.HasPrefix(strings.ToLower(act.URL), "https://") {
					rep.addIssue(Issue{
						Code:       "EXTERNAL_URL_OFFLINE_RISK",
						Severity:   "info",
						Category:   "offline_vr",
						SceneID:    sc.ID,
						SceneLabel: sc.Label,
						ObjectID:   hs.ID,
						Message:    fmt.Sprintf("Hotspot %s links to external URL %q (requires internet for kiosk/offline playback)", hs.ID, act.URL),
					})
				}
			}
		}
	}

	// Check 12: One-way / asymmetric scene connections (A->B without B->A) between walkable rooms
	for i := range edges {
		fromScene := sceneByID[edges[i].FromID]
		if fromScene.Class == "MapPlayer" || fromScene.Class == "PhotoAlbumEditable" {
			// Floorplan pins and album links are one-way navigation menus by design.
			continue
		}
		revKey := edges[i].ToID + "->" + edges[i].FromID
		if edgeExists[revKey] {
			edges[i].Bidirectional = true
		} else {
			rep.OneWayLinkCount++
			rep.addIssue(Issue{
				Code:        "ONE_WAY_CONNECTION",
				Severity:    "warning",
				Category:    "connection",
				SceneID:     edges[i].FromID,
				SceneLabel:  edges[i].FromLabel,
				ObjectID:    edges[i].HotspotID,
				TargetID:    edges[i].ToID,
				Message:     fmt.Sprintf("One-way link: %q -> %q has no return hotspot back to %q", edges[i].FromLabel, edges[i].ToLabel, edges[i].FromLabel),
				Suggestion:  fmt.Sprintf("Add a return hotspot in %q targeting %q (or run audit_autofix_tour with add_reciprocal_links=true).", edges[i].ToLabel, edges[i].FromLabel),
				AutoFixable: true,
			})
		}
	}
	rep.Edges = edges
	rep.EdgeCount = len(edges)

	// Check 13: BFS reachability from start scene (medias[0]) + skin menu buttons -> detect orphaned/unreachable panorama scenes!
	if len(insp.Scenes) > 0 {
		visited := map[string]bool{}
		queue := []string{insp.Scenes[0].ID}
		visited[insp.Scenes[0].ID] = true
		// Skin buttons that directly open a media also make that media reachable
		for _, comp := range insp.SkinComponents {
			for _, act := range comp.Actions {
				if act.TargetMediaID != "" && !visited[act.TargetMediaID] {
					visited[act.TargetMediaID] = true
					queue = append(queue, act.TargetMediaID)
				}
			}
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, nxt := range adj[cur] {
				if !visited[nxt] {
					visited[nxt] = true
					queue = append(queue, nxt)
				}
			}
		}
		for _, sc := range insp.Scenes {
			if sc.Class != "PanoramaEditable" {
				// Auxiliary media (FloorPlan MapPlayer, PhotoAlbum, standalone 3D/Video) are often opened via UI menus/popups
				continue
			}
			if !visited[sc.ID] {
				rep.OrphanSceneCount++
				rep.UnreachableScenes = append(rep.UnreachableScenes, fmt.Sprintf("%s (%s)", sc.Label, sc.ID))
				rep.addIssue(Issue{
					Code:       "UNREACHABLE_SCENE",
					Severity:   "warning",
					Category:   "connection",
					SceneID:    sc.ID,
					SceneLabel: sc.Label,
					Message:    fmt.Sprintf("Scene %q is unreachable via hotspot links from start scene %q", sc.Label, insp.Scenes[0].Label),
					Suggestion: "Add a navigation hotspot leading to this scene (or link it from a floorplan/menu).",
				})
			}
		}
	}

	// Check 14: Skin buttons consistency (broken refs, missing assets, missing actions)
	for _, comp := range insp.SkinComponents {
		if strings.HasSuffix(comp.Class, "Button") {
			if len(comp.Actions) == 0 && comp.Class != "CloseButton" {
				rep.addIssue(Issue{
					Code:       "SKIN_BUTTON_NO_ACTION",
					Severity:   "warning",
					Category:   "skin",
					ObjectID:   comp.ID,
					Message:    fmt.Sprintf("Skin button %s (%s) has no behaviour attached", comp.ID, comp.Name),
				})
			}
			if comp.AssetPath != "" && !filepath.IsAbs(comp.AssetPath) {
				norm := strings.ToLower(strings.ReplaceAll(comp.AssetPath, "\\", "/"))
				if !assetSet[norm] && !assetSet["skin/"+norm] {
					rep.addIssue(Issue{
						Code:       "MISSING_SKIN_ASSET",
						Severity:   "error",
						Category:   "skin",
						ObjectID:   comp.ID,
						Message:    fmt.Sprintf("Skin button %s references missing asset %q", comp.ID, comp.AssetPath),
					})
				}
			}
			for _, act := range comp.Actions {
				if act.TargetComponentID != "" && proj.DefByRef(act.TargetComponentID) == nil {
					rep.addIssue(Issue{
						Code:       "BROKEN_SKIN_BUTTON_TARGET",
						Severity:   "error",
						Category:   "skin",
						ObjectID:   comp.ID,
						TargetID:   act.TargetComponentID,
						Message:    fmt.Sprintf("Skin button %s targets missing component %q", comp.ID, act.TargetComponentID),
					})
				}
				if act.Action == "openPanorama" && act.TargetMediaID != "" {
					if _, ok := sceneByID[act.TargetMediaID]; !ok {
						rep.addIssue(Issue{
							Code:       "BROKEN_SKIN_SCENE_TARGET",
							Severity:   "error",
							Category:   "skin",
							ObjectID:   comp.ID,
							TargetID:   act.TargetMediaID,
							Message:    fmt.Sprintf("Skin button %s targets missing scene %q", comp.ID, act.TargetMediaID),
						})
					}
				}
			}
		}
	}

	rep.MermaidGraph = buildMermaidGraph(insp.Scenes, edges)
	rep.Score = computeHealthScore(rep)
	return rep
}

// AutoFixVTP repairs detected inconsistencies in-place on a loaded .vtp Project (call proj.Save afterwards).
func AutoFixVTP(proj *vtp.Project, opts AutoFixOptions) AutoFixResult {
	res := AutoFixResult{}
	insp := proj.Inspect()
	sceneIdxByID := map[string]int{}
	for _, sc := range insp.Scenes {
		sceneIdxByID[sc.ID] = sc.Index
	}

	// Compute median HFOV for style normalization
	var hfovs []float64
	for _, sc := range insp.Scenes {
		for _, hs := range sc.Hotspots {
			if hs.HFOV > 1 {
				hfovs = append(hfovs, hs.HFOV)
			}
		}
	}
	medHFOV := median(hfovs)
	if medHFOV <= 0 {
		medHFOV = 14
	}

	// Pick dominant existing embedded hotspot asset for newly added reciprocal return links
	domAsset := ""
	assetFreq := map[string]int{}
	for _, sc := range insp.Scenes {
		for _, hs := range sc.Hotspots {
			if hs.AssetPath != "" {
				assetFreq[hs.AssetPath]++
			}
		}
	}
	domAsset = topKey(assetFreq)

	// 1. Fix playlist indices, broken targets, self loops, and hotspot style flags
	for _, sc := range insp.Scenes {
		sceneDef := proj.DefByRef(sc.ID)
		if sceneDef == nil {
			continue
		}
		for _, hs := range sc.Hotspots {
			ovDef := proj.DefByRef(hs.ID)
			if ovDef == nil {
				continue
			}

			shouldDelete := false
			if areas, ok := ovDef["areas"].([]any); ok {
				for _, aRaw := range areas {
					area := proj.DefByRef(fmt.Sprint(aRaw))
					if area == nil {
						continue
					}
					behs, _ := area["behaviours"].([]any)
					for _, bRaw := range behs {
						b, ok := bRaw.(map[string]any)
						if !ok {
							continue
						}
						if vtp.StringVal(b, "action") != "openPanorama" {
							continue
						}
						tgtID := vtp.StripThis(vtp.StringVal(b, "media"))
						tgtIdx, exists := sceneIdxByID[tgtID]
						if !exists && opts.RemoveBrokenTargets {
							shouldDelete = true
							res.BrokenTargetsRemoved++
							res.ActionsLog = append(res.ActionsLog, fmt.Sprintf("Removed hotspot %s in %q targeting missing scene %s", hs.ID, sc.Label, tgtID))
							continue
						}
						if tgtID == sc.ID && opts.RemoveSelfLoops {
							shouldDelete = true
							res.SelfLoopsRemoved++
							res.ActionsLog = append(res.ActionsLog, fmt.Sprintf("Removed self-loop hotspot %s in %q", hs.ID, sc.Label))
							continue
						}
						if exists && opts.FixPlaylistIndices {
							if sents, ok := b["sentences"].([]any); ok {
								for si, sr := range sents {
									if s, ok := sr.(string); ok {
										if m := rePlayListIdx.FindStringSubmatch(s); len(m) == 2 {
											if curIdx, err := strconv.Atoi(m[1]); err == nil && curIdx != tgtIdx {
												sents[si] = rePlayListIdx.ReplaceAllString(s, fmt.Sprintf("setPlayListSelectedIndex(this.mainPlayList, %d)", tgtIdx))
												res.PlaylistIndicesFixed++
												res.ActionsLog = append(res.ActionsLog, fmt.Sprintf("Fixed playlist index %d -> %d on hotspot %s in %q", curIdx, tgtIdx, hs.ID, sc.Label))
											}
										}
									}
								}
							}
						}
					}
				}
			}

			if shouldDelete {
				_ = proj.DeleteHotspot(sc.ID, hs.ID)
				continue
			}

			if opts.NormalizeHotspotStyle {
				changed := false
				if len(hs.Actions) > 0 {
					if !vtp.BoolVal(ovDef, "useHandCursor", true) {
						ovDef["useHandCursor"] = true
						changed = true
					}
					if !vtp.BoolVal(ovDef, "enabledInCardboard", true) {
						ovDef["enabledInCardboard"] = true
						changed = true
					}
				}
				if items, ok := ovDef["items"].([]any); ok {
					for _, itRaw := range items {
						if it, ok := itRaw.(map[string]any); ok {
							if h := vtp.FloatVal(it, "hfov", 0); h > 0 && (h > medHFOV*2.2 || h < medHFOV*0.35) {
								it["hfov"] = math.Round(medHFOV*10) / 10
								changed = true
							}
						}
					}
				}
				if changed {
					res.HotspotsNormalized++
				}
			}
		}
	}

	// 2. Add missing reciprocal return links (B -> A)
	if opts.AddReciprocalLinks {
		rep := AuditVTP(proj, 5.0)
		addedPair := map[string]bool{}
		for _, e := range rep.Edges {
			if e.Bidirectional {
				continue
			}
			pair := e.ToID + "->" + e.FromID
			if addedPair[pair] {
				continue
			}
			addedPair[pair] = true
			retYaw := vtp.NormalizeYaw(e.Yaw + 180)
			retPitch := opts.ReciprocalPitch
			if retPitch == 0 {
				retPitch = e.Pitch
			}
			_, err := proj.SetHotspot(vtp.SetHotspotParams{
				SceneSelector:     e.ToID,
				ActionType:        "openPanorama",
				TargetScene:       e.FromID,
				Yaw:               retYaw,
				Pitch:             retPitch,
				HFOV:              medHFOV,
				Label:             "Back to " + e.FromLabel,
				Tooltip:           e.FromLabel,
				EmbeddedAssetName: domAsset,
			})
			if err == nil {
				res.ReciprocalLinksAdded++
				res.ActionsLog = append(res.ActionsLog, fmt.Sprintf("Added reciprocal return hotspot in %q -> %q at yaw=%.1f, pitch=%.1f", e.ToLabel, e.FromLabel, retYaw, retPitch))
			}
		}
	}

	return res
}

// AuditExportDirectory audits a published HTML5 3DVista tour directory for broken scene links,
// missing media/skin files, offline blockers (http/https external refs), and button inconsistencies.
func AuditExportDirectory(exportDir string) (AuditReport, error) {
	absDir, err := filepath.Abs(exportDir)
	if err != nil {
		return AuditReport{}, err
	}
	th, err := theme.ExtractFromExport(absDir)
	if err != nil {
		return AuditReport{}, err
	}
	rep := AuditReport{
		SourcePath:   absDir,
		SourceKind:   "export",
		TourName:     filepath.Base(absDir),
		ThemeSummary: th,
	}

	var combined strings.Builder
	for _, fn := range []string{"index.htm", "index.html", "script.js", "script_general.js", "script_mobile.js"} {
		if b, err := os.ReadFile(filepath.Join(absDir, fn)); err == nil {
			combined.Write(b)
			combined.WriteByte('\n')
		}
	}
	txt := combined.String()
	if len(txt) == 0 {
		return rep, fmt.Errorf("no 3DVista HTML5 export scripts found in %s", absDir)
	}

	// Count panoramas & hotspots
	rePano := regexp.MustCompile(`"id"\s*:\s*"(panorama_[A-Za-z0-9_]+)"`)
	panoSet := map[string]bool{}
	for _, m := range rePano.FindAllStringSubmatch(txt, -1) {
		panoSet[m[1]] = true
	}
	rep.SceneCount = len(panoSet)

	reHS := regexp.MustCompile(`"class"\s*:\s*"HotspotPanoramaOverlay"`)
	rep.HotspotCount = len(reHS.FindAllStringIndex(txt, -1))

	// Verify referenced media/* and skin/* static files exist on disk (skip tiled {face} templates)
	reAsset := regexp.MustCompile(`"((?:media|skin)/[^"{}\s]+?\.(?:png|jpg|jpeg|webp|mp4|mp3|pdf|glb|gltf))"`)
	checked := map[string]bool{}
	for _, m := range reAsset.FindAllStringSubmatch(txt, 2000) {
		rel := m[1]
		if checked[rel] {
			continue
		}
		checked[rel] = true
		full := filepath.Join(absDir, filepath.FromSlash(rel))
		if _, err := os.Stat(full); err != nil {
			rep.addIssue(Issue{
				Code:     "MISSING_EXPORT_ASSET",
				Severity: "error",
				Category: "asset",
				Message:  fmt.Sprintf("Referenced export file %q is missing from %s", rel, absDir),
			})
		}
	}

	// Check external URLs (offline/kiosk blockers)
	reExt := regexp.MustCompile(`https?://[A-Za-z0-9._:/?=&%-]+`)
	extSeen := map[string]bool{}
	for _, u := range reExt.FindAllString(txt, 200) {
		if strings.Contains(u, "www.w3.org") || strings.Contains(u, "3dvista.com") || extSeen[u] {
			continue
		}
		extSeen[u] = true
		rep.addIssue(Issue{
			Code:     "OFFLINE_EXTERNAL_URL",
			Severity: "warning",
			Category: "offline_vr",
			Message:  fmt.Sprintf("External URL %q may fail in offline/kiosk environments", u),
		})
	}

	rep.Score = computeHealthScore(rep)
	return rep, nil
}

func (r *AuditReport) addIssue(iss Issue) {
	r.Issues = append(r.Issues, iss)
	switch iss.Severity {
	case "error":
		r.ErrorCount++
	case "warning":
		r.WarningCount++
	default:
		r.InfoCount++
	}
}

func computeHealthScore(r AuditReport) int {
	score := 100
	score -= r.ErrorCount * 12
	score -= r.WarningCount * 3
	score -= r.InfoCount / 3
	if score < 0 {
		score = 0
	}
	return score
}

func buildMermaidGraph(scenes []vtp.SceneSummary, edges []GraphEdge) string {
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	alias := map[string]string{}
	for i, sc := range scenes {
		a := fmt.Sprintf("S%d", i+1)
		alias[sc.ID] = a
		lbl := strings.ReplaceAll(sc.Label, `"`, `'`)
		b.WriteString(fmt.Sprintf("  %s[\"%s\"]\n", a, lbl))
	}
	seenPair := map[string]bool{}
	for _, e := range edges {
		a, okA := alias[e.FromID]
		t, okB := alias[e.ToID]
		if !okA || !okB {
			continue
		}
		if e.Bidirectional {
			k1, k2 := a+"<->"+t, t+"<->"+a
			if seenPair[k1] || seenPair[k2] {
				continue
			}
			seenPair[k1] = true
			b.WriteString(fmt.Sprintf("  %s <--> %s\n", a, t))
		} else {
			k := a + "->" + t
			if seenPair[k] {
				continue
			}
			seenPair[k] = true
			b.WriteString(fmt.Sprintf("  %s -. one-way .-> %s\n", a, t))
		}
	}
	return b.String()
}

func median(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	n := len(cp)
	if n%2 == 1 {
		return cp[n/2]
	}
	return (cp[n/2-1] + cp[n/2]) / 2.0
}

func topKey(m map[string]int) string {
	best := ""
	bestN := 0
	for k, v := range m {
		if v > bestN || (v == bestN && k < best) {
			best = k
			bestN = v
		}
	}
	return best
}
