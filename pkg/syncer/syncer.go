package syncer

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/icons"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

const (
	defaultNodeW     = 180
	defaultNodeH     = 80
	defaultBoxW      = 220
	defaultBoxH      = 120
	defaultMargin    = 40
	defaultChildPadT = 40
	defaultChildPadS = 30
	defaultChildPadB = 30
	defaultChildGap  = 40
	defaultStageGap  = 40
)

// Conflict records a label divergence where a manually edited diagram label is
// preserved while data-source-label is updated to the new IR label.
type Conflict struct {
	View        string `json:"view"`
	ElementID   string `json:"element_id"`
	ManualLabel string `json:"manual_label"`
	SourceLabel string `json:"source_label"`
	NewLabel    string `json:"new_label"`
}

// Options configures layout-preserving diagram reconciliation.
type Options struct {
	Prune  bool
	Repo   string
	Commit string
	Detail string
}

// Result holds the reconciled DecodedWorkbook and reconciliation diagnostics.
type Result struct {
	Workbook  *render.DecodedWorkbook `json:"workbook"`
	Conflicts []Conflict              `json:"conflicts"`
	Added     []string                `json:"added"`
	Updated   []string                `json:"updated"`
	Stale     []string                `json:"stale"`
	Pruned    []string                `json:"pruned"`
}

// SyncFile reads an existing .drawio or .drawio.svg file (including compressed
// Draw.io Desktop payloads) and reconciles it against updated DiagramIR.
func SyncFile(existingPath string, updated *ir.DiagramIR, opts Options) (*Result, error) {
	existing, err := render.ReadDiagramFile(existingPath)
	if err != nil {
		return nil, err
	}
	return Sync(existing, updated, opts)
}

// SyncBytes decodes raw .drawio or .drawio.svg bytes and reconciles them against updated DiagramIR.
func SyncBytes(name string, existingData []byte, updated *ir.DiagramIR, opts Options) (*Result, error) {
	existing, err := render.DecodeDiagramBytes(name, existingData)
	if err != nil {
		return nil, err
	}
	return Sync(existing, updated, opts)
}

// Sync reconciles an existing DecodedWorkbook with an updated DiagramIR while
// preserving manual geometry, edge waypoints, custom styles, and manual labels.
func Sync(existing *render.DecodedWorkbook, updated *ir.DiagramIR, opts Options) (*Result, error) {
	if existing == nil {
		return nil, errors.New("existing workbook is nil")
	}
	if updated == nil {
		return nil, errors.New("updated diagram IR is nil")
	}
	if len(updated.Views) == 0 {
		return nil, errors.New("updated diagram IR contains no views")
	}

	repo := firstNonEmpty(opts.Repo, updated.Metadata.Repo, existing.Metadata.Repo)
	commit := firstNonEmpty(opts.Commit, updated.Metadata.Commit, existing.Metadata.Commit)

	host := existing.Host
	if host == "" {
		host = "drawctl"
	}

	res := &Result{
		Workbook: &render.DecodedWorkbook{
			Host: host,
			Metadata: ir.Metadata{
				Title:       firstNonEmpty(updated.Metadata.Title, existing.Metadata.Title),
				Repo:        repo,
				Commit:      commit,
				GeneratedAt: firstNonEmpty(updated.Metadata.GeneratedAt, existing.Metadata.GeneratedAt),
			},
			Diagrams: make([]render.DecodedDiagram, 0, max(len(existing.Diagrams), len(updated.Views))),
		},
		Conflicts: []Conflict{},
		Added:     []string{},
		Updated:   []string{},
		Stale:     []string{},
		Pruned:    []string{},
	}

	matches := matchViewsToDiagrams(existing.Diagrams, updated.Views)
	usedExisting := make([]bool, len(existing.Diagrams))
	reconciledByExistingIdx := make(map[int]render.DecodedDiagram, len(existing.Diagrams))
	var extraNewDiagrams []render.DecodedDiagram

	for viewIdx, view := range updated.Views {
		diagIdx := matches[viewIdx]
		if diagIdx >= 0 {
			usedExisting[diagIdx] = true
			reconciled, err := reconcileDiagram(
				existing.Diagrams[diagIdx],
				view,
				repo,
				commit,
				opts,
				res,
			)
			if err != nil {
				return nil, fmt.Errorf("reconcile view %d (%s): %w", viewIdx, view.Type, err)
			}
			reconciledByExistingIdx[diagIdx] = reconciled
			continue
		}

		newDiag, err := solveNewDiagram(viewIdx, view, repo, commit, opts, res)
		if err != nil {
			return nil, fmt.Errorf("layout new view %d (%s): %w", viewIdx, view.Type, err)
		}
		extraNewDiagrams = append(extraNewDiagrams, newDiag)
	}

	// Preserve tab order of existing diagrams (reconciled or untouched user tabs),
	// then append any newly added views from the updated IR.
	for i, orig := range existing.Diagrams {
		if rec, ok := reconciledByExistingIdx[i]; ok {
			res.Workbook.Diagrams = append(res.Workbook.Diagrams, rec)
		} else {
			res.Workbook.Diagrams = append(res.Workbook.Diagrams, cloneDiagram(orig))
		}
	}
	res.Workbook.Diagrams = append(res.Workbook.Diagrams, extraNewDiagrams...)

	return res, nil
}

func matchViewsToDiagrams(diagrams []render.DecodedDiagram, views []ir.View) []int {
	matches := make([]int, len(views))
	for i := range matches {
		matches[i] = -1
	}
	used := make([]bool, len(diagrams))

	// Pass 1: exact canonical ID (<type>_<idx+1>) or exact ID == view.Type.
	for vi, v := range views {
		canonicalID := fmt.Sprintf("%s_%d", v.Type, vi+1)
		for di, d := range diagrams {
			if used[di] {
				continue
			}
			if strings.EqualFold(d.ID, canonicalID) || strings.EqualFold(d.ID, v.Type) {
				matches[vi] = di
				used[di] = true
				break
			}
		}
	}

	// Pass 2: diagram ID prefix "<type>_" or sequence lifeline heuristic.
	for vi, v := range views {
		if matches[vi] >= 0 {
			continue
		}
		typePrefix := strings.ToLower(v.Type) + "_"
		for di, d := range diagrams {
			if used[di] {
				continue
			}
			if strings.HasPrefix(strings.ToLower(d.ID), typePrefix) {
				matches[vi] = di
				used[di] = true
				break
			}
			if v.Type == ir.ViewSequence && diagramHasLifeline(d) {
				matches[vi] = di
				used[di] = true
				break
			}
		}
	}

	// Pass 3: match by diagram Name == view.Title (or view.Type).
	for vi, v := range views {
		if matches[vi] >= 0 {
			continue
		}
		wantTitle := strings.TrimSpace(v.Title)
		for di, d := range diagrams {
			if used[di] {
				continue
			}
			dName := strings.TrimSpace(d.Name)
			if dName == "" {
				continue
			}
			if (wantTitle != "" && strings.EqualFold(dName, wantTitle)) || strings.EqualFold(dName, v.Type) {
				matches[vi] = di
				used[di] = true
				break
			}
		}
	}

	// Pass 4: single-tab fallback (handles renamed tabs from Draw.io Desktop).
	if len(diagrams) == 1 && len(views) == 1 && matches[0] < 0 && !used[0] {
		matches[0] = 0
	}

	return matches
}

func diagramHasLifeline(d render.DecodedDiagram) bool {
	for _, c := range d.Cells {
		if strings.Contains(strings.ToLower(c.Style), "shape=umllifeline") {
			return true
		}
	}
	return false
}

func solveNewDiagram(
	viewIdx int,
	view ir.View,
	repo, commit string,
	opts Options,
	res *Result,
) (render.DecodedDiagram, error) {
	sv, err := layout.SolveView(view, layout.Options{Detail: opts.Detail})
	if err != nil {
		return render.DecodedDiagram{}, err
	}

	wb := &geometry.SolvedWorkbook{
		Metadata: ir.Metadata{
			Repo:   repo,
			Commit: commit,
		},
		Views: []geometry.SolvedView{*sv},
	}
	raw, err := render.WriteDrawio(wb, render.RenderOptions{Repo: repo, Commit: commit})
	if err != nil {
		return render.DecodedDiagram{}, err
	}
	dw, err := render.DecodeDiagramBytes(view.Type, raw)
	if err != nil {
		return render.DecodedDiagram{}, err
	}
	if len(dw.Diagrams) == 0 {
		return render.DecodedDiagram{}, errors.New("solved diagram produced no tabs")
	}

	diag := dw.Diagrams[0]
	diag.ID = fmt.Sprintf("%s_%d", view.Type, viewIdx+1)
	for _, n := range view.Nodes {
		res.Added = append(res.Added, n.ID)
	}
	for _, e := range view.Edges {
		res.Added = append(res.Added, e.ID)
	}
	if view.Type == ir.ViewSequence {
		for _, e := range sv.Edges {
			res.Added = append(res.Added, e.ID)
		}
	}
	return diag, nil
}

type targetVertex struct {
	ID          string
	Label       string
	Sublabel    string
	Plane       string
	Role        string
	Icon        string
	NetworkZone string
	Provenance  []string
	Parent      string
	IsContainer bool
	IsLifeline  bool
	IsExplicit  bool
	SolvedRect  geometry.Rect
}

func reconcileDiagram(
	orig render.DecodedDiagram,
	view ir.View,
	repo, commit string,
	opts Options,
	res *Result,
) (render.DecodedDiagram, error) {
	sv, err := layout.SolveView(view, layout.Options{Detail: opts.Detail})
	if err != nil {
		return render.DecodedDiagram{}, err
	}

	viewName := firstNonEmpty(orig.Name, view.Title, view.Type, orig.ID)
	out := render.DecodedDiagram{
		ID:     orig.ID,
		Name:   firstNonEmpty(orig.Name, view.Title, view.Type),
		Width:  orig.Width,
		Height: orig.Height,
		Cells:  []render.DecodedCell{},
	}

	// Index existing cells by semantic ID, separating vertices and edges.
	existingVertexByModel := make(map[string]int)
	existingEdgeByModel := make(map[string]int)
	var existingLegendCell *render.DecodedCell
	var existingPhaseBands []render.DecodedCell
	var existingActivations []render.DecodedCell

	for idx, c := range orig.Cells {
		if c.ID == "0" || c.ID == "1" {
			continue
		}
		if c.ID == "legend_box" {
			cp := cloneCell(c)
			existingLegendCell = &cp
			continue
		}
		if strings.HasPrefix(c.ID, "legend_item_") {
			continue
		}
		if isSequencePhaseCell(c) {
			existingPhaseBands = append(existingPhaseBands, cloneCell(c))
			continue
		}
		if isSequenceActivationCell(c) {
			existingActivations = append(existingActivations, cloneCell(c))
			continue
		}

		semID := cellSemanticID(c)
		if semID == "" {
			continue
		}
		if c.Edge {
			if _, exists := existingEdgeByModel[semID]; !exists {
				existingEdgeByModel[semID] = idx
			}
		} else if c.Vertex {
			if _, exists := existingVertexByModel[semID]; !exists {
				existingVertexByModel[semID] = idx
			}
		}
	}

	explicitNodeSet := make(map[string]bool, len(view.Nodes))
	for _, n := range view.Nodes {
		explicitNodeSet[n.ID] = true
	}

	// Decide which synthesized containers (swimlane_*, trust_boundary*, zone_*) to keep/add.
	skipSynthContainer := buildSkippedSynthContainers(sv, explicitNodeSet, existingVertexByModel)

	// Build ordered list of target vertices (containers before children, or lifelines).
	targets := buildTargetVertices(sv, explicitNodeSet, skipSynthContainer)

	matchedOrigIdx := make(map[int]bool)
	reconciledOrig := make(map[int]render.DecodedCell)
	modelToCellID := make(map[string]string, len(targets))
	var addedVertices []targetVertex

	for _, tv := range targets {
		origIdx, ok := existingVertexByModel[tv.ID]
		if !ok {
			addedVertices = append(addedVertices, tv)
			continue
		}

		matchedOrigIdx[origIdx] = true
		cell := cloneCell(orig.Cells[origIdx])
		modelToCellID[tv.ID] = cell.ID

		if cell.DataAttrs == nil {
			cell.DataAttrs = map[string]string{}
		}
		wasStale := strings.EqualFold(cell.DataAttrs["data-stale"], "true")
		delete(cell.DataAttrs, "data-stale")
		if wasStale {
			cell.Style = restoreUnstaleVertexStyle(cell.Style, tv.Role, tv.Plane, tv.IsContainer, tv.IsLifeline)
		}

		newLabel := formatTargetVertexLabel(tv)
		reconcileCellLabel(&cell, viewName, tv.ID, newLabel, &res.Conflicts)

		if err := refreshVertexAttrs(&cell, tv, repo, commit); err != nil {
			return render.DecodedDiagram{}, err
		}

		reconciledOrig[origIdx] = cell
		if tv.IsExplicit {
			res.Updated = append(res.Updated, tv.ID)
		}
	}

	// Reconcile matched edges.
	var addedEdges []geometry.RoutedEdge
	for _, e := range sv.Edges {
		origIdx, ok := existingEdgeByModel[e.ID]
		if !ok {
			addedEdges = append(addedEdges, e)
			continue
		}

		matchedOrigIdx[origIdx] = true
		cell := cloneCell(orig.Cells[origIdx])
		if cell.DataAttrs == nil {
			cell.DataAttrs = map[string]string{}
		}
		wasStale := strings.EqualFold(cell.DataAttrs["data-stale"], "true")
		delete(cell.DataAttrs, "data-stale")
		if wasStale {
			cell.Style = restoreUnstaleEdgeStyle(cell.Style, e)
		}

		if srcCellID, hasSrc := modelToCellID[e.Source]; hasSrc {
			cell.Source = srcCellID
		} else {
			cell.Source = e.Source
		}
		if dstCellID, hasDst := modelToCellID[e.Target]; hasDst {
			cell.Target = dstCellID
		} else {
			cell.Target = e.Target
		}

		newLabel := formatEdgeLabel(e.Label, e.Protocol)
		reconcileCellLabel(&cell, viewName, e.ID, newLabel, &res.Conflicts)
		refreshEdgeAttrs(&cell, e, commit)

		reconciledOrig[origIdx] = cell
		res.Updated = append(res.Updated, e.ID)
	}

	// Identify removed vertices and edges (retain stale by default; delete when Prune is true).
	prunedCellIDs := make(map[string]bool)
	origCellByID := make(map[string]render.DecodedCell, len(orig.Cells))
	for _, c := range orig.Cells {
		origCellByID[c.ID] = c
	}

	for idx, c := range orig.Cells {
		if isSpecialStructuralCell(c) {
			continue
		}
		if matchedOrigIdx[idx] {
			continue
		}

		semID := cellSemanticID(c)
		if opts.Prune {
			prunedCellIDs[c.ID] = true
			if semID != "" {
				res.Pruned = append(res.Pruned, semID)
			}
			continue
		}

		staleCell := cloneCell(c)
		markCellStale(&staleCell)
		reconciledOrig[idx] = staleCell
		if semID != "" {
			res.Stale = append(res.Stale, semID)
		}
	}

	// If a parent container was pruned while one of its matched children survived,
	// reparent the surviving child to the nearest surviving ancestor (or "1") while
	// keeping its absolute canvas position intact.
	if opts.Prune && len(prunedCellIDs) > 0 {
		origAbs := computeAbsRects(orig.Cells)
		for idx, cell := range reconciledOrig {
			if !cell.Vertex || cell.Parent == "" || cell.Parent == "0" || cell.Parent == "1" {
				continue
			}
			if !prunedCellIDs[cell.Parent] {
				continue
			}
			newParent := "1"
			curr := cell.Parent
			seen := map[string]bool{}
			for curr != "" && curr != "0" && curr != "1" && !seen[curr] {
				seen[curr] = true
				if !prunedCellIDs[curr] {
					newParent = curr
					break
				}
				curr = origCellByID[curr].Parent
			}
			absR, hasAbs := origAbs[cell.ID]
			if hasAbs {
				var px, py int
				if newParent != "1" {
					if pr, ok := origAbs[newParent]; ok {
						px, py = pr.X, pr.Y
					}
				}
				if cell.Geometry == nil {
					cell.Geometry = &render.DecodedGeometry{}
				}
				cell.Geometry.X = float64(absR.X - px)
				cell.Geometry.Y = float64(absR.Y - py)
			}
			cell.Parent = newParent
			reconciledOrig[idx] = cell
		}
	}

	// Assemble retained cells in original order (preserving "0" and "1").
	retainedCells := make([]render.DecodedCell, 0, len(orig.Cells))
	for idx, c := range orig.Cells {
		if c.ID == "0" || c.ID == "1" {
			retainedCells = append(retainedCells, cloneCell(c))
			continue
		}
		if updated, ok := reconciledOrig[idx]; ok {
			retainedCells = append(retainedCells, updated)
		}
	}

	// Ensure root cells "0" and "1" exist.
	retainedCells = ensureRootCells(retainedCells)

	// Re-apply sequence phase bands & activations aligned to matched lifelines when present.
	if view.Type == ir.ViewSequence {
		if len(addedVertices) == 0 && len(addedEdges) == 0 && len(res.Stale) == 0 && len(res.Pruned) == 0 {
			retainedCells = append(retainedCells, existingPhaseBands...)
			retainedCells = append(retainedCells, existingActivations...)
		} else {
			retainedCells = append(retainedCells, alignSequenceActivations(existingActivations, retainedCells)...)
			retainedCells = append(retainedCells, existingPhaseBands...)
		}
	}

	var preAbsRects map[string]geometry.Rect
	if view.Type != ir.ViewSequence {
		preAbsRects = computeAbsRects(retainedCells)
		if existingLegendCell != nil && existingLegendCell.Geometry != nil {
			preAbsRects["legend_box"] = geometry.Rect{
				X: int(math.Round(existingLegendCell.Geometry.X)),
				Y: int(math.Round(existingLegendCell.Geometry.Y)),
				W: int(math.Round(existingLegendCell.Geometry.Width)),
				H: int(math.Round(existingLegendCell.Geometry.Height)),
			}
		}
	}

	// Place newly added vertices (nodes, containers, or lifelines).
	if len(addedVertices) > 0 {
		if view.Type == ir.ViewSequence {
			retainedCells, err = placeAddedLifelines(
				retainedCells,
				addedVertices,
				modelToCellID,
				repo,
				commit,
				res,
			)
		} else {
			retainedCells, err = placeAddedVertices(
				retainedCells,
				addedVertices,
				modelToCellID,
				repo,
				commit,
				res,
			)
		}
		if err != nil {
			return render.DecodedDiagram{}, err
		}
	}

	if view.Type == ir.ViewSequence {
		// Extend lifelines for newly added sequence steps BEFORE placing/reconciling
		// the legend so buildReconciledLegend sees the final lifeline heights.
		if len(addedEdges) > 0 {
			retainedCells = placeAddedSequenceSteps(
				retainedCells,
				addedEdges,
				modelToCellID,
				commit,
				res,
			)
		}
		legendCells := buildReconciledLegend(sv, retainedCells, existingLegendCell)
		retainedCells = append(retainedCells, legendCells...)
	} else {
		// Re-emit Legend when 3+ distinct roles exist, avoiding overlap with all vertices
		// so newly added edges also route around the legend box.
		legendCells := buildReconciledLegend(sv, retainedCells, existingLegendCell)
		retainedCells = append(retainedCells, legendCells...)

		postAbsRects := computeAbsRects(retainedCells)
		changedVertexIDs := make(map[string]bool)
		for _, c := range retainedCells {
			if !c.Vertex || c.ID == "0" || c.ID == "1" || strings.HasPrefix(c.ID, "legend_item_") {
				continue
			}
			postR, okPost := postAbsRects[c.ID]
			if !okPost {
				continue
			}
			preR, okPre := preAbsRects[c.ID]
			if !okPre || preR != postR {
				changedVertexIDs[c.ID] = true
			}
		}

		retainedCells = reconcileNonSequenceEdges(
			retainedCells,
			addedEdges,
			modelToCellID,
			changedVertexIDs,
			commit,
			res,
		)
	}

	// Update diagram page dimensions to cover all retained, added, and legend elements.
	maxW, maxH := computeCanvasBounds(retainedCells)
	if out.Width < maxW {
		out.Width = maxW
	}
	if out.Height < maxH {
		out.Height = maxH
	}
	out.Cells = retainedCells
	return out, nil
}

func buildSkippedSynthContainers(
	sv *geometry.SolvedView,
	explicitNodeSet map[string]bool,
	existingVertexByModel map[string]int,
) map[string]bool {
	skip := make(map[string]bool)
	childrenByContainer := make(map[string][]string)
	for _, c := range sv.Containers {
		if c.Parent != "" {
			childrenByContainer[c.Parent] = append(childrenByContainer[c.Parent], c.ID)
		}
	}
	for _, n := range sv.Nodes {
		if n.Parent != "" {
			childrenByContainer[n.Parent] = append(childrenByContainer[n.Parent], n.ID)
		}
	}

	for _, c := range sv.Containers {
		if explicitNodeSet[c.ID] {
			continue
		}
		if _, existsInDiagram := existingVertexByModel[c.ID]; existsInDiagram {
			continue
		}
		for _, childID := range childrenByContainer[c.ID] {
			if _, childExists := existingVertexByModel[childID]; childExists {
				skip[c.ID] = true
				break
			}
		}
	}
	return skip
}

func buildTargetVertices(
	sv *geometry.SolvedView,
	explicitNodeSet map[string]bool,
	skipSynth map[string]bool,
) []targetVertex {
	if sv.Type == ir.ViewSequence {
		targets := make([]targetVertex, 0, len(sv.Lifelines))
		for _, ll := range sv.Lifelines {
			targets = append(targets, targetVertex{
				ID:         ll.NodeID,
				Label:      ll.Label,
				Sublabel:   ll.Sublabel,
				Plane:      ll.Plane,
				Role:       ll.Role,
				Icon:       ll.Icon,
				Provenance: slices.Clone(ll.Provenance),
				IsLifeline: true,
				IsExplicit: explicitNodeSet[ll.NodeID],
				SolvedRect: geometry.Rect{
					X: ll.HeaderRect.X,
					Y: ll.HeaderRect.Y,
					W: ll.HeaderRect.W,
					H: max(80, ll.BottomY-ll.HeaderRect.Y),
				},
			})
		}
		return targets
	}

	parentOverride := make(map[string]string)
	for _, c := range sv.Containers {
		if skipSynth[c.ID] {
			parentOverride[c.ID] = c.Parent
		}
	}
	resolveParent := func(p string) string {
		for p != "" && skipSynth[p] {
			p = parentOverride[p]
		}
		return p
	}

	targets := make([]targetVertex, 0, len(sv.Containers)+len(sv.Nodes))
	for _, c := range sv.Containers {
		if skipSynth[c.ID] {
			continue
		}
		targets = append(targets, targetVertex{
			ID:          c.ID,
			Label:       c.Label,
			Sublabel:    c.Sublabel,
			Plane:       c.Plane,
			Role:        c.Role,
			Icon:        c.Icon,
			NetworkZone: c.NetworkZone,
			Provenance:  slices.Clone(c.Provenance),
			Parent:      resolveParent(c.Parent),
			IsContainer: true,
			IsExplicit:  explicitNodeSet[c.ID],
			SolvedRect:  c.Rect,
		})
	}
	for _, n := range sv.Nodes {
		targets = append(targets, targetVertex{
			ID:          n.ID,
			Label:       n.Label,
			Sublabel:    n.Sublabel,
			Plane:       n.Plane,
			Role:        n.Role,
			Icon:        n.Icon,
			NetworkZone: n.NetworkZone,
			Provenance:  slices.Clone(n.Provenance),
			Parent:      resolveParent(n.Parent),
			IsContainer: false,
			IsExplicit:  explicitNodeSet[n.ID],
			SolvedRect:  n.Rect,
		})
	}
	return targets
}

func reconcileCellLabel(
	cell *render.DecodedCell,
	viewName, elemID, newLabel string,
	conflicts *[]Conflict,
) {
	if cell.DataAttrs == nil {
		cell.DataAttrs = map[string]string{}
	}
	manualLabel := cell.Value
	sourceLabel, hasSource := cell.DataAttrs["data-source-label"]

	switch {
	case manualLabel == newLabel:
		cell.Value = newLabel
		cell.DataAttrs["data-source-label"] = newLabel
	case hasSource && manualLabel == sourceLabel:
		cell.Value = newLabel
		cell.DataAttrs["data-source-label"] = newLabel
	case !hasSource && manualLabel == newLabel:
		cell.Value = newLabel
		cell.DataAttrs["data-source-label"] = newLabel
	default:
		// Manual label diverges from both data-source-label and the new IR label:
		// preserve manual cell.Value, update data-source-label, and record conflict.
		cell.DataAttrs["data-source-label"] = newLabel
		*conflicts = append(*conflicts, Conflict{
			View:        viewName,
			ElementID:   elemID,
			ManualLabel: manualLabel,
			SourceLabel: sourceLabel,
			NewLabel:    newLabel,
		})
	}
}

func refreshVertexAttrs(cell *render.DecodedCell, tv targetVertex, repo, commit string) error {
	if cell.DataAttrs == nil {
		cell.DataAttrs = map[string]string{}
	}
	cell.DataAttrs["data-model-id"] = tv.ID
	if tv.Plane != "" {
		cell.DataAttrs["data-plane"] = tv.Plane
	}
	if tv.Role != "" {
		cell.DataAttrs["data-role"] = tv.Role
	} else {
		delete(cell.DataAttrs, "data-role")
	}

	provJSON, err := encodeProvenance(tv.Provenance)
	if err != nil {
		return fmt.Errorf("element %q provenance: %w", tv.ID, err)
	}
	if provJSON != "" {
		cell.DataAttrs["data-provenance"] = provJSON
	} else {
		delete(cell.DataAttrs, "data-provenance")
	}

	if commit != "" {
		cell.DataAttrs["data-commit"] = commit
	}
	if repo != "" {
		cell.DataAttrs["data-repo"] = repo
	}
	if tv.NetworkZone != "" {
		cell.DataAttrs["data-network-zone"] = tv.NetworkZone
	} else {
		delete(cell.DataAttrs, "data-network-zone")
	}
	if tv.Icon != "" {
		cell.DataAttrs["data-icon"] = tv.Icon
	}
	return nil
}

func formatTargetVertexLabel(tv targetVertex) string {
	if tv.IsLifeline {
		return formatLabel(tv.Label, tv.Sublabel)
	}
	if tv.IsContainer {
		if spec, ok := icons.Resolve(tv.Icon, tv.Role, tv.NetworkZone, tv.Label, tv.Sublabel, nil, true); ok && spec.DrawioGroupStyle != "" {
			return render.FormatGroupHeader(tv.Label, tv.Sublabel)
		}
		return formatLabel(tv.Label, tv.Sublabel)
	}
	_, hasIcon := icons.Resolve(tv.Icon, tv.Role, tv.NetworkZone, tv.Label, tv.Sublabel, nil, false)
	return render.FormatVertexValue(tv.Label, tv.Sublabel, hasIcon)
}

func refreshEdgeAttrs(cell *render.DecodedCell, e geometry.RoutedEdge, commit string) {
	if cell.DataAttrs == nil {
		cell.DataAttrs = map[string]string{}
	}
	cell.DataAttrs["data-model-id"] = e.ID
	if e.Kind != "" {
		cell.DataAttrs["data-kind"] = e.Kind
	}
	if e.Protocol != "" {
		cell.DataAttrs["data-protocol"] = e.Protocol
	} else {
		delete(cell.DataAttrs, "data-protocol")
	}
	if commit != "" {
		cell.DataAttrs["data-commit"] = commit
	}
}

func placeAddedVertices(
	cells []render.DecodedCell,
	added []targetVertex,
	modelToCellID map[string]string,
	repo, commit string,
	res *Result,
) ([]render.DecodedCell, error) {
	// Separate newly added subtrees whose root has no existing parent from nodes
	// added into an existing parent container.
	addedSet := make(map[string]targetVertex, len(added))
	for _, tv := range added {
		addedSet[tv.ID] = tv
	}

	// Group new children under new root containers so a new container + its new
	// children can be staged together cleanly without breaking enclosure.
	// Process nodes whose parent already exists BEFORE staging new top-level
	// containers so existing containers finish expanding before new containers
	// are placed.
	newChildrenByNewParent := make(map[string][]targetVertex)
	var existingParentQueue []targetVertex
	var topLevelQueue []targetVertex
	for _, tv := range added {
		if tv.Parent != "" {
			if _, parentIsNew := addedSet[tv.Parent]; parentIsNew {
				newChildrenByNewParent[tv.Parent] = append(newChildrenByNewParent[tv.Parent], tv)
				continue
			}
			if _, parentExists := modelToCellID[tv.Parent]; parentExists {
				existingParentQueue = append(existingParentQueue, tv)
				continue
			}
		}
		topLevelQueue = append(topLevelQueue, tv)
	}

	absRects := computeAbsRects(cells)
	queue := append(existingParentQueue, topLevelQueue...)

	for _, tv := range queue {
		var err error
		if tv.Parent != "" {
			if parentCellID, ok := modelToCellID[tv.Parent]; ok {
				if _, hasRect := absRects[parentCellID]; hasRect {
					cells, err = placeNodeInsideExistingParent(
						cells,
						tv,
						parentCellID,
						newChildrenByNewParent,
						modelToCellID,
						absRects,
						repo,
						commit,
						res,
					)
					if err != nil {
						return nil, err
					}
					continue
				}
			}
		}

		cells, err = placeTopLevelStagingItem(
			cells,
			tv,
			newChildrenByNewParent,
			modelToCellID,
			absRects,
			repo,
			commit,
			res,
		)
		if err != nil {
			return nil, err
		}
	}

	return cells, nil
}

func placeNodeInsideExistingParent(
	cells []render.DecodedCell,
	tv targetVertex,
	parentCellID string,
	newChildrenByNewParent map[string][]targetVertex,
	modelToCellID map[string]string,
	absRects map[string]geometry.Rect,
	repo, commit string,
	res *Result,
) ([]render.DecodedCell, error) {
	parentRect := absRects[parentCellID]
	w := tv.SolvedRect.W
	h := tv.SolvedRect.H
	if w <= 0 {
		w = defaultNodeW
		if tv.IsContainer {
			w = defaultBoxW
		}
	}
	if h <= 0 {
		h = defaultNodeH
		if tv.IsContainer {
			h = defaultBoxH
		}
	}
	w = geometry.Snap(w)
	h = geometry.Snap(h)

	// Find bounding area of existing children inside parentCellID.
	childRects := make([]geometry.Rect, 0)
	maxChildBottom := parentRect.Y + defaultChildPadT - defaultChildGap
	lastRowY := parentRect.Y + defaultChildPadT
	lastRowRight := parentRect.X + defaultChildPadS - defaultChildGap

	for _, c := range cells {
		if !c.Vertex || c.Parent != parentCellID {
			continue
		}
		cr, ok := absRects[c.ID]
		if !ok {
			continue
		}
		if len(childRects) == 0 {
			lastRowY = cr.Y
			lastRowRight = cr.Right()
		} else if cr.Y > lastRowY {
			lastRowY = cr.Y
			lastRowRight = cr.Right()
		} else if cr.Y == lastRowY && cr.Right() > lastRowRight {
			lastRowRight = cr.Right()
		}
		if cr.Bottom() > maxChildBottom {
			maxChildBottom = cr.Bottom()
		}
		childRects = append(childRects, cr)
	}

	// Build obstacle list excluding ancestors of parentCellID and parentCellID itself.
	ancestors := collectAncestorSet(cells, parentCellID)
	obstacles := collectNonAncestorRects(cells, absRects, ancestors)

	// Candidate 1: empty parent -> top-left inside parent.
	// Candidate 2: horizontal right-hand expansion along lastRowY (including expanding
	// parent rightward when it does not overlap any sibling or obstacle).
	// Candidate 3: new staging rows below existing children inside parent.
	// Candidate 4: horizontal right-hand columns along top child row.
	var placed geometry.Rect
	found := false

	if len(childRects) == 0 {
		cand := geometry.Rect{
			X: geometry.Snap(parentRect.X + defaultChildPadS),
			Y: geometry.Snap(parentRect.Y + defaultChildPadT),
			W: w,
			H: h,
		}
		if !overlapsAnyWithMargin(cand, obstacles, 10) &&
			!containerChainExpansionOverlapsSibling(cells, absRects, parentCellID, cand) {
			placed = cand
			found = true
		}
	} else {
		for col := 0; col < 12 && !found; col++ {
			candRight := geometry.Rect{
				X: geometry.Snap(lastRowRight + defaultChildGap + col*(w+defaultChildGap)),
				Y: geometry.Snap(lastRowY),
				W: w,
				H: h,
			}
			if overlapsAnyWithMargin(candRight, obstacles, 10) {
				continue
			}
			if !containerChainExpansionOverlapsSibling(cells, absRects, parentCellID, candRight) {
				placed = candRight
				found = true
			}
		}
	}

	if !found {
		rowY := geometry.Snap(maxChildBottom + defaultChildGap)
		if len(childRects) == 0 {
			rowY = geometry.Snap(parentRect.Y + defaultChildPadT)
		}
		for row := 0; row < 10 && !found; row++ {
			candY := geometry.Snap(rowY + row*(h+defaultChildGap))
			for col := 0; col < 10; col++ {
				candX := geometry.Snap(parentRect.X + defaultChildPadS + col*(w+defaultChildGap))
				cand := geometry.Rect{X: candX, Y: candY, W: w, H: h}
				if overlapsAnyWithMargin(cand, obstacles, 10) {
					continue
				}
				if !containerChainExpansionOverlapsSibling(cells, absRects, parentCellID, cand) {
					placed = cand
					found = true
					break
				}
			}
		}
	}

	if !found && len(childRects) > 0 {
		topRowY := geometry.Snap(parentRect.Y + defaultChildPadT)
		for col := 0; col < 12 && !found; col++ {
			candX := geometry.Snap(parentRect.X + defaultChildPadS + col*(w+defaultChildGap))
			cand := geometry.Rect{X: candX, Y: topRowY, W: w, H: h}
			if overlapsAnyWithMargin(cand, obstacles, 10) {
				continue
			}
			if !containerChainExpansionOverlapsSibling(cells, absRects, parentCellID, cand) {
				placed = cand
				found = true
			}
		}
	}

	if !found {
		// Fallback: never knowingly expand a parent container over an existing sibling.
		// Prefer rightward placement along lastRowY if unobstructed horizontally, otherwise
		// bottom staging row, and shift colliding siblings cleanly out of the way.
		picked := false
		if len(childRects) > 0 {
			candRight := geometry.Rect{
				X: geometry.Snap(lastRowRight + defaultChildGap),
				Y: geometry.Snap(lastRowY),
				W: w,
				H: h,
			}
			if !overlapsAnyWithMargin(candRight, obstacles, 10) {
				placed = candRight
				picked = true
			}
		}
		if !picked {
			candY := geometry.Snap(maxChildBottom + defaultChildGap)
			if len(childRects) == 0 {
				candY = geometry.Snap(parentRect.Y + defaultChildPadT)
			}
			candX := geometry.Snap(parentRect.X + defaultChildPadS)
			for col := 0; col < 20; col++ {
				cand := geometry.Rect{
					X: geometry.Snap(candX + col*(w+defaultChildGap)),
					Y: candY,
					W: w,
					H: h,
				}
				if !overlapsAnyWithMargin(cand, obstacles, 10) {
					placed = cand
					picked = true
					break
				}
			}
			if !picked {
				placed = geometry.Rect{X: candX, Y: candY, W: w, H: h}
			}
		}
		cells = expandContainerChainAndShift(cells, absRects, parentCellID, placed)
	} else {
		// Expand parent (and any ancestors) so placed lies strictly inside with required padding.
		cells = expandContainerChain(cells, absRects, parentCellID, placed)
	}
	updatedParentRect := absRects[parentCellID]

	cell, err := buildNewVertexCell(tv, parentCellID, geometry.Rect{
		X: geometry.Snap(placed.X - updatedParentRect.X),
		Y: geometry.Snap(placed.Y - updatedParentRect.Y),
		W: placed.W,
		H: placed.H,
	}, repo, commit)
	if err != nil {
		return nil, err
	}
	cells = append(cells, cell)
	absRects[cell.ID] = placed
	modelToCellID[tv.ID] = cell.ID
	if tv.IsExplicit {
		res.Added = append(res.Added, tv.ID)
	}

	// Add any nested children of this newly added container recursively.
	return appendNewSubtreeChildren(
		cells,
		tv,
		cell.ID,
		placed,
		newChildrenByNewParent,
		modelToCellID,
		absRects,
		repo,
		commit,
		res,
	)
}

func placeTopLevelStagingItem(
	cells []render.DecodedCell,
	tv targetVertex,
	newChildrenByNewParent map[string][]targetVertex,
	modelToCellID map[string]string,
	absRects map[string]geometry.Rect,
	repo, commit string,
	res *Result,
) ([]render.DecodedCell, error) {
	w := tv.SolvedRect.W
	h := tv.SolvedRect.H
	if w <= 0 {
		w = defaultNodeW
		if tv.IsContainer {
			w = defaultBoxW
		}
	}
	if h <= 0 {
		h = defaultNodeH
		if tv.IsContainer {
			h = defaultBoxH
		}
	}
	w = geometry.Snap(w)
	h = geometry.Snap(h)

	// Determine staging anchor relative to existing nodes in the same plane/tier.
	hasPlanePeer := false
	planeMinY := math.MaxInt
	planeMaxRight := defaultMargin
	maxCanvasRight := defaultMargin
	maxCanvasBottom := defaultMargin

	var obstacles []geometry.Rect
	for _, c := range cells {
		if !c.Vertex || c.ID == "0" || c.ID == "1" {
			continue
		}
		r, ok := absRects[c.ID]
		if !ok || r.W <= 0 || r.H <= 0 {
			continue
		}
		obstacles = append(obstacles, r)
		if r.Right() > maxCanvasRight {
			maxCanvasRight = r.Right()
		}
		if r.Bottom() > maxCanvasBottom {
			maxCanvasBottom = r.Bottom()
		}
		if strings.EqualFold(c.DataAttrs["data-plane"], tv.Plane) {
			if !hasPlanePeer || r.Y < planeMinY {
				planeMinY = r.Y
			}
			if r.Right() > planeMaxRight {
				planeMaxRight = r.Right()
			}
			hasPlanePeer = true
		}
	}

	var startX, startY int
	if hasPlanePeer {
		startX = geometry.Snap(planeMaxRight + defaultStageGap)
		startY = geometry.Snap(planeMinY)
	} else {
		startX = defaultMargin
		startY = geometry.Snap(maxCanvasBottom + defaultStageGap)
		if len(obstacles) == 0 {
			startY = defaultMargin
		}
	}

	rowLimitX := max(1400, geometry.Snap(maxCanvasRight+w+defaultStageGap+40))
	var placed geometry.Rect
	found := false

	// First scan horizontally along the target tier band, then wrap to staging rows below.
	for attempt := 0; attempt < 40 && !found; attempt++ {
		cy := geometry.Snap(startY + attempt*(h+defaultStageGap))
		if attempt > 0 && hasPlanePeer {
			// On wrapped staging rows below the tier, align cleanly from left margin.
			startX = defaultMargin
		}
		for cx := startX; cx+w <= rowLimitX; cx += geometry.Snap(w/2 + defaultStageGap) {
			cand := geometry.Rect{X: geometry.Snap(cx), Y: cy, W: w, H: h}
			if !overlapsAnyWithMargin(cand, obstacles, 20) {
				placed = cand
				found = true
				break
			}
		}
	}

	if !found {
		placed = geometry.Rect{
			X: defaultMargin,
			Y: geometry.Snap(maxCanvasBottom + defaultStageGap),
			W: w,
			H: h,
		}
	}

	cell, err := buildNewVertexCell(tv, "1", placed, repo, commit)
	if err != nil {
		return nil, err
	}
	cells = append(cells, cell)
	absRects[cell.ID] = placed
	modelToCellID[tv.ID] = cell.ID
	if tv.IsExplicit {
		res.Added = append(res.Added, tv.ID)
	}

	return appendNewSubtreeChildren(
		cells,
		tv,
		cell.ID,
		placed,
		newChildrenByNewParent,
		modelToCellID,
		absRects,
		repo,
		commit,
		res,
	)
}

func appendNewSubtreeChildren(
	cells []render.DecodedCell,
	parentTV targetVertex,
	parentCellID string,
	parentAbsRect geometry.Rect,
	newChildrenByNewParent map[string][]targetVertex,
	modelToCellID map[string]string,
	absRects map[string]geometry.Rect,
	repo, commit string,
	res *Result,
) ([]render.DecodedCell, error) {
	children := newChildrenByNewParent[parentTV.ID]
	for _, ch := range children {
		relX := geometry.Snap(ch.SolvedRect.X - parentTV.SolvedRect.X)
		relY := geometry.Snap(ch.SolvedRect.Y - parentTV.SolvedRect.Y)
		if relX < defaultChildPadS {
			relX = defaultChildPadS
		}
		if relY < defaultChildPadT {
			relY = defaultChildPadT
		}
		cw := geometry.Snap(max(defaultNodeW, ch.SolvedRect.W))
		chH := geometry.Snap(max(defaultNodeH, ch.SolvedRect.H))
		if ch.IsContainer {
			cw = geometry.Snap(max(defaultBoxW, ch.SolvedRect.W))
			chH = geometry.Snap(max(defaultBoxH, ch.SolvedRect.H))
		}
		absChild := geometry.Rect{
			X: parentAbsRect.X + relX,
			Y: parentAbsRect.Y + relY,
			W: cw,
			H: chH,
		}
		cells = expandContainerChainAndShift(cells, absRects, parentCellID, absChild)
		updatedParent := absRects[parentCellID]

		childCell, err := buildNewVertexCell(ch, parentCellID, geometry.Rect{
			X: geometry.Snap(absChild.X - updatedParent.X),
			Y: geometry.Snap(absChild.Y - updatedParent.Y),
			W: absChild.W,
			H: absChild.H,
		}, repo, commit)
		if err != nil {
			return nil, err
		}
		cells = append(cells, childCell)
		absRects[childCell.ID] = absChild
		modelToCellID[ch.ID] = childCell.ID
		if ch.IsExplicit {
			res.Added = append(res.Added, ch.ID)
		}

		var errSub error
		cells, errSub = appendNewSubtreeChildren(
			cells,
			ch,
			childCell.ID,
			absChild,
			newChildrenByNewParent,
			modelToCellID,
			absRects,
			repo,
			commit,
			res,
		)
		if errSub != nil {
			return nil, errSub
		}
	}
	return cells, nil
}

func placeAddedLifelines(
	cells []render.DecodedCell,
	added []targetVertex,
	modelToCellID map[string]string,
	repo, commit string,
	res *Result,
) ([]render.DecodedCell, error) {
	maxRight := defaultMargin - 120
	headerY := defaultMargin
	lifelineH := 260

	for _, c := range cells {
		if !c.Vertex || c.Geometry == nil || c.ID == "0" || c.ID == "1" {
			continue
		}
		if strings.Contains(strings.ToLower(c.Style), "shape=umllifeline") {
			r := int(math.Round(c.Geometry.X + c.Geometry.Width))
			if r > maxRight {
				maxRight = r
			}
			headerY = geometry.Snap(int(math.Round(c.Geometry.Y)))
			if int(math.Round(c.Geometry.Height)) > lifelineH {
				lifelineH = geometry.Snap(int(math.Round(c.Geometry.Height)))
			}
		}
	}

	for _, tv := range added {
		x := geometry.Snap(maxRight + 120)
		if x < defaultMargin {
			x = defaultMargin
		}
		w := 160
		h := max(lifelineH, tv.SolvedRect.H)
		cell, err := buildNewVertexCell(tv, "1", geometry.Rect{X: x, Y: headerY, W: w, H: h}, repo, commit)
		if err != nil {
			return nil, err
		}
		cells = append(cells, cell)
		modelToCellID[tv.ID] = cell.ID
		if tv.IsExplicit {
			res.Added = append(res.Added, tv.ID)
		}
		maxRight = x + w
	}
	return cells, nil
}

func placeAddedSequenceSteps(
	cells []render.DecodedCell,
	addedEdges []geometry.RoutedEdge,
	modelToCellID map[string]string,
	commit string,
	res *Result,
) []render.DecodedCell {
	absRects := computeAbsRects(cells)
	maxStepY := 100
	for _, c := range cells {
		if !c.Edge {
			continue
		}
		for _, pt := range c.Points {
			if pt.Y > maxStepY {
				maxStepY = pt.Y
			}
		}
	}
	for _, c := range cells {
		if c.Vertex && strings.Contains(strings.ToLower(c.Style), "shape=umllifeline") {
			if r, ok := absRects[c.ID]; ok && r.Y+60+20 > maxStepY {
				if maxStepY < r.Y+80 {
					maxStepY = r.Y + 80
				}
			}
		}
	}

	curY := geometry.Snap(maxStepY + 60)
	for _, e := range addedEdges {
		srcID := firstNonEmpty(modelToCellID[e.Source], e.Source)
		dstID := firstNonEmpty(modelToCellID[e.Target], e.Target)
		srcRect := absRects[srcID]
		dstRect := absRects[dstID]
		srcX := geometry.Snap(srcRect.X + srcRect.W/2)
		dstX := geometry.Snap(dstRect.X + dstRect.W/2)

		var pts []geometry.Point
		if srcID == dstID {
			pts = []geometry.Point{
				{X: srcX, Y: curY},
				{X: srcX + 60, Y: curY},
				{X: srcX + 60, Y: curY + 40},
				{X: srcX, Y: curY + 40},
			}
			curY = geometry.Snap(curY + 90)
		} else {
			pts = []geometry.Point{
				{X: srcX, Y: curY},
				{X: dstX, Y: curY},
			}
			curY = geometry.Snap(curY + 60)
		}

		eCopy := e
		eCopy.Waypoints = pts
		cell := buildNewEdgeCell(eCopy, srcID, dstID, commit)
		cells = append(cells, cell)
		res.Added = append(res.Added, e.ID)
	}

	// Ensure all lifelines extend below the newly added steps.
	minBottom := geometry.Snap(curY + 20)
	for i := range cells {
		if cells[i].Vertex && strings.Contains(strings.ToLower(cells[i].Style), "shape=umllifeline") && cells[i].Geometry != nil {
			top := int(math.Round(cells[i].Geometry.Y))
			if top+int(math.Round(cells[i].Geometry.Height)) < minBottom {
				cells[i].Geometry.Height = float64(minBottom - top)
			}
		}
	}

	// Recompute exitY and entryY on ALL sequence edges so .drawio XML port ratios
	// remain accurate after lifeline extension.
	lifelineBounds := make(map[string]struct{ top, height float64 })
	for _, c := range cells {
		if c.Vertex && strings.Contains(strings.ToLower(c.Style), "shape=umllifeline") && c.Geometry != nil && c.Geometry.Height > 0 {
			lifelineBounds[c.ID] = struct{ top, height float64 }{
				top:    c.Geometry.Y,
				height: c.Geometry.Height,
			}
		}
	}
	for i := range cells {
		if !cells[i].Edge || len(cells[i].Points) == 0 {
			continue
		}
		updates := map[string]string{}
		if src, ok := lifelineBounds[cells[i].Source]; ok && src.height > 0 {
			exitY := (float64(cells[i].Points[0].Y) - src.top) / src.height
			updates["exitY"] = formatFloat(exitY)
		}
		if dst, ok := lifelineBounds[cells[i].Target]; ok && dst.height > 0 {
			lastPt := cells[i].Points[len(cells[i].Points)-1]
			entryY := (float64(lastPt.Y) - dst.top) / dst.height
			updates["entryY"] = formatFloat(entryY)
		}
		if len(updates) > 0 {
			cells[i].Style = setStyleProps(cells[i].Style, updates)
		}
	}

	return cells
}

func reconcileNonSequenceEdges(
	cells []render.DecodedCell,
	addedEdges []geometry.RoutedEdge,
	modelToCellID map[string]string,
	changedVertexIDs map[string]bool,
	commit string,
	res *Result,
) []render.DecodedCell {
	absRects := computeAbsRects(cells)
	hasChild := make(map[string]bool)
	for _, c := range cells {
		if c.Vertex && c.Parent != "" && c.Parent != "0" && c.Parent != "1" {
			hasChild[c.Parent] = true
		}
	}

	// Build PositionedNode and ContainerBox views of all current vertices so the
	// shared orthogonal corridor router routes invalidated & new edges cleanly.
	var posNodes []geometry.PositionedNode
	var containers []geometry.ContainerBox
	posNodeMap := make(map[string]geometry.PositionedNode)
	containerMap := make(map[string]geometry.ContainerBox)

	for _, c := range cells {
		if !c.Vertex || c.ID == "0" || c.ID == "1" {
			continue
		}
		r, ok := absRects[c.ID]
		if !ok || r.W <= 0 || r.H <= 0 {
			continue
		}
		parent := c.Parent
		if parent == "1" || parent == "0" {
			parent = ""
		}
		if isContainerCell(c) || hasChild[c.ID] {
			box := geometry.ContainerBox{
				ID:     c.ID,
				Parent: parent,
				Rect:   r,
			}
			containers = append(containers, box)
			containerMap[c.ID] = box
		} else {
			node := geometry.PositionedNode{
				ID:     c.ID,
				Parent: parent,
				Rect:   r,
			}
			posNodes = append(posNodes, node)
			posNodeMap[c.ID] = node
		}
	}

	// Detect existing non-stale edges whose geometry became invalid due to shifted/
	// expanded/added vertices or legend relocation, while preserving valid manual edges.
	var invalidatedIndices []int
	if len(changedVertexIDs) > 0 {
		for i, c := range cells {
			if isEdgeGeometryInvalidated(c, posNodeMap, containerMap, changedVertexIDs) {
				invalidatedIndices = append(invalidatedIndices, i)
			}
		}
	}

	if len(invalidatedIndices) == 0 && len(addedEdges) == 0 {
		return cells
	}

	irEdges := make([]ir.Edge, 0, len(invalidatedIndices)+len(addedEdges))
	rerouteCellIdx := make(map[string]int, len(invalidatedIndices))
	usedRouteIDs := make(map[string]bool, len(invalidatedIndices)+len(addedEdges))

	for _, idx := range invalidatedIndices {
		c := cells[idx]
		routeID := c.ID
		if routeID == "" || usedRouteIDs[routeID] {
			routeID = fmt.Sprintf("__reroute_%d", idx)
		}
		usedRouteIDs[routeID] = true
		rerouteCellIdx[routeID] = idx
		irEdges = append(irEdges, ir.Edge{
			ID:       routeID,
			Source:   c.Source,
			Target:   c.Target,
			Label:    c.Value,
			Protocol: c.DataAttrs["data-protocol"],
			Kind:     c.DataAttrs["data-kind"],
		})
	}

	addedOrigID := make(map[string]string, len(addedEdges))
	for i, e := range addedEdges {
		srcID := firstNonEmpty(modelToCellID[e.Source], e.Source)
		dstID := firstNonEmpty(modelToCellID[e.Target], e.Target)
		routeID := e.ID
		if routeID == "" || usedRouteIDs[routeID] {
			routeID = fmt.Sprintf("__add_%d_%s", i, e.ID)
		}
		usedRouteIDs[routeID] = true
		addedOrigID[routeID] = e.ID
		irEdges = append(irEdges, ir.Edge{
			ID:       routeID,
			Source:   srcID,
			Target:   dstID,
			Label:    e.Label,
			Protocol: e.Protocol,
			Kind:     e.Kind,
		})
	}

	routed := layout.RouteOrthogonalCorridorsWithParents(irEdges, posNodes, containers)
	for _, re := range routed {
		if idx, isReroute := rerouteCellIdx[re.ID]; isReroute {
			cells[idx].Points = slices.Clone(re.Waypoints)
			cells[idx].Style = setStyleProps(cells[idx].Style, map[string]string{
				"exitX":  formatFloat(re.ExitX),
				"exitY":  formatFloat(re.ExitY),
				"entryX": formatFloat(re.EntryX),
				"entryY": formatFloat(re.EntryY),
			})
			continue
		}
		reCopy := re
		if origID, ok := addedOrigID[re.ID]; ok {
			reCopy.ID = origID
		}
		cell := buildNewEdgeCell(reCopy, reCopy.Source, reCopy.Target, commit)
		cells = append(cells, cell)
		res.Added = append(res.Added, reCopy.ID)
	}
	return cells
}

func isEdgeGeometryInvalidated(
	c render.DecodedCell,
	posNodeMap map[string]geometry.PositionedNode,
	containerMap map[string]geometry.ContainerBox,
	changedVertexIDs map[string]bool,
) bool {
	if !c.Edge || strings.EqualFold(c.DataAttrs["data-stale"], "true") {
		return false
	}

	endpointChanged := changedVertexIDs[c.Source] || changedVertexIDs[c.Target]
	poly := buildSyncEdgePolyline(c, posNodeMap, containerMap)
	if len(poly) < 2 {
		return false
	}

	srcAnc := syncAncestorSet(c.Source, posNodeMap, containerMap)
	dstAnc := syncAncestorSet(c.Target, posNodeMap, containerMap)

	for s := 0; s < len(poly)-1; s++ {
		p1, p2 := poly[s], poly[s+1]
		if p1 == p2 {
			continue
		}
		if p1.X != p2.X && p1.Y != p2.Y {
			if endpointChanged {
				return true
			}
			continue
		}
		for id, n := range posNodeMap {
			if id == c.Source || id == c.Target {
				continue
			}
			if syncSegIntersectsRectInterior(p1, p2, n.Rect) {
				if endpointChanged || changedVertexIDs[id] {
					return true
				}
			}
		}
		for id, box := range containerMap {
			if id == c.Source || id == c.Target || srcAnc[id] || dstAnc[id] {
				continue
			}
			if syncSegIntersectsRectInterior(p1, p2, box.Rect) {
				if endpointChanged || changedVertexIDs[id] {
					return true
				}
			}
		}
	}
	return false
}

func buildSyncEdgePolyline(
	c render.DecodedCell,
	posNodeMap map[string]geometry.PositionedNode,
	containerMap map[string]geometry.ContainerBox,
) []geometry.Point {
	lookup := func(id string) (geometry.Rect, bool) {
		if n, ok := posNodeMap[id]; ok {
			return n.Rect, true
		}
		if b, ok := containerMap[id]; ok {
			return b.Rect, true
		}
		return geometry.Rect{}, false
	}

	exitX, _ := parseSyncStyleFloat(c.Style, "exitX")
	exitY, _ := parseSyncStyleFloat(c.Style, "exitY")
	entryX, _ := parseSyncStyleFloat(c.Style, "entryX")
	entryY, _ := parseSyncStyleFloat(c.Style, "entryY")

	var start, end geometry.Point
	var hasStart, hasEnd bool
	if r, ok := lookup(c.Source); ok {
		start = r.PortPoint(exitX, exitY)
		hasStart = true
	}
	if r, ok := lookup(c.Target); ok {
		end = r.PortPoint(entryX, entryY)
		hasEnd = true
	}

	pts := make([]geometry.Point, 0, len(c.Points)+2)
	if hasStart && (len(c.Points) == 0 || c.Points[0] != start) {
		pts = append(pts, start)
	}
	for _, wp := range c.Points {
		if len(pts) == 0 || pts[len(pts)-1] != wp {
			pts = append(pts, wp)
		}
	}
	if hasEnd && (len(pts) == 0 || pts[len(pts)-1] != end) {
		pts = append(pts, end)
	}
	return pts
}

func parseSyncStyleFloat(style, key string) (float64, bool) {
	for _, tok := range parseStyleTokens(style) {
		k, v, ok := strings.Cut(tok, "=")
		if ok && strings.TrimSpace(k) == key {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func syncAncestorSet(
	id string,
	posNodeMap map[string]geometry.PositionedNode,
	containerMap map[string]geometry.ContainerBox,
) map[string]bool {
	out := map[string]bool{}
	var parent string
	if n, ok := posNodeMap[id]; ok {
		parent = n.Parent
	} else if b, ok := containerMap[id]; ok {
		parent = b.Parent
	}
	for parent != "" {
		if out[parent] {
			break
		}
		out[parent] = true
		b, ok := containerMap[parent]
		if !ok {
			break
		}
		parent = b.Parent
	}
	return out
}

func syncSegIntersectsRectInterior(p1, p2 geometry.Point, r geometry.Rect) bool {
	if p1.Y == p2.Y {
		y := p1.Y
		if y <= r.Y || y >= r.Bottom() {
			return false
		}
		minX, maxX := min(p1.X, p2.X), max(p1.X, p2.X)
		return maxX > r.X && minX < r.Right()
	}
	if p1.X == p2.X {
		x := p1.X
		if x <= r.X || x >= r.Right() {
			return false
		}
		minY, maxY := min(p1.Y, p2.Y), max(p1.Y, p2.Y)
		return maxY > r.Y && minY < r.Bottom()
	}
	return false
}

func buildReconciledLegend(
	sv *geometry.SolvedView,
	cells []render.DecodedCell,
	existingLegend *render.DecodedCell,
) []render.DecodedCell {
	if len(sv.Legend) < 3 {
		return nil
	}

	legendCols := min(len(sv.Legend), 4)
	legendRows := (len(sv.Legend) + legendCols - 1) / legendCols
	legendW := geometry.Snap(max(320, legendCols*140+40))
	legendH := geometry.Snap(30 + legendRows*30 + 10)

	absRects := computeAbsRects(cells)
	var allVertexRects []geometry.Rect
	maxBottom := defaultMargin
	for _, c := range cells {
		if !c.Vertex || c.ID == "0" || c.ID == "1" {
			continue
		}
		if r, ok := absRects[c.ID]; ok && r.W > 0 && r.H > 0 {
			allVertexRects = append(allVertexRects, r)
			if r.Bottom() > maxBottom {
				maxBottom = r.Bottom()
			}
		}
	}

	legendRect := geometry.Rect{
		X: defaultMargin,
		Y: geometry.Snap(maxBottom + 40),
		W: legendW,
		H: legendH,
	}
	if existingLegend != nil && existingLegend.Geometry != nil {
		cand := geometry.Rect{
			X: geometry.Snap(int(math.Round(existingLegend.Geometry.X))),
			Y: geometry.Snap(int(math.Round(existingLegend.Geometry.Y))),
			W: legendW,
			H: legendH,
		}
		if !overlapsAnyWithMargin(cand, allVertexRects, 10) {
			legendRect = cand
		}
	}

	boxStyle := "swimlane;fontStyle=1;startSize=24;fillColor=#ffffff;strokeColor=#999999;rounded=1;arcSize=8;"
	if existingLegend != nil && existingLegend.Style != "" {
		boxStyle = existingLegend.Style
	}

	out := make([]render.DecodedCell, 0, 1+len(sv.Legend))
	out = append(out, render.DecodedCell{
		ID:     "legend_box",
		Value:  "Legend",
		Style:  boxStyle,
		Parent: "1",
		Vertex: true,
		Geometry: &render.DecodedGeometry{
			X:      float64(legendRect.X),
			Y:      float64(legendRect.Y),
			Width:  float64(legendRect.W),
			Height: float64(legendRect.H),
		},
	})

	for idx, item := range sv.Legend {
		col := idx % legendCols
		row := idx / legendCols
		out = append(out, render.DecodedCell{
			ID:     fmt.Sprintf("legend_item_%s", item.Role),
			Value:  item.Label,
			Style:  fmt.Sprintf("rounded=1;whiteSpace=wrap;html=1;fillColor=%s;strokeColor=#666666;fontSize=11;", item.Color),
			Parent: "legend_box",
			Vertex: true,
			Geometry: &render.DecodedGeometry{
				X:      float64(10 + col*140),
				Y:      float64(30 + row*30),
				Width:  120,
				Height: 20,
			},
		})
	}
	return out
}

func alignSequenceActivations(activations []render.DecodedCell, cells []render.DecodedCell) []render.DecodedCell {
	if len(activations) == 0 {
		return nil
	}
	absRects := computeAbsRects(cells)
	out := make([]render.DecodedCell, 0, len(activations))
	for _, ab := range activations {
		idx := strings.Index(ab.ID, "_act_")
		if idx <= 0 || ab.Geometry == nil {
			continue
		}
		nodeID := ab.ID[:idx]
		r, ok := absRects[nodeID]
		if !ok {
			continue
		}
		cp := cloneCell(ab)
		cp.Geometry.X = float64(geometry.Snap(r.X + r.W/2 - int(math.Round(cp.Geometry.Width))/2))
		out = append(out, cp)
	}
	return out
}

func buildNewVertexCell(tv targetVertex, parentID string, rect geometry.Rect, repo, commit string) (render.DecodedCell, error) {
	displayLabel := formatTargetVertexLabel(tv)
	attrs := map[string]string{
		"data-model-id":     tv.ID,
		"data-plane":        tv.Plane,
		"data-source-label": displayLabel,
	}
	if tv.Role != "" {
		attrs["data-role"] = tv.Role
	}
	if tv.Icon != "" {
		attrs["data-icon"] = tv.Icon
	}
	provJSON, err := encodeProvenance(tv.Provenance)
	if err != nil {
		return render.DecodedCell{}, fmt.Errorf("element %q provenance: %w", tv.ID, err)
	}
	if provJSON != "" {
		attrs["data-provenance"] = provJSON
	}
	if commit != "" {
		attrs["data-commit"] = commit
	}
	if repo != "" {
		attrs["data-repo"] = repo
	}
	if tv.NetworkZone != "" {
		attrs["data-network-zone"] = tv.NetworkZone
	}

	style := nodeStyle(tv.Role, tv.Plane)
	if tv.IsLifeline {
		style = "shape=umlLifeline;perimeter=lifelinePerimeter;whiteSpace=wrap;html=1;container=1;collapsible=0;recursiveResize=0;outlineConnect=0;fillColor=" +
			layout.ColorForRole(tv.Role, tv.Plane) + ";strokeColor=" + strokeColorForPlane(tv.Plane) + ";"
	} else if tv.IsContainer {
		if spec, ok := icons.Resolve(tv.Icon, tv.Role, tv.NetworkZone, tv.Label, tv.Sublabel, nil, true); ok && spec.DrawioGroupStyle != "" {
			style = spec.DrawioGroupStyle
			attrs["data-icon"] = spec.ID
		} else {
			style = containerStyle(tv.Role, tv.Plane)
		}
	} else if spec, ok := icons.Resolve(tv.Icon, tv.Role, tv.NetworkZone, tv.Label, tv.Sublabel, nil, false); ok {
		style = spec.DrawioLeafStyle
		attrs["data-icon"] = spec.ID
	}

	return render.DecodedCell{
		ID:     tv.ID,
		Value:  displayLabel,
		Style:  style,
		Parent: parentID,
		Vertex: true,
		Geometry: &render.DecodedGeometry{
			X:      float64(rect.X),
			Y:      float64(rect.Y),
			Width:  float64(rect.W),
			Height: float64(rect.H),
		},
		DataAttrs: attrs,
	}, nil
}

func buildNewEdgeCell(e geometry.RoutedEdge, srcCellID, dstCellID, commit string) render.DecodedCell {
	displayLabel := formatEdgeLabel(e.Label, e.Protocol)
	attrs := map[string]string{
		"data-model-id":     e.ID,
		"data-kind":         e.Kind,
		"data-source-label": displayLabel,
	}
	if e.Protocol != "" {
		attrs["data-protocol"] = e.Protocol
	}
	if commit != "" {
		attrs["data-commit"] = commit
	}

	return render.DecodedCell{
		ID:     e.ID,
		Value:  displayLabel,
		Style:  edgeStyle(e),
		Parent: "1",
		Source: srcCellID,
		Target: dstCellID,
		Edge:   true,
		Geometry: &render.DecodedGeometry{
			Relative: true,
		},
		Points:    slices.Clone(e.Waypoints),
		DataAttrs: attrs,
	}
}

func markCellStale(cell *render.DecodedCell) {
	if cell.DataAttrs == nil {
		cell.DataAttrs = map[string]string{}
	}
	cell.DataAttrs["data-stale"] = "true"
	cell.Style = setStyleProps(cell.Style, map[string]string{
		"opacity":     "40",
		"dashed":      "1",
		"strokeColor": "#999999",
	})
}

func restoreUnstaleVertexStyle(style, role, plane string, isContainer, isLifeline bool) string {
	cleaned := deleteStyleKeyIfVal(style, "opacity", "40")
	stroke := strokeColorForPlane(plane)
	dashed := "0"
	if plane == ir.PlaneExternal || role == "zone" || role == "vpc" || role == "subnet" || (!isContainer && !isLifeline && (role == "external" || role == "client")) {
		dashed = "1"
	}
	updates := map[string]string{
		"strokeColor": stroke,
	}
	if dashed == "0" {
		cleaned = deleteStyleKeyIfVal(cleaned, "dashed", "1")
	} else {
		updates["dashed"] = "1"
	}
	return setStyleProps(cleaned, updates)
}

func restoreUnstaleEdgeStyle(style string, e geometry.RoutedEdge) string {
	cleaned := deleteStyleKeyIfVal(style, "opacity", "40")
	dashed := "0"
	if e.Dashed {
		dashed = "1"
	}
	return setStyleProps(cleaned, map[string]string{
		"strokeColor": edgeStrokeColor(e.Kind),
		"dashed":      dashed,
	})
}

func setStyleProps(style string, updates map[string]string) string {
	tokens := parseStyleTokens(style)
	seen := make(map[string]bool, len(updates))
	out := make([]string, 0, len(tokens)+len(updates))
	for _, tok := range tokens {
		k, _, hasEq := strings.Cut(tok, "=")
		key := strings.TrimSpace(k)
		if hasEq {
			if newVal, ok := updates[key]; ok {
				out = append(out, key+"="+newVal)
				seen[key] = true
				continue
			}
		}
		out = append(out, tok)
	}
	keys := make([]string, 0, len(updates))
	for k := range updates {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, k+"="+updates[k])
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, ";") + ";"
}

func deleteStyleKeyIfVal(style, key, val string) string {
	tokens := parseStyleTokens(style)
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		k, v, hasEq := strings.Cut(tok, "=")
		if hasEq && strings.TrimSpace(k) == key && strings.TrimSpace(v) == val {
			continue
		}
		out = append(out, tok)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, ";") + ";"
}

func parseStyleTokens(style string) []string {
	parts := strings.Split(style, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func expandContainerChain(
	cells []render.DecodedCell,
	absRects map[string]geometry.Rect,
	parentID string,
	childAbs geometry.Rect,
) []render.DecodedCell {
	currID := parentID
	reqChild := childAbs
	seen := map[string]bool{}

	for currID != "" && currID != "0" && currID != "1" && !seen[currID] {
		seen[currID] = true
		pRect, ok := absRects[currID]
		if !ok {
			break
		}
		expanded := expandToContain(pRect, reqChild)
		if expanded == pRect {
			break
		}
		absRects[currID] = expanded
		var nextParent string
		for i := range cells {
			if cells[i].ID == currID {
				nextParent = cells[i].Parent
				if cells[i].Geometry != nil {
					cells[i].Geometry.Width = float64(expanded.W)
					cells[i].Geometry.Height = float64(expanded.H)
				}
				break
			}
		}
		reqChild = expanded
		currID = nextParent
	}
	return cells
}

func expandToContain(parent, child geometry.Rect) geometry.Rect {
	needRight := geometry.Snap(child.Right() + defaultChildPadS)
	needBottom := geometry.Snap(child.Bottom() + defaultChildPadB)
	out := parent
	if needRight > out.Right() {
		out.W = geometry.Snap(needRight - out.X)
	}
	if needBottom > out.Bottom() {
		out.H = geometry.Snap(needBottom - out.Y)
	}
	return out
}

func containerChainExpansionOverlapsSibling(
	cells []render.DecodedCell,
	absRects map[string]geometry.Rect,
	parentID string,
	childAbs geometry.Rect,
) bool {
	parentOf := make(map[string]string, len(cells))
	for _, c := range cells {
		parentOf[c.ID] = c.Parent
	}

	currID := parentID
	reqChild := childAbs
	seen := map[string]bool{}

	for currID != "" && currID != "0" && currID != "1" && !seen[currID] {
		seen[currID] = true
		pRect, ok := absRects[currID]
		if !ok {
			break
		}
		expanded := expandToContain(pRect, reqChild)
		if expanded == pRect {
			break
		}
		ancestors := collectAncestorSet(cells, currID)
		if parentExpansionOverlapsSibling(cells, absRects, currID, ancestors, expanded) {
			return true
		}
		reqChild = expanded
		currID = parentOf[currID]
	}
	return false
}

func expandContainerChainAndShift(
	cells []render.DecodedCell,
	absRects map[string]geometry.Rect,
	parentID string,
	childAbs geometry.Rect,
) []render.DecodedCell {
	cellIdxByID := make(map[string]int, len(cells))
	parentOf := make(map[string]string, len(cells))
	for i, c := range cells {
		cellIdxByID[c.ID] = i
		parentOf[c.ID] = c.Parent
	}

	currID := parentID
	reqChild := childAbs
	seen := map[string]bool{}

	for currID != "" && currID != "0" && currID != "1" && !seen[currID] {
		seen[currID] = true
		pRect, ok := absRects[currID]
		if !ok {
			break
		}

		expanded := expandToContain(pRect, reqChild)
		for _, c := range cells {
			if c.Vertex && c.Parent == currID {
				if cr, hasR := absRects[c.ID]; hasR {
					expanded = expandToContain(expanded, cr)
				}
			}
		}
		if expanded == pRect {
			break
		}

		currParent := parentOf[currID]
		if currParent == "" {
			currParent = "1"
		}

		ancestors := collectAncestorSet(cells, currID)
		descendants := collectDescendantSet(cells, currID)

		siblingUnderCurrParent := func(id string) (string, bool) {
			cur := id
			visited := map[string]bool{}
			for cur != "" && cur != "0" && !visited[cur] {
				visited[cur] = true
				p := parentOf[cur]
				if p == "" {
					p = "1"
				}
				if p == currParent {
					return cur, true
				}
				if p == "1" {
					return "", false
				}
				cur = p
			}
			return "", false
		}

		var hasDownOverlap, hasRightOverlap bool
		minDownY := math.MaxInt
		minRightX := math.MaxInt

		for _, c := range cells {
			if !c.Vertex || c.ID == "0" || c.ID == "1" || c.ID == currID {
				continue
			}
			if ancestors[c.ID] || descendants[c.ID] {
				continue
			}
			r, hasR := absRects[c.ID]
			if !hasR || r.W <= 0 || r.H <= 0 || !expanded.Overlaps(r) {
				continue
			}
			sibID, ok := siblingUnderCurrParent(c.ID)
			if !ok || sibID == currID {
				continue
			}
			sr, hasSR := absRects[sibID]
			if !hasSR {
				continue
			}
			if expanded.Bottom() > pRect.Bottom() && sr.Y >= pRect.Bottom()-10 {
				hasDownOverlap = true
				if sr.Y < minDownY {
					minDownY = sr.Y
				}
			} else if expanded.Right() > pRect.Right() && sr.X >= pRect.Right()-10 {
				hasRightOverlap = true
				if sr.X < minRightX {
					minRightX = sr.X
				}
			} else if expanded.Bottom() > pRect.Bottom() && sr.Y > pRect.Y {
				hasDownOverlap = true
				if sr.Y < minDownY {
					minDownY = sr.Y
				}
			} else if expanded.Right() > pRect.Right() && sr.X > pRect.X {
				hasRightOverlap = true
				if sr.X < minRightX {
					minRightX = sr.X
				}
			}
		}

		if hasDownOverlap && minDownY < math.MaxInt {
			dy := geometry.Snap(expanded.Bottom() + defaultStageGap - minDownY)
			if dy > 0 {
				shiftSiblingsUnderParent(cells, absRects, currParent, currID, 0, dy, minDownY, true)
			}
		}
		if hasRightOverlap && minRightX < math.MaxInt {
			dx := geometry.Snap(expanded.Right() + defaultStageGap - minRightX)
			if dx > 0 {
				shiftSiblingsUnderParent(cells, absRects, currParent, currID, dx, 0, minRightX, false)
			}
		}

		absRects[currID] = expanded
		if idx, ok := cellIdxByID[currID]; ok && cells[idx].Geometry != nil {
			cells[idx].Geometry.Width = float64(expanded.W)
			cells[idx].Geometry.Height = float64(expanded.H)
		}

		reqChild = expanded
		currID = parentOf[currID]
	}

	return cells
}

func shiftSiblingsUnderParent(
	cells []render.DecodedCell,
	absRects map[string]geometry.Rect,
	parentID, excludeID string,
	dx, dy, threshold int,
	isVertical bool,
) {
	shiftedSet := make(map[string]bool)
	for i := range cells {
		c := &cells[i]
		if !c.Vertex || c.ID == "0" || c.ID == "1" || c.ID == excludeID {
			continue
		}
		p := c.Parent
		if p == "" {
			p = "1"
		}
		if p != parentID {
			continue
		}
		r, ok := absRects[c.ID]
		if !ok {
			continue
		}
		if isVertical && r.Y < threshold {
			continue
		}
		if !isVertical && r.X < threshold {
			continue
		}
		if c.Geometry != nil {
			c.Geometry.X += float64(dx)
			c.Geometry.Y += float64(dy)
		}
		shiftedSet[c.ID] = true
		for descID := range collectDescendantSet(cells, c.ID) {
			shiftedSet[descID] = true
		}
	}

	for id := range shiftedSet {
		if r, ok := absRects[id]; ok {
			r.X += dx
			r.Y += dy
			absRects[id] = r
		}
	}

	for i := range cells {
		if !cells[i].Edge || len(cells[i].Points) == 0 {
			continue
		}
		srcShifted := shiftedSet[cells[i].Source]
		dstShifted := shiftedSet[cells[i].Target]
		if !srcShifted && !dstShifted {
			continue
		}
		for pi := range cells[i].Points {
			pt := &cells[i].Points[pi]
			if srcShifted && dstShifted {
				pt.X += dx
				pt.Y += dy
				continue
			}
			if isVertical && pt.Y >= threshold {
				pt.Y += dy
			} else if !isVertical && pt.X >= threshold {
				pt.X += dx
			}
		}
	}
}

func parentExpansionOverlapsSibling(
	cells []render.DecodedCell,
	absRects map[string]geometry.Rect,
	parentID string,
	ancestors map[string]bool,
	expanded geometry.Rect,
) bool {
	descendants := collectDescendantSet(cells, parentID)
	for _, c := range cells {
		if !c.Vertex || c.ID == "0" || c.ID == "1" || c.ID == parentID {
			continue
		}
		if ancestors[c.ID] || descendants[c.ID] {
			continue
		}
		r, ok := absRects[c.ID]
		if !ok || r.W <= 0 || r.H <= 0 {
			continue
		}
		if expanded.Overlaps(r) {
			return true
		}
	}
	return false
}

func collectAncestorSet(cells []render.DecodedCell, startID string) map[string]bool {
	parentOf := make(map[string]string, len(cells))
	for _, c := range cells {
		parentOf[c.ID] = c.Parent
	}
	anc := map[string]bool{startID: true}
	curr := parentOf[startID]
	for curr != "" && curr != "0" && curr != "1" && !anc[curr] {
		anc[curr] = true
		curr = parentOf[curr]
	}
	return anc
}

func collectDescendantSet(cells []render.DecodedCell, rootID string) map[string]bool {
	childrenOf := make(map[string][]string)
	for _, c := range cells {
		if c.Parent != "" {
			childrenOf[c.Parent] = append(childrenOf[c.Parent], c.ID)
		}
	}
	desc := map[string]bool{}
	stack := []string{rootID}
	for len(stack) > 0 {
		curr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, ch := range childrenOf[curr] {
			if !desc[ch] {
				desc[ch] = true
				stack = append(stack, ch)
			}
		}
	}
	return desc
}

func collectNonAncestorRects(
	cells []render.DecodedCell,
	absRects map[string]geometry.Rect,
	ancestors map[string]bool,
) []geometry.Rect {
	var rects []geometry.Rect
	for _, c := range cells {
		if !c.Vertex || c.ID == "0" || c.ID == "1" || ancestors[c.ID] {
			continue
		}
		if r, ok := absRects[c.ID]; ok && r.W > 0 && r.H > 0 {
			rects = append(rects, r)
		}
	}
	return rects
}

func overlapsAnyWithMargin(cand geometry.Rect, obstacles []geometry.Rect, margin int) bool {
	expanded := geometry.Rect{
		X: cand.X - margin,
		Y: cand.Y - margin,
		W: cand.W + 2*margin,
		H: cand.H + 2*margin,
	}
	for _, ob := range obstacles {
		if expanded.Overlaps(ob) {
			return true
		}
	}
	return false
}

func computeAbsRects(cells []render.DecodedCell) map[string]geometry.Rect {
	byID := make(map[string]render.DecodedCell, len(cells))
	for _, c := range cells {
		byID[c.ID] = c
	}

	var resolve func(id string, depth int) (int, int)
	resolve = func(id string, depth int) (int, int) {
		if id == "" || id == "0" || id == "1" || depth > 16 {
			return 0, 0
		}
		c, ok := byID[id]
		if !ok || c.Geometry == nil || c.Geometry.Relative {
			return 0, 0
		}
		px, py := resolve(c.Parent, depth+1)
		return px + int(math.Round(c.Geometry.X)), py + int(math.Round(c.Geometry.Y))
	}

	rects := make(map[string]geometry.Rect, len(cells))
	for _, c := range cells {
		if !c.Vertex || c.Geometry == nil || c.Geometry.Relative {
			continue
		}
		ax, ay := resolve(c.ID, 0)
		rects[c.ID] = geometry.Rect{
			X: ax,
			Y: ay,
			W: int(math.Round(c.Geometry.Width)),
			H: int(math.Round(c.Geometry.Height)),
		}
	}
	return rects
}

func computeCanvasBounds(cells []render.DecodedCell) (int, int) {
	absRects := computeAbsRects(cells)
	maxW, maxH := 800, 600
	for _, r := range absRects {
		if r.Right()+40 > maxW {
			maxW = geometry.Snap(r.Right() + 40)
		}
		if r.Bottom()+40 > maxH {
			maxH = geometry.Snap(r.Bottom() + 40)
		}
	}
	for _, c := range cells {
		for _, pt := range c.Points {
			if pt.X+40 > maxW {
				maxW = geometry.Snap(pt.X + 40)
			}
			if pt.Y+40 > maxH {
				maxH = geometry.Snap(pt.Y + 40)
			}
		}
	}
	return maxW, maxH
}

func ensureRootCells(cells []render.DecodedCell) []render.DecodedCell {
	var has0, has1 bool
	for _, c := range cells {
		if c.ID == "0" {
			has0 = true
		}
		if c.ID == "1" {
			has1 = true
		}
	}
	var prefix []render.DecodedCell
	if !has0 {
		prefix = append(prefix, render.DecodedCell{ID: "0"})
	}
	if !has1 {
		prefix = append(prefix, render.DecodedCell{ID: "1", Parent: "0"})
	}
	if len(prefix) == 0 {
		return cells
	}
	return append(prefix, cells...)
}

func isSpecialStructuralCell(c render.DecodedCell) bool {
	if c.ID == "0" || c.ID == "1" || c.ID == "legend_box" || strings.HasPrefix(c.ID, "legend_item_") {
		return true
	}
	return isSequencePhaseCell(c) || isSequenceActivationCell(c)
}

func isSequencePhaseCell(c render.DecodedCell) bool {
	return c.Vertex && strings.HasPrefix(c.ID, "phase_") && c.DataAttrs["data-model-id"] == ""
}

func isSequenceActivationCell(c render.DecodedCell) bool {
	return c.Vertex && strings.Contains(c.ID, "_act_") && c.DataAttrs["data-model-id"] == ""
}

func isContainerCell(c render.DecodedCell) bool {
	lower := strings.ToLower(c.Style)
	if strings.Contains(lower, "swimlane") || strings.Contains(lower, "container=1") || strings.Contains(lower, "mxgraph.aws4.group") {
		return true
	}
	role := strings.ToLower(strings.TrimSpace(c.DataAttrs["data-role"]))
	switch role {
	case "container", "boundary", "zone", "vpc", "subnet", "cluster", "swimlane", "namespace":
		return true
	default:
		return false
	}
}

func cellSemanticID(c render.DecodedCell) string {
	if id := strings.TrimSpace(c.DataAttrs["data-model-id"]); id != "" {
		return id
	}
	return strings.TrimSpace(c.ID)
}

func cloneDiagram(d render.DecodedDiagram) render.DecodedDiagram {
	cp := d
	cp.Cells = make([]render.DecodedCell, len(d.Cells))
	for i, c := range d.Cells {
		cp.Cells[i] = cloneCell(c)
	}
	return cp
}

func cloneCell(c render.DecodedCell) render.DecodedCell {
	cp := c
	if c.Geometry != nil {
		g := *c.Geometry
		cp.Geometry = &g
	}
	if c.Points != nil {
		cp.Points = slices.Clone(c.Points)
	}
	if c.DataAttrs != nil {
		cp.DataAttrs = make(map[string]string, len(c.DataAttrs))
		for k, v := range c.DataAttrs {
			cp.DataAttrs[k] = v
		}
	}
	return cp
}

func encodeProvenance(prov []string) (string, error) {
	if len(prov) == 0 {
		return "", nil
	}
	clean := make([]string, 0, len(prov))
	for _, p := range prov {
		trimmed := facts.StripLineSuffix(p)
		norm, err := facts.NormalizeRelPath(trimmed)
		if err != nil {
			return "", err
		}
		if trimmed != strings.TrimSpace(p) {
			suffix := strings.TrimSpace(p)[len(trimmed):]
			clean = append(clean, norm+suffix)
		} else {
			clean = append(clean, norm)
		}
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func formatLabel(label, sublabel string) string {
	if strings.TrimSpace(sublabel) == "" {
		return label
	}
	return label + "\n" + sublabel
}

func formatEdgeLabel(label, protocol string) string {
	l := strings.TrimSpace(label)
	p := strings.TrimSpace(protocol)
	if p == "" {
		return l
	}
	if l == "" {
		return p
	}
	if strings.Contains(strings.ToLower(l), strings.ToLower(p)) {
		return l
	}
	return fmt.Sprintf("%s (%s)", l, p)
}

func containerStyle(role, plane string) string {
	fill := layout.ColorForRole(role, plane)
	stroke := strokeColorForPlane(plane)
	dashed := ""
	if plane == ir.PlaneExternal || role == "zone" || role == "vpc" || role == "subnet" {
		dashed = "dashed=1;"
	}
	return fmt.Sprintf(
		"swimlane;whiteSpace=wrap;html=1;startSize=30;rounded=1;arcSize=8;fillColor=%s;strokeColor=%s;fontStyle=1;%s",
		fill, stroke, dashed,
	)
}

func nodeStyle(role, plane string) string {
	fill := layout.ColorForRole(role, plane)
	stroke := strokeColorForPlane(plane)
	shape := "rounded=1;arcSize=10;"
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "database", "store":
		shape = "shape=cylinder3;whiteSpace=wrap;boundedLbl=1;backgroundOutline=1;size=12;"
	case "external", "client":
		shape = "rounded=1;arcSize=16;dashed=1;"
	}
	return fmt.Sprintf(
		"%swhiteSpace=wrap;html=1;fillColor=%s;strokeColor=%s;fontSize=12;",
		shape, fill, stroke,
	)
}

func edgeStyle(e geometry.RoutedEdge) string {
	stroke := edgeStrokeColor(e.Kind)
	dashed := "0"
	if e.Dashed {
		dashed = "1"
	}
	arrow := "endArrow=block;endFill=1;endSize=6;"
	if e.Kind == ir.KindReturn {
		arrow = "endArrow=open;endFill=0;endSize=7;"
	}
	return fmt.Sprintf(
		"edgeStyle=orthogonalEdgeStyle;rounded=1;orthogonalLoop=1;jettySize=auto;html=1;dashed=%s;strokeColor=%s;strokeWidth=1.5;%sfontSize=11;fontColor=#1f2328;labelBackgroundColor=#ffffff;exitX=%s;exitY=%s;exitDx=0;exitDy=0;entryX=%s;entryY=%s;entryDx=0;entryDy=0;",
		dashed,
		stroke,
		arrow,
		formatFloat(e.ExitX),
		formatFloat(e.ExitY),
		formatFloat(e.EntryX),
		formatFloat(e.EntryY),
	)
}

func edgeStrokeColor(kind string) string {
	switch kind {
	case ir.KindControl, ir.KindConfig:
		return "#9673a6"
	case ir.KindObserve:
		return "#d6b656"
	case ir.KindData, ir.KindSync:
		return "#6c8ebf"
	case ir.KindAsync:
		return "#82b366"
	default:
		return "#333333"
	}
}

func strokeColorForPlane(plane string) string {
	switch plane {
	case ir.PlaneExternal:
		return "#666666"
	case ir.PlaneEdge:
		return "#6c8ebf"
	case ir.PlaneControl:
		return "#9673a6"
	case ir.PlaneData:
		return "#82b366"
	case ir.PlaneObservability:
		return "#d6b656"
	case ir.PlaneState:
		return "#d79b00"
	default:
		return "#6c8ebf"
	}
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
